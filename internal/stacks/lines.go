package stacks

import (
	"cmp"
	"debug/dwarf"
	"slices"
)

// maxLineRows bounds the line rows kept of one module's compilation units.
const maxLineRows = 8 << 20

// lineTable is one compilation unit's line table by address.
// dwarf.LineReader.SeekPC reads it from the start for every address, and
// misses the functions of a unit whose sections the linker put in another
// order (main, in .text.startup).
type lineTable struct {
	files []*dwarf.LineFile
	rows  []lineRow
}

// lineRow is where a line begins; file -1 ends a sequence: no code there.
type lineRow struct {
	addr uint64
	file int32
	line int32
}

func (s *source) lineTable(cu *dwarf.Entry) *lineTable {
	if t, ok := s.lines[cu.Offset]; ok {
		return t
	}
	t := &lineTable{}
	s.lines[cu.Offset] = t
	r, err := s.dwarf.LineReader(cu)
	if err != nil || r == nil {
		return t
	}
	index := map[*dwarf.LineFile]int32{}
	var e dwarf.LineEntry
	for s.rows < maxLineRows && r.Next(&e) == nil {
		if len(index) != len(r.Files()) {
			for i, f := range r.Files() {
				index[f] = int32(i)
			}
		}
		row := lineRow{addr: e.Address, file: index[e.File], line: int32(e.Line)}
		if e.EndSequence || e.File == nil {
			row.file = -1
		}
		t.rows = append(t.rows, row)
		s.rows++
	}
	t.files = r.Files()
	// Stable: of rows at one address the last counts, except that the end
	// of a sequence gives way to the next one's first row.
	slices.SortStableFunc(t.rows, func(a, b lineRow) int {
		if a.addr != b.addr {
			return cmp.Compare(a.addr, b.addr)
		}
		return cmp.Compare(min(a.file, 0), min(b.file, 0))
	})
	return t
}

// at is the file and line of address va.
func (t *lineTable) at(va uint64) (file string, line int32, ok bool) {
	i, _ := slices.BinarySearchFunc(t.rows, va+1, func(r lineRow, a uint64) int { return cmp.Compare(r.addr, a) })
	if i == 0 || t.rows[i-1].file < 0 {
		return "", 0, false
	}
	// Line 0 is code of no line in particular: the one before it is close.
	line = t.rows[i-1].line
	for j := i - 2; line == 0 && j >= 0 && t.rows[j].file == t.rows[i-1].file; j-- {
		line = t.rows[j].line
	}
	return t.file(int64(t.rows[i-1].file)), line, true
}

func (t *lineTable) file(n int64) string {
	if n < 0 || n >= int64(len(t.files)) || t.files[n] == nil {
		return ""
	}
	return t.files[n].Name
}
