package correlate

import (
	"testing"

	"git.buetow.org/iormesh/internal/schema"
	"git.buetow.org/iormesh/internal/types"
)

// summed hands the correlator a sum of the sampling's (internal/c/sample.c).
func (f feeder) summed(id types.TraceId, fd int32, count uint32, bytes, first, last uint64) {
	f.t.Helper()
	f.handle(&types.RwAggregateEvent{EventType: types.RW_AGGREGATE_EVENT, TraceId: id,
		Time: first, EndTime: last, TotalBytes: bytes, LatencyNs: 7, Pid: f.pid, Fd: fd, Count: count,
		Reserved: types.SampleSummary})
}

// TestUnsampledEvents: a sum of the sampling's becomes one event of its
// syscall, marked, of no thread, and on the file the descriptor named then;
// a single call's too, or it would pass for a recorded one. The calls are
// counted.
func TestUnsampledEvents(t *testing.T) {
	c, sink := newTest(t)
	now := uint64(0)
	f := feeder{t, c, 10, 11, &now}
	f.open("/tmp/a.dat", 577, 5)
	f.summed(types.SYS_ENTER_PWRITE64, 5, 40, 4000, 100, 900)
	f.summed(types.SYS_ENTER_READ, 5, 1, 3, 1000, 1010)
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	w, r := byKind(sink.events, schema.KindPwrite64), byKind(sink.events, schema.KindRead)
	if len(w) != 1 || len(r) != 1 {
		t.Fatalf("events %+v: want one pwrite64 and one read", sink.events)
	}
	if w[0].Args.Unsampled == nil || w[0].Args.Count == nil || *w[0].Args.Count != 40 || w[0].Bytes != 4000 ||
		w[0].TID != 0 || w[0].FDGen != 1 || w[0].BootNS != 100 {
		t.Errorf("sum %+v", w[0])
	}
	if r[0].Args.Unsampled == nil || r[0].Args.Count != nil || r[0].Bytes != 3 {
		t.Errorf("sum of one %+v: want it marked, without a count", r[0])
	}
	for _, e := range append(w, r...) {
		if err := e.Validate(); err != nil {
			t.Error(err)
		}
	}
	if got := c.Unsampled(); got != 41 {
		t.Errorf("Unsampled() = %d, want 41", got)
	}
}
