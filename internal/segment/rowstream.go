package segment

import (
	"context"
	"errors"
	"fmt"
	"io"

	parquetgo "github.com/parquet-go/parquet-go"
)

// rowReader decodes rows in file order into zeroed ones. Read says how
// many are good and whether they end a row group; io.EOF comes alone,
// after the last.
type rowReader[T any] interface {
	Read(rows []T) (n int, end bool, err error)
	Close() error
}

// tableReader is a table file's: the library's, as its rows are few.
type tableReader[T any] struct{ *parquetgo.GenericReader[T] }

func (r tableReader[T]) Read(rows []T) (int, bool, error) {
	n, err := r.GenericReader.Read(rows)
	return n, false, err
}

func newTableReader[T any](pf *parquetgo.File) ([]rowReader[T], error) {
	return []rowReader[T]{tableReader[T]{parquetgo.NewGenericReader[T](pf)}}, nil
}

// batch is one read's rows: the first n are good, end says they end a
// row group, and err is what ended the reading after them (io.EOF at the
// end of the reader's groups).
type batch[T any] struct {
	rows []T // readBatch long, lent out again once fn saw the first n
	n    int
	end  bool
	err  error
}

// lane is one reader's goroutine: the batches it may fill and the ones
// it has. Two batches go round, so the rows held stay few.
type lane[T any] struct {
	free chan []T
	full chan batch[T]
}

// streamRows hands the readers' rows to fn, in the file's order. The
// readers share the file's row groups out, reader k of n taking the
// groups k, k+n, k+2n and so on, and decode them at once, each on a
// goroutine of its own, while fn works: decoding is most of a pass over
// a segment, and a build makes several (decision #86). fn runs on the
// caller's goroutine, and every reader has ended and is closed when
// streamRows returns, so the caller may close the file.
func streamRows[T any](ctx context.Context, readers []rowReader[T], fn func(*T) error) (err error) {
	defer func() { // fn checks what a server wrote: see decodeRows
		if p := recover(); p != nil {
			err = &rowError{fmt.Errorf("unreadable: %v", p)}
		}
	}()
	lanes := make([]lane[T], len(readers))
	for i, r := range readers {
		lanes[i] = startLane(r)
	}
	defer func() {
		for _, l := range lanes {
			close(l.free) // ends a decoder that would decode on
		}
		for _, l := range lanes {
			for range l.full {
			}
		}
	}()
	// Groups come from the lanes in turn, so the first lane that has none
	// left in its turn ends the file.
	for turn := 0; ; turn++ {
		done, err := lanes[turn%len(lanes)].group(ctx, fn)
		if err != nil || done {
			return err
		}
	}
}

func startLane[T any](r rowReader[T]) lane[T] {
	l := lane[T]{free: make(chan []T, 2), full: make(chan batch[T], 2)}
	l.free <- make([]T, readBatch)
	l.free <- make([]T, readBatch)
	go func() {
		defer close(l.full)
		decodeRows(r, l.free, l.full)
	}()
	return l
}

// group hands fn the lane's next row group, and says whether there was
// none.
func (l lane[T]) group(ctx context.Context, fn func(*T) error) (done bool, err error) {
	for b := range l.full {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		for i := range b.n {
			if err := fn(&b.rows[i]); err != nil {
				return false, err
			}
		}
		switch {
		case errors.Is(b.err, io.EOF):
			return true, nil
		case b.err != nil:
			return false, &rowError{b.err}
		}
		l.free <- b.rows
		if b.end {
			return false, nil
		}
	}
	return true, nil // not reached: a decoder's last batch has an error
}

// decodeRows fills the batches of free with r's rows and sends each to
// full, until the rows end, a read fails or free is closed; full has room
// for every batch there is, so it never blocks there. parquet-go panics
// on some damaged pages instead of returning an error; a segment on the
// controller came over the network from a server, so damage is an input
// error, never a reason to crash the build — the panic becomes the last
// batch's error, which names the file.
func decodeRows[T any](r rowReader[T], free <-chan []T, full chan<- batch[T]) {
	defer func() {
		if p := recover(); p != nil {
			full <- batch[T]{err: fmt.Errorf("unreadable: %v", p)}
		}
	}()
	defer func() { _ = r.Close() }() // releases buffers; reading is done
	for rows := range free {
		// Zeroed per batch: the decoder writes only the columns a row
		// has, and a nil pointer from the previous row must not survive
		// as a set field.
		clear(rows)
		n, end, err := r.Read(rows)
		full <- batch[T]{rows: rows, n: n, end: end, err: err}
		if err != nil {
			return
		}
	}
}
