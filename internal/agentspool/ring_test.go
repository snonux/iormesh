package agentspool

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

const testCap = minCapacity

func openRing(t testing.TB, path string) *Ring {
	t.Helper()
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	return r
}

// drainAll drains once and fails the test on an error.
func drainAll(t *testing.T, r *Ring) []Record {
	t.Helper()
	var out []Record
	if _, err := r.Drain(func(rec Record) { out = append(out, rec) }); err != nil {
		t.Fatal(err)
	}
	return out
}

// TestGiveHandsOver (decision #58): a reader that gives its ring up lets
// another take it, reading on where it stopped; it may not drain until
// it takes the ring again, which waits while the other reads.
func TestGiveHandsOver(t *testing.T) {
	path, w := newTestRing(t, testCap)
	first := openRing(t, path)
	write(w, Watermark{Mono: 1})
	if got := drainAll(t, first); len(got) != 1 {
		t.Fatalf("first read %d records, want 1", len(got))
	}
	if err := first.Give(); err != nil {
		t.Fatal(err)
	}
	if _, err := first.Drain(func(Record) {}); !errors.Is(err, ErrNotTaken) {
		t.Fatalf("drain after Give: %v, want ErrNotTaken", err)
	}
	write(w, Watermark{Mono: 2})
	second := openRing(t, path)
	if got := drainAll(t, second); len(got) != 1 {
		t.Fatalf("second read %d records, want the 1 written since", len(got))
	}
	if err := first.Take(); !errors.Is(err, ErrBusy) {
		t.Fatalf("take back while the other reads: %v, want ErrBusy", err)
	}
	if err := second.Close(); err != nil {
		t.Fatal(err)
	}
	write(w, Watermark{Mono: 3})
	if err := first.Take(); err != nil {
		t.Fatal(err)
	}
	if got := drainAll(t, first); len(got) != 1 {
		t.Fatalf("first read %d records after taking back, want 1", len(got))
	}
}

// TestOneReader (decision #45): a ring has one reader at a time. Before
// its lock both opened it, each consumed records the other never saw,
// and the epoch rose twice. Now the second gets ErrBusy and leaves every
// byte as it was; once the first has closed, it reads on from there.
func TestOneReader(t *testing.T) {
	path, w := newTestRing(t, testCap)
	first := openRing(t, path)
	if !write(w, Watermark{Mono: 1}) {
		t.Fatal("write dropped")
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	second, err := Open(path)
	if err == nil {
		stolen := drainAll(t, second)
		left := drainAll(t, first)
		_ = second.Close()
		t.Fatalf("two readers: the second took %d records and left the first %d, epoch %d",
			len(stolen), len(left), first.word(offEpoch))
	}
	if !errors.Is(err, ErrBusy) {
		t.Fatalf("second open: %v, want ErrBusy", err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(before, after) {
		t.Fatal("the refused reader changed the ring")
	}
	if got := drainAll(t, first); len(got) != 1 {
		t.Fatalf("the first reader got %d records, want 1", len(got))
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	if !write(w, Watermark{Mono: 2}) {
		t.Fatal("write dropped")
	}
	if got := drainAll(t, openRing(t, path)); !reflect.DeepEqual(got, []Record{Watermark{Mono: 2}}) {
		t.Fatalf("the next reader got %+v, want the record written since", got)
	}
}

// TestRefusedOpenUnlocks: an open that fails after it took the lock, on a
// header it cannot use, gives it back.
func TestRefusedOpenUnlocks(t *testing.T) {
	path, _ := newTestRing(t, testCap)
	good, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	bad := slices.Clone(good)
	clear(bad[:8]) // no magic yet
	if err := os.WriteFile(path, bad, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path); !errors.Is(err, ErrNotReady) {
		t.Fatalf("open without a magic: %v, want ErrNotReady", err)
	}
	if err := os.WriteFile(path, good, 0o600); err != nil {
		t.Fatal(err)
	}
	openRing(t, path)
}

func TestRoundTrip(t *testing.T) {
	path, w := newTestRing(t, testCap)
	want := []Record{
		Hook{ID: 3, Kind: "read", Class: "java/io/FileInputStream", Method: "read",
			Native: "readBytes", Syscalls: []string{"read", "pread64"}},
		Thread{ID: 1, KTID: 4243, Name: "main"},
		Thread{ID: 2, KTID: 4244, Name: "", Virtual: true},
		Class{ID: 1, Name: "a.B", Loader: "app", CodeSource: "/opt/a.jar"},
		Class{ID: 2, Name: "größe", Loader: "bootstrap"},
		Stack{ID: 99, Frames: []string{"a.B#c(B.java:3)", "größe#ü(X.java:1)"},
			Classes: []uint64{1, 2}},
		Stack{ID: 100, Frames: []string{}, Classes: []uint64{}},
		Bracket{Hook: 3, KTID: 4243, EnterMono: 10, ExitMono: 20, StackID: 99, ThreadID: 1},
		Bracket{Hook: 3, KTID: 4243, EnterMono: 11, ExitMono: 19, StackID: 99, ThreadID: 1,
			Otel: Otel{TraceHi: 1, TraceLo: 0, Span: 1<<64 - 1}},
		Watermark{Mono: 21},
	}
	for _, rec := range want {
		if !write(w, rec) {
			t.Fatalf("write %+v dropped", rec)
		}
	}
	r := openRing(t, path)
	if got := r.Header(); got != (Header{Version: Version, Capacity: testCap, PID: 4242, CreatedMono: 77}) {
		t.Errorf("header %+v", got)
	}
	if got := drainAll(t, r); !reflect.DeepEqual(got, want) {
		t.Errorf("records\n got %+v\nwant %+v", got, want)
	}
	if r.Pending() != 0 || r.Losses() != (Losses{}) {
		t.Errorf("pending %d, losses %+v", r.Pending(), r.Losses())
	}
}

func write(w *testWriter, rec Record) bool {
	switch v := rec.(type) {
	case Bracket:
		return w.bracket(v)
	case Stack:
		return w.stack(v)
	case Class:
		return w.class(v)
	case Thread:
		return w.thread(v)
	case Watermark:
		return w.watermark(v)
	case Hook:
		return w.hook(v)
	}
	panic("unknown record")
}

// TestLaggingReader: with no reader the ring fills, the rest is dropped
// and counted; draining frees the space for new records.
func TestLaggingReader(t *testing.T) {
	path, w := newTestRing(t, testCap)
	const written = 3000
	for i := range written {
		w.bracket(Bracket{Hook: 1, EnterMono: uint64(i), ExitMono: uint64(i)})
	}
	r := openRing(t, path)
	got := drainAll(t, r)
	if want := testCap / bracketLen; len(got) != want {
		t.Errorf("delivered %d, want a full ring of %d", len(got), want)
	}
	l := r.Losses()
	if uint64(len(got))+l.Dropped() != written || l.DroppedBrackets != l.Dropped() {
		t.Errorf("delivered %d + dropped %+v != written %d", len(got), l, written)
	}
	if l.DroppedBytes != l.DroppedBrackets*bracketLen {
		t.Errorf("dropped bytes %d for %d brackets", l.DroppedBytes, l.DroppedBrackets)
	}
	if !w.bracket(Bracket{Hook: 2}) || len(drainAll(t, r)) != 1 {
		t.Error("no room after draining")
	}
}

// TestWraparound: records of varied sizes, read as they come, lap the
// ring many times; the PADs at each lap's end never surface and nothing
// is lost or reordered.
func TestWraparound(t *testing.T) {
	path, w := newTestRing(t, testCap)
	r := openRing(t, path)
	var wrote int
	for i := range 20000 {
		rec := Record(Bracket{Hook: 1, StackID: uint64(i), ExitMono: 1})
		if i%3 == 0 {
			rec = Stack{ID: uint64(i), Frames: []string{string(make([]byte, i%50+1))},
				Classes: []uint64{uint64(i % 7)}}
		}
		if !write(w, rec) {
			t.Fatalf("record %d dropped with a reader keeping up", i)
		}
		wrote++
		got := drainAll(t, r)
		if len(got) != 1 || !reflect.DeepEqual(got[0], rec) {
			t.Fatalf("record %d: got %+v, want %+v", i, got, rec)
		}
	}
	if laps := uint64(wrote) * bracketLen / testCap; laps < 10 {
		t.Errorf("only %d laps", laps)
	}
}

// TestConcurrentWriters: eight writers race on head while the reader
// drains; each writer's records arrive in its own order and delivered +
// dropped equals written.
func TestConcurrentWriters(t *testing.T) {
	const writers, per = 8, 20000
	path, w := newTestRing(t, testCap)
	r := openRing(t, path)
	var wg sync.WaitGroup
	done := make(chan struct{})
	for id := range writers {
		wg.Go(func() {
			for seq := range per {
				w.bracket(Bracket{Hook: int32(id + 1), StackID: uint64(seq + 1)})
			}
		})
	}
	go func() { wg.Wait(); close(done) }()
	last := make([]uint64, writers+1)
	delivered := 0
	check := func(rec Record) {
		b := rec.(Bracket)
		if b.StackID <= last[b.Hook] {
			t.Errorf("writer %d: seq %d after %d", b.Hook, b.StackID, last[b.Hook])
		}
		last[b.Hook] = b.StackID
		delivered++
	}
	for finished := false; !finished; {
		select {
		case <-done:
			finished = true
		default:
		}
		if _, err := r.Drain(check); err != nil {
			t.Fatal(err)
		}
	}
	if l := r.Losses(); uint64(delivered)+l.Dropped() != writers*per || l.Total() != l.Dropped() {
		t.Errorf("delivered %d + losses %+v != written %d", delivered, l, writers*per)
	}
	if r.Pending() != 0 {
		t.Errorf("pending %d after the writers finished", r.Pending())
	}
}

// malformedCase is a record with sound framing but a body (or type) the
// reader must skip and count, not deliver.
type malformedCase struct {
	typ     int
	body    []byte
	unknown bool
}

func malformedCases() map[string]malformedCase {
	good := bracketBody(Bracket{Hook: 1, KTID: 2, EnterMono: 3, ExitMono: 4})
	bad := func(f func(b []byte) []byte) []byte { return f(append([]byte(nil), good...)) }
	return map[string]malformedCase{
		"bracket too long":   {typeBracket, append(append([]byte(nil), good...), make([]byte, 8)...), false},
		"bracket hook 0":     {typeBracket, bad(func(b []byte) []byte { le.PutUint32(b, 0); return b }), false},
		"bracket ktid < 0":   {typeBracket, bad(func(b []byte) []byte { le.PutUint32(b[4:], 1<<31); return b }), false},
		"bracket exit<enter": {typeBracket, bad(func(b []byte) []byte { le.PutUint64(b[16:], 2); return b }), false},
		"bracket otel zero":  {typeBracket, appendOtel(bad(func(b []byte) []byte { return b }), Otel{}), false},
		"bracket otel half":  {typeBracket, appendOtel(bad(func(b []byte) []byte { return b }), Otel{TraceHi: 1}), false},
		"watermark long":     {typeWatermark, make([]byte, 16), false},
		"stack short":        {typeStack, make([]byte, 8), false},
		"stack bad utf8":     {typeStack, stackBody(1, 1, []uint64{1}, []string{"\xff\xfe"}), false},
		"stack count high":   {typeStack, stackBody(1, 9, []uint64{1}, []string{"x"}), false},
		"stack count huge":   {typeStack, stackBody(1, 1<<31, nil, nil), false},
		"stack no class ids": {typeStack, stackBody(1, 1, nil, []string{"x"}), false},
		"stack ids, no text": {typeStack, stackBody(1, 1, []uint64{1}, nil), false},
		"stack reserved":     {typeStack, setByte(stackBody(1, 1, []uint64{1}, []string{"x"}), 12, 1), false},
		"stack padding":      {typeStack, setByte(stackBody(1, 1, []uint64{1}, []string{"x"}), 29, 7), false},
		"stack extra word":   {typeStack, append(stackBody(1, 1, []uint64{1}, []string{"x"}), make([]byte, 8)...), false},
		"string too long":    {typeStack, setByte(stackBody(1, 1, []uint64{1}, []string{"x"}), 24, 200), false},
		"class id 0":         {typeClass, classBody(Class{Name: "a.B", Loader: "app"}), false},
		"class no name":      {typeClass, classBody(Class{ID: 1, Loader: "app"}), false},
		"class no loader":    {typeClass, classBody(Class{ID: 1, Name: "a.B"}), false},
		"class 2 strings":    {typeClass, stringsBody(1, 2, []string{"a.B", "app"}), false},
		"class flags":        {typeClass, flagsBody(1, 3, 1, []string{"a.B", "app", ""}), false},
		"thread ktid < 0":    {typeThread, stringsBody(1, 1<<31, []string{"t"}), false},
		"thread flag":        {typeThread, flagsBody(1, 1, 2, []string{"t"}), false},
		"hook 4 strings":     {typeHook, stringsBody(1, 4, []string{"a", "b", "c", "d"}), false},
		"hook empty string":  {typeHook, stringsBody(1, 5, []string{"a", "b", "", "d", "e"}), false},
		"hook id 0":          {typeHook, hookBody(Hook{Kind: "a", Class: "b", Method: "c", Native: "d", Syscalls: []string{"e"}}), false},
		"hook id too big":    {typeHook, hookBody(Hook{ID: -1, Kind: "a", Class: "b", Method: "c", Native: "d", Syscalls: []string{"e"}}), false},
		"hook flags":         {typeHook, flagsBody(1, 5, 1, []string{"a", "b", "c", "d", "e"}), false},
		"short auth":         {typeAuth, make([]byte, 8), false},
		"unknown type":       {typeAuth + 1, make([]byte, 8), true},
	}
}

func TestMalformedSkipped(t *testing.T) {
	for name, c := range malformedCases() {
		t.Run(name, func(t *testing.T) {
			path, w := newTestRing(t, testCap)
			w.raw(c.typ, c.body)
			w.bracket(Bracket{Hook: 5, ExitMono: 1})
			r := openRing(t, path)
			got := drainAll(t, r)
			if len(got) != 1 || got[0].(Bracket).Hook != 5 {
				t.Errorf("records %+v, want only the valid bracket after it", got)
			}
			want := Losses{Malformed: 1}
			if c.unknown {
				want = Losses{Unknown: 1}
			}
			if l := r.Losses(); l != want {
				t.Errorf("losses %+v, want %+v", l, want)
			}
		})
	}
}

func setByte(b []byte, i int, v byte) []byte {
	b[i] = v
	return b
}

// TestCorruptFraming: a bad framing word leaves no way to the next
// record; Drain fails with ErrCorrupt and keeps failing.
func TestCorruptFraming(t *testing.T) {
	cases := map[string]struct {
		word uint64
		head uint64
	}{
		"length 0":         {typeBracket << 32, 8},
		"length unaligned": {12 | typeBracket<<32, 16},
		"past lap end":     {(testCap + 8) | typeBracket<<32, testCap},
		"past head":        {bracketLen | typeBracket<<32, 8},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			path, w := newTestRing(t, testCap)
			le.PutUint64(w.mem[offHead:], c.head)
			le.PutUint64(w.mem[headerSize:], c.word)
			r := openRing(t, path)
			for range 2 {
				if _, err := r.Drain(func(Record) {}); !errors.Is(err, ErrCorrupt) {
					t.Fatalf("Drain: %v, want ErrCorrupt", err)
				}
			}
		})
	}
}

// TestOpenRejects: a header Open cannot trust is an error, never a guess.
func TestOpenRejects(t *testing.T) {
	cases := map[string]struct {
		edit func(path string, mem []byte) error
		want error
	}{
		"no magic yet":       {func(_ string, m []byte) error { le.PutUint64(m, 0); return nil }, ErrNotReady},
		"bad magic":          {func(_ string, m []byte) error { m[0] ^= 1; return nil }, ErrCorrupt},
		"version 1":          {func(_ string, m []byte) error { le.PutUint32(m[offVersion:], 1); return nil }, ErrVersion},
		"version 7":          {func(_ string, m []byte) error { le.PutUint32(m[offVersion:], 7); return nil }, ErrVersion},
		"version 10":         {func(_ string, m []byte) error { le.PutUint32(m[offVersion:], Version+1); return nil }, ErrVersion},
		"header size":        {func(_ string, m []byte) error { le.PutUint32(m[offHeaderSize:], 64); return nil }, ErrCorrupt},
		"capacity not 2^k":   {func(_ string, m []byte) error { le.PutUint64(m[offCapacity:], testCap-8); return nil }, ErrCorrupt},
		"capacity too big":   {func(_ string, m []byte) error { le.PutUint64(m[offCapacity:], testCap*2); return nil }, ErrTruncated},
		"head behind tail":   {func(_ string, m []byte) error { le.PutUint64(m[offTail:], 8); return nil }, ErrCorrupt},
		"head a lap ahead":   {func(_ string, m []byte) error { le.PutUint64(m[offHead:], testCap+8); return nil }, ErrCorrupt},
		"file truncated":     {func(p string, _ []byte) error { return os.Truncate(p, headerSize+testCap/2) }, ErrTruncated},
		"no room for header": {func(p string, _ []byte) error { return os.Truncate(p, 100) }, ErrNotReady},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			path, w := newTestRing(t, testCap)
			if err := c.edit(path, w.mem); err != nil {
				t.Fatal(err)
			}
			r, err := Open(path)
			if !errors.Is(err, c.want) {
				if r != nil {
					_ = r.Close()
				}
				t.Fatalf("Open: %v, want %v", err, c.want)
			}
		})
	}
	if _, err := Open(filepath.Join(t.TempDir(), "missing.ring")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing file: %v", err)
	}
}

// TestTruncatedUnderReader: the traced user owns the ring file and may
// truncate it while the tracer has it mapped; the reads past the new end
// fault (SIGBUS), which must mark the ring corrupt, not kill the tracer.
func TestTruncatedUnderReader(t *testing.T) {
	path, w := newTestRing(t, testCap)
	r := openRing(t, path)
	if !w.bracket(Bracket{Hook: 1, ExitMono: 1}) || len(drainAll(t, r)) != 1 {
		t.Fatal("first record")
	}
	if err := os.Truncate(path, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Drain(func(Record) {}); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("Drain after truncate: %v, want ErrCorrupt", err)
	}
	_ = r.Losses()
	_ = r.Pending()
	if _, err := r.Drain(func(Record) {}); !errors.Is(err, ErrCorrupt) {
		t.Errorf("not sticky: %v", err)
	}
}

// TestDrainCallbackPanics: a fault in the caller's callback is not taken
// for the ring's: it still panics.
func TestDrainCallbackPanics(t *testing.T) {
	path, w := newTestRing(t, testCap)
	r := openRing(t, path)
	w.bracket(Bracket{Hook: 1, ExitMono: 1})
	defer func() {
		if recover() == nil {
			t.Error("callback's nil dereference was swallowed")
		}
	}()
	var p *Bracket
	_, _ = r.Drain(func(Record) { _ = p.Hook })
}

// TestClassDropsCounted: the agent's CLASS drop counter (task fe4) is
// DroppedClasses, a count in a slot past the known types is still a loss
// (DroppedOther), and dropped bytes and abandoned sit after the sixteen
// counters, where Ring.java puts them.
func TestClassDropsCounted(t *testing.T) {
	path, w := newTestRing(t, testCap)
	atomic.AddUint64(w.ptr(offDropped+8*typeClass), 2)
	atomic.AddUint64(w.ptr(offDropped+8*(droppedSlots-1)), 1)
	atomic.AddUint64(w.ptr(offDroppedBytes), 96)
	atomic.AddUint64(w.ptr(offAbandoned), 4)
	l := openRing(t, path).Losses()
	want := Losses{DroppedClasses: 2, DroppedOther: 1, DroppedBytes: 96, Abandoned: 4}
	if l != want || l.Dropped() != 3 || offAbandoned != 328 {
		t.Errorf("losses %+v, want %+v; abandoned at %d", l, want, offAbandoned)
	}
}

// TestOversizedRecordSkipped (task yi4): a record whose framing is sound
// but whose length is past maxRecord is skipped and counted malformed,
// never decoded: its strings would be copied to the heap, so one record
// of a few hundred MiB could get the tracer OOM-killed. The largest
// record the agent itself writes (Ring.MAX_RECORD, 16 KiB) still decodes.
func TestOversizedRecordSkipped(t *testing.T) {
	path, w := newTestRing(t, 1<<20)
	agentMax := strings.Repeat("a", 16<<10-stringsHead-4)
	if !w.thread(Thread{ID: 1, KTID: 7, Name: agentMax}) {
		t.Fatal("agent-sized THREAD dropped")
	}
	if !w.thread(Thread{ID: 2, KTID: 8, Name: strings.Repeat("b", 100<<10)}) {
		t.Fatal("oversized THREAD dropped")
	}
	w.bracket(Bracket{Hook: 5, ExitMono: 1})
	r := openRing(t, path)
	got := drainAll(t, r)
	if len(got) != 2 || got[0].(Thread).Name != agentMax || got[1].(Bracket).Hook != 5 {
		t.Errorf("records %d, want the agent-sized THREAD and the bracket", len(got))
	}
	if l := r.Losses(); l != (Losses{Malformed: 1}) {
		t.Errorf("losses %+v, want one malformed", l)
	}
}

// TestCapacityCapped (task yi4): a header whose capacity is a power of two
// past maxCapacity is refused as corrupt, whatever the file's size: a
// drain decodes up to a whole ring's records at once, so the capacity
// bounds what one ring can put on the tracer's heap.
func TestCapacityCapped(t *testing.T) {
	path, w := newTestRing(t, testCap)
	le.PutUint64(w.mem[offCapacity:], 1<<27)
	if err := os.Truncate(path, headerSize+1<<27); err != nil {
		t.Fatal(err)
	}
	r, err := Open(path)
	if !errors.Is(err, ErrCorrupt) {
		if r != nil {
			_ = r.Close()
		}
		t.Fatalf("Open: %v, want ErrCorrupt", err)
	}
}
