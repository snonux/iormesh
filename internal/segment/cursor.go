package segment

import (
	"errors"
	"fmt"
	"io"
	"strings"

	parquetgo "github.com/parquet-go/parquet-go"

	"git.buetow.org/iormesh/internal/schema"
)

// maxInterned is how many of a column's strings a cursor keeps to hand
// out again before it starts over: a trace repeats its connection ids,
// addresses and paths, and one string per value would be most of a
// read's garbage.
const maxInterned = 4096

// cursor reads one leaf column of an events file, row group after row
// group, through the library's decoded pages: their levels and typed
// values, never a parquet.Value (compare column, its writing twin). The
// zero cursor, with no chunk set, is a column the file does not have —
// it was written before the field existed — and every row of it is null.
type cursor struct {
	kind           colKind
	index          int // the column's place in the file, -1 without it
	maxDef, maxRep byte

	pages parquetgo.Pages
	page  parquetgo.Page
	// slots left in the page start at slot; values holds the non-null
	// ones, the next at val.
	slot, slots, val int
	nulls            int // the page's
	def, rep         []byte
	values           pageValues
	dict             []string // the row group's dictionary, kindDict
	seen             map[string]string
	last             string
}

// pageValues are a page's values in the one form its kind has.
type pageValues struct {
	i32     []int32
	i64     []int64
	bits    []byte
	data    []byte
	offsets []uint32
}

// newCursor finds spec's column in the file and checks its shape is the
// one the writer gives it: want is schema.Event's leaf.
func newCursor(file *parquetgo.Schema, spec columnSpec, want parquetgo.LeafColumn) (cursor, error) {
	c := cursor{kind: spec.kind, index: -1,
		maxDef: byte(want.MaxDefinitionLevel), maxRep: byte(want.MaxRepetitionLevel)}
	leaf, ok := file.Lookup(strings.Split(spec.path, ".")...)
	if !ok {
		return c, nil
	}
	if leaf.Node.Type().Kind() != parquetgo.Kind(spec.kind.physical()) ||
		leaf.MaxDefinitionLevel != want.MaxDefinitionLevel || leaf.MaxRepetitionLevel != want.MaxRepetitionLevel {
		return c, fmt.Errorf("column %s is not the %v column a segment has", spec.path,
			parquetgo.Kind(spec.kind.physical()))
	}
	c.index = leaf.ColumnIndex
	return c, nil
}

// open starts the cursor on a row group's chunk of its column.
func (c *cursor) open(chunks []parquetgo.ColumnChunk) error {
	if err := c.close(); err != nil || c.index < 0 {
		return err
	}
	c.pages = chunks[c.index].Pages()
	return nil
}

// close releases the page and the chunk the cursor stands on.
func (c *cursor) close() error {
	c.release()
	c.dict = nil
	if c.pages == nil {
		return nil
	}
	err := c.pages.Close()
	c.pages = nil
	return err
}

// release gives the current page's buffers back. Nothing the cursor
// handed out points into them.
func (c *cursor) release() {
	if c.page != nil {
		parquetgo.Release(c.page)
	}
	c.page, c.values, c.def, c.rep = nil, pageValues{}, nil, nil
	c.slot, c.slots, c.val, c.nulls = 0, 0, 0, 0
}

// next moves to the next page that holds a slot.
func (c *cursor) next() error {
	for c.slot == c.slots {
		c.release()
		page, err := c.pages.ReadPage()
		if err != nil {
			if errors.Is(err, io.EOF) { // the footer promised more rows
				err = io.ErrUnexpectedEOF
			}
			return err
		}
		c.page, c.slots, c.nulls = page, int(page.NumValues()), int(page.NumNulls())
		c.def, c.rep = page.DefinitionLevels(), page.RepetitionLevels()
		if err := c.load(page); err != nil {
			return err
		}
	}
	return nil
}

// load takes the page's values, and its dictionary the first time, and
// checks that every slot has the levels its column needs.
func (c *cursor) load(page parquetgo.Page) error {
	if (c.maxDef > 0 && len(c.def) != c.slots) || (c.maxRep > 0 && len(c.rep) != c.slots) {
		return fmt.Errorf("a page of %d values has %d definition and %d repetition levels",
			c.slots, len(c.def), len(c.rep))
	}
	data := page.Data()
	switch dict := page.Dictionary(); {
	case dict != nil:
		if c.kind != kindDict && c.kind != kindBytes {
			return errors.New("a dictionary on a column of numbers")
		}
		c.values.i32 = data.Int32()
		if c.dict == nil {
			c.dict = make([]string, dict.Len())
			for i := range c.dict {
				c.dict[i] = string(dict.Index(int32(i)).ByteArray())
			}
		}
	case c.kind == kindInt32:
		c.values.i32 = data.Int32()
	case c.kind == kindInt64, c.kind == kindDelta64:
		c.values.i64 = data.Int64()
	case c.kind == kindBool:
		c.values.bits = data.Boolean()
	default:
		c.values.data, c.values.offsets = data.ByteArray()
	}
	return nil
}

// each walks the column's next len(rows) rows and calls set for each
// that has a value, which set takes with int32, int64, bool or str, once.
// open, unless nil, is called before set for each row in which the
// optional object the column sits in is there, value or not.
func (c *cursor) each(rows []schema.Event, open, set func(*schema.Event)) error {
	if c.index < 0 {
		return nil
	}
	for len(rows) > 0 {
		if err := c.next(); err != nil {
			return err
		}
		n := min(len(rows), c.slots-c.slot)
		switch {
		case c.maxDef == 0:
			for i := range n {
				set(&rows[i])
			}
		case c.nulls == c.slots && open == nil:
			// Most of a syscall event's columns are null all the way.
		default:
			c.optional(rows[:n], open, set)
		}
		c.slot += n
		rows = rows[n:]
	}
	return nil
}

// optional is each on rows that may be null.
func (c *cursor) optional(rows []schema.Event, open, set func(*schema.Event)) {
	for i, d := range c.def[c.slot : c.slot+len(rows)] {
		if d == 0 {
			continue
		}
		if open != nil {
			open(&rows[i])
		}
		if d == c.maxDef {
			set(&rows[i])
		}
	}
}

// eachItem is each for a list: set is called once per element. A row is
// never split over two pages: the writer gives a row group one page per
// column, and a page that starts inside a row is refused.
func (c *cursor) eachItem(rows []schema.Event, set func(*schema.Event)) error {
	if c.index < 0 {
		return nil
	}
	for len(rows) > 0 {
		if err := c.next(); err != nil {
			return err
		}
		if c.rep[c.slot] != 0 {
			return errors.New("a page starts inside a list")
		}
		for len(rows) > 0 && c.slot < c.slots {
			for more := true; more; more = c.slot < c.slots && c.rep[c.slot] != 0 {
				if c.def[c.slot] == c.maxDef {
					set(&rows[0])
				}
				c.slot++
			}
			rows = rows[1:]
		}
	}
	return nil
}

func (c *cursor) int32() int32 {
	c.val++
	return c.values.i32[c.val-1]
}

func (c *cursor) int64() int64 {
	c.val++
	return c.values.i64[c.val-1]
}

func (c *cursor) bool() bool {
	c.val++
	return c.values.bits[(c.val-1)/8]>>((c.val-1)%8)&1 != 0
}

// str returns a string of its own, never a view of the page: a reader
// keeps an event's strings past the call that lent it the event.
func (c *cursor) str() string {
	c.val++
	if c.values.offsets == nil { // the page holds dictionary indices
		return c.dict[c.values.i32[c.val-1]]
	}
	b := c.values.data[c.values.offsets[c.val-1]:c.values.offsets[c.val]]
	if c.last == string(b) {
		return c.last
	}
	s, ok := c.seen[string(b)]
	if !ok {
		if s = string(b); c.seen == nil || len(c.seen) >= maxInterned {
			c.seen = make(map[string]string)
		}
		c.seen[s] = s
	}
	c.last = s
	return s
}

// slab hands out pointers into arrays of slabSize, so that an optional
// field costs a store and not an allocation. A slab is never reused:
// who keeps a pointer keeps its slab alive, and nothing else.
type slab[T any] struct{ free []T }

const slabSize = 64

func (s *slab[T]) put(v T) *T {
	if len(s.free) == 0 {
		s.free = make([]T, slabSize)
	}
	p := &s.free[0]
	s.free = s.free[1:]
	*p = v
	return p
}
