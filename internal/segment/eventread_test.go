package segment

import (
	"bytes"
	"errors"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	parquetgo "github.com/parquet-go/parquet-go"

	"git.buetow.org/iormesh/internal/schema"
)

// eventFile encodes evs as the segment writer does, and opens the file.
func eventFile(tb testing.TB, evs []schema.Event) *parquetgo.File {
	tb.Helper()
	path := filepath.Join(tb.TempDir(), "events.parquet")
	tmpl, err := newFooterTemplate()
	if err != nil {
		tb.Fatal(err)
	}
	s, err := openEventStream(path, newZstdCodec(), tmpl)
	if err != nil {
		tb.Fatal(err)
	}
	for i := range evs {
		if err := s.add(&evs[i]); err != nil {
			tb.Fatal(err)
		}
	}
	ready := path + ".ready"
	if err := s.publish(ready, nil); err != nil {
		tb.Fatal(err)
	}
	return openTestFile(tb, ready)
}

func openTestFile(tb testing.TB, path string) *parquetgo.File {
	tb.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		tb.Fatal(err)
	}
	pf, err := parquetgo.OpenFile(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		tb.Fatal(err)
	}
	return pf
}

// decode reads every row with the library, 100 at a time.
func decode(tb testing.TB, r *parquetgo.GenericReader[schema.Event]) []schema.Event {
	tb.Helper()
	var out []schema.Event
	for {
		rows := make([]schema.Event, 100)
		n, err := r.Read(rows)
		out = append(out, rows[:n]...)
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			tb.Fatal(err)
		}
	}
}

// emptyToNil gives the library's events the reader's form of an absent
// list, nil: the library makes it an empty one.
func emptyToNil(ev *schema.Event) {
	nilEmpty(&ev.Args.Argv)
	if ev.Java != nil && len(ev.Java.Stack) == 0 {
		ev.Java.Stack = nil
	}
	if ev.HTTP != nil {
		nilEmpty(&ev.HTTP.ReqHeaders)
		nilEmpty(&ev.HTTP.RespHeaders)
	}
	if ev.DNS != nil {
		nilEmpty(&ev.DNS.Addrs)
	}
	if ev.Session != nil {
		nilEmpty(&ev.Session.Families)
	}
}

func nilEmpty(l *[]string) {
	if len(*l) == 0 {
		*l = nil
	}
}

// TestEventReaderMatchesLibrary holds the hand-written decoding to
// parquet-go's own, event by event, on random events over several row
// groups — in the writer's files and in the library's, whose pages and
// encodings are laid out another way.
func TestEventReaderMatchesLibrary(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	evs := richEvents()
	for i := range 2*eventRowsPerRowGroup + 300 {
		evs = append(evs, randomEvent(r, uint64(i+100)))
	}
	path := filepath.Join(t.TempDir(), "library.parquet")
	if err := parquetgo.WriteFile(path, evs, parquetgo.PageBufferSize(4096)); err != nil {
		t.Fatal(err)
	}
	for name, pf := range map[string]*parquetgo.File{"writer": eventFile(t, evs), "library": openTestFile(t, path)} {
		want := decode(t, parquetgo.NewGenericReader[schema.Event](pf))
		got := decodeEvents(t, pf)
		if len(got) != len(evs) || len(want) != len(evs) {
			t.Fatalf("%s: %d events, the library reads %d, want %d", name, len(got), len(want), len(evs))
		}
		for i := range got {
			emptyToNil(&want[i])
			if !reflect.DeepEqual(got[i], want[i]) {
				t.Fatalf("%s: event %d:\n got %+v\nwant %+v", name, i, got[i], want[i])
			}
		}
	}
}

// decodeEvents reads pf's columns with the eventReader's own fills: the
// random events are no valid ones, which Read would refuse.
func decodeEvents(t *testing.T, pf *parquetgo.File) []schema.Event {
	t.Helper()
	r, err := newEventReader(pf)
	if err != nil {
		t.Fatal(err)
	}
	r.groups = pf.RowGroups()
	var out []schema.Event
	for {
		rows := make([]schema.Event, 100)
		n, err := r.fill(rows)
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, rows[:n]...)
	}
}

// TestEventReaderRefusesForeignColumn: a file whose column has another
// type than the schema's is an error that names the column.
func TestEventReaderRefusesForeignColumn(t *testing.T) {
	type foreign struct {
		PID string `parquet:"pid"`
	}
	path := filepath.Join(t.TempDir(), "foreign.parquet")
	if err := parquetgo.WriteFile(path, []foreign{{PID: "7"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := newEventReader(openTestFile(t, path)); err == nil {
		t.Fatal("a pid of text was accepted")
	}
}

// TestEventReaderLendsNothing: strings and pointers of an event stay as
// they were after the reader has gone on, as the library's do.
func TestEventReaderLendsNothing(t *testing.T) {
	evs := manyEvents(3 * readBatch)
	for i := range evs {
		p := time.Duration(i).String()
		evs[i].Args.Path = &p
	}
	got := decodeEvents(t, eventFile(t, evs))
	for i := range got {
		if g, want := *got[i].Args.Path, time.Duration(i).String(); g != want {
			t.Fatalf("event %d: path %q, want %q", i, g, want)
		}
	}
}

// BenchmarkReadEvents is one pass over a segment of the tracer's hottest
// shape, per event: what a build pays several times (decision #86).
func BenchmarkReadEvents(b *testing.B) {
	evs := make([]schema.Event, eventRowsPerRowGroup)
	for i := range evs {
		evs[i] = burstEvent(uint64(i) + 1)
	}
	pf := eventFile(b, evs)
	rows := make([]schema.Event, readBatch)
	b.ReportAllocs()
	for i := 0; i < b.N; i += len(evs) {
		r, err := newEventReader(pf)
		if err != nil {
			b.Fatal(err)
		}
		r.groups = pf.RowGroups()
		for err == nil {
			clear(rows)
			_, _, err = r.Read(rows)
		}
		if !errors.Is(err, io.EOF) {
			b.Fatal(err)
		}
	}
}
