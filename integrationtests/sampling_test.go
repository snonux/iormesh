package integrationtests

import (
	"strconv"
	"testing"

	"git.buetow.org/iormesh/internal/schema"
)

// The sampling end to end (decision #85): edgepeer's sample-load makes a
// known number of calls (workload/edgepeer/sampleload.go), and whatever part
// of them a run records one by one, the trace's calls and bytes must add up
// to all of them.
const (
	sampleConns     = 16
	sampleExchanges = 100
)

// callSums are the calls and bytes of a set of events, sums included, and
// how many of the calls were recorded one by one.
type callSums struct{ calls, bytes, single uint64 }

func (s *callSums) add(e schema.Event) {
	n := uint64(1)
	if e.Args.Count != nil {
		n = *e.Args.Count
	}
	s.calls, s.bytes = s.calls+n, s.bytes+e.Bytes
	if e.Args.Unsampled == nil {
		s.single += n
	}
}

// TestSampling runs the load unsampled, with every plain call held, and with
// half of the connections and file calls. In each trace no byte and no call
// is missing, the lifecycle events are all there, and what a run keeps at any
// share - a failure, a slow call, a peek - is an event of its own.
func TestSampling(t *testing.T) {
	enableParallelIfRequested(t)
	for _, tc := range []struct {
		name string
		args []string
		// conns bounds how many connections are recorded one by one.
		minConns, maxConns int
	}{
		{"off", []string{"-sample=off"}, sampleConns, sampleConns},
		{"auto under its budget", nil, sampleConns, sampleConns},
		{"everything held", []string{"-sample=0%", "-sample-budget=0"}, 0, 0},
		{"half", []string{"-sample=50%", "-sample-budget=0"}, 1, sampleConns - 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := traceSampleLoad(t, tc.args...)
			singles := assertSampledSockets(t, run.Trace.Events)
			if singles < tc.minConns || singles > tc.maxConns {
				t.Errorf("%d connections recorded one by one, want %d to %d", singles, tc.minConns, tc.maxConns)
			}
			assertSampledFiles(t, run)
			assertKeptCalls(t, run)
		})
	}
}

type sampleRun struct {
	Run
	facts map[string]map[string]string
}

func traceSampleLoad(t *testing.T, args ...string) sampleRun {
	t.Helper()
	h := newHarness(t)
	h.TracerArgs = append([]string{"-aggregate=false"}, args...)
	w, err := h.StartHelper(absPath(t, edgePeerDefault), "sample-load", "-dir", h.Tmp)
	if err != nil {
		t.Fatal(err)
	}
	run, err := h.Trace(w)
	if err != nil {
		t.Fatal(err)
	}
	if run.Loss.Lost != 0 {
		t.Fatalf("lost %d records:\n%s", run.Loss.Lost, run.Logged)
	}
	return sampleRun{run, readFacts(w)}
}

// assertSampledSockets checks every connection's totals in both directions
// and that both of its ends were judged alike, and returns how many
// connections were recorded one by one. A run is shorter than a time slot,
// so only one that crosses a slot's edge sees a connection both ways.
func assertSampledSockets(t *testing.T, events []schema.Event) int {
	t.Helper()
	sent, received := map[string]*callSums{}, map[string]*callSums{}
	accepts := 0
	add := func(m map[string]*callSums, e schema.Event) {
		if m[e.ConnID] == nil {
			m[e.ConnID] = &callSums{}
		}
		m[e.ConnID].add(e)
	}
	for _, e := range events {
		switch {
		case e.Event == schema.KindAccept4:
			accepts++
		case e.Args.Peek != nil:
		case e.Event == schema.KindSendto:
			add(sent, e)
		case e.Event == schema.KindRecvfrom:
			add(received, e)
		}
	}
	if accepts != sampleConns || len(sent) != sampleConns || len(received) != sampleConns {
		t.Fatalf("%d accepts, %d connections sent, %d received, want %d of each", accepts, len(sent),
			len(received), sampleConns)
	}
	extra, singles := 0, 0
	for conn, s := range sent {
		r := received[conn]
		if conn == "" || s.calls != r.calls || s.bytes != r.bytes || s.single != r.single {
			t.Errorf("connection %q: sent %+v, received %+v", conn, *s, *r)
		}
		extra += int(s.bytes) - sampleExchanges*(40+300) // the peeked message
		if s.single > 0 {
			singles++
		}
	}
	if extra != 5 {
		t.Errorf("%d bytes over the exchanges', want the peeked message's 5", extra)
	}
	return singles
}

// assertSampledFiles checks the three files that had one descriptor number
// in turn: each generation has its own writes and no other's.
func assertSampledFiles(t *testing.T, run sampleRun) {
	t.Helper()
	fd, err := strconv.Atoi(run.facts["files"]["fd"])
	if err != nil {
		t.Fatalf("facts %v: %v", run.facts, err)
	}
	writes, reads := map[uint32]*callSums{}, callSums{}
	var order []uint32
	for _, e := range run.Trace.Events {
		switch {
		case int(e.FD) != fd:
		case e.Event == schema.KindPwrite64:
			if writes[e.FDGen] == nil {
				writes[e.FDGen] = &callSums{}
				order = append(order, e.FDGen)
			}
			writes[e.FDGen].add(e)
		case e.Event == schema.KindPread64:
			reads.add(e)
		}
	}
	want := []callSums{{calls: 300, bytes: 3000}, {calls: 200, bytes: 4000}, {calls: 50, bytes: 1500}}
	if len(order) != len(want) {
		t.Fatalf("writes to %d files on fd %d, want %d", len(order), fd, len(want))
	}
	for i, gen := range order {
		if got := *writes[gen]; got.calls != want[i].calls || got.bytes != want[i].bytes {
			t.Errorf("file %d on fd %d: %+v, want %+v", i, fd, got, want[i])
		}
	}
	if reads.calls != 300 || reads.bytes != 3000 {
		t.Errorf("reads %+v, want 300 calls of 3000 bytes", reads)
	}
}

// assertKeptCalls checks what no share sheds: the failed writes, the slow
// read and the peek.
func assertKeptCalls(t *testing.T, run sampleRun) {
	t.Helper()
	failed, slow, peeks := 0, 0, 0
	for _, e := range run.Trace.Events {
		switch {
		case e.Event == schema.KindPwrite64 && e.Err == "EBADF":
			failed++
		case e.Event == schema.KindRead && strconv.Itoa(int(e.FD)) == run.facts["slow"]["fd"] && e.Bytes == 4 &&
			e.Args.Unsampled == nil && e.LatencyNS > 100e6:
			slow++
		case e.Args.Peek != nil:
			peeks++
		}
	}
	if failed != 3 || slow != 1 || peeks != 1 {
		t.Errorf("%d failed writes, %d slow reads and %d peeks as events, want 3, 1 and 1", failed, slow, peeks)
	}
}
