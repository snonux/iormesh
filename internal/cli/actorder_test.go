package cli

// Decision #51's take-on as the session uses it: the tracer's TakeOn (the
// pidfd, the bound, the check, then the word; never an undo), the start
// targets the tracer took on at load, and no take-on of a running peer or
// port owner on a kernel without exact starts. The fake's TakeOn follows
// the real order (fakeTracer.TakeOn).

import (
	"slices"
	"strings"
	"testing"
	"time"

	"iormesh/internal/bpf"
	"iormesh/internal/target"
)

// TestActStartTargetAdopted: a start target is taken on like any running
// process, by the tracer at load (#51), and the session counts it. One that
// died during the load was not taken on: its pid, which another process
// may have now, is nothing the session counts or touches.
func TestActStartTargetAdopted(t *testing.T) {
	ot := newOrderTest(t, false)
	if !slices.Equal(ot.tr.taken, []uint32{10}) || len(ot.tr.added) != 0 || ot.s.live[10] == 0 {
		t.Fatalf("start taken on %v, written later %v, live %v; want pid 10 taken on at load and live",
			ot.tr.taken, ot.tr.added, ot.s.live)
	}
	gone := newFakeTracer()
	gone.exited = map[uint32]bool{10: true} // pid 10 is another process's now
	ot.tr, ot.s.tr, ot.s.live = gone, gone, map[uint32]uint64{}
	if err := ot.s.start([]uint32{10}); err != nil {
		t.Fatal(err)
	}
	if _, ok := ot.s.live[10]; ok || len(gone.removed) != 0 {
		t.Errorf("a target gone during the load: live %v, removed %v; want neither", ot.s.live, gone.removed)
	}
}

// TestActExactVerdict: a verdict acts only on the pending entry of the
// exec it judged (#51). Two matching execs of pid 70: the session passes
// each record's time, and the fake kernel adopts only the one whose
// pending word it still holds, the later one. Decides: the exec's time as
// an exact word.
func TestActExactVerdict(t *testing.T) {
	fakeProcs(t)
	tr := newFakeTracer()
	c := testCorrelator(t, t.TempDir())
	s := patternSession(t, tr, c)
	tr.pendingExec = map[uint32]uint64{70: 60}
	for _, at := range []uint64{50, 60} {
		if err := s.handle(execRecord(70, at, "/jdk/bin/java", "java", "iormesh.test.NoSuchRestartApp")); err != nil {
			t.Fatal(err)
		}
	}
	if !slices.Equal(tr.verdicts, []uint64{50, 60}) || len(tr.adopted) != 1 {
		t.Errorf("verdicts for %v, adopted %v; want each exec's own time and one adoption", tr.verdicts, tr.adopted)
	}
}

// TestSessionSweeps: the session has the tracer sweep the words that never
// activate (#51, flaw C) once per bpf.SweepAge, not at every poll.
func TestSessionSweeps(t *testing.T) {
	ot := newOrderTest(t, false)
	for range 3 {
		if err := ot.s.poll(); err != nil {
			t.Fatal(err)
		}
	}
	ot.s.swept = ot.s.swept.Add(-bpf.SweepAge)
	if err := ot.s.poll(); err != nil {
		t.Fatal(err)
	}
	if ot.tr.sweeps != 2 {
		t.Errorf("%d sweeps in four polls, the last one a sweep's age later; want 2", ot.tr.sweeps)
	}
}

// TestNoStartsNoPeer: on a kernel without exact starts no running peer is
// taken on (#51), and one line says why, however many are found.
func TestNoStartsNoPeer(t *testing.T) {
	ft := newFollowTest(t, runConfig{})
	ft.tr.noStarts = true
	ft.up(20, 21)
	ft.reveal(10, 20)
	ft.reveal(10, 21)
	ft.wantAdded()
	ft.wantLog(1, "no exact process start")
}

// TestNoStartsNoOwner: on a kernel without exact starts a port session
// takes no new owner on (#51), and one line says why.
func TestNoStartsNoOwner(t *testing.T) {
	f := newFakePort(t)
	app := target.Owner{Exe: "/usr/bin/app", UID: 1000}
	f.live[10], f.owners[10], f.holders = true, app, []uint32{10}
	tr := newFakeTracer()
	tr.noStarts = true
	s, log := portSession(t, f, testCorrelator(t, t.TempDir()), tr, time.Minute, 10)
	f.live[10] = false
	mustEnded(t, s, false, "no target, within the grace")
	for _, owner := range []uint32{22, 23} {
		f.now = f.now.Add(2 * time.Second)
		f.live[owner], f.owners[owner], f.holders = true, app, []uint32{owner}
		mustEnded(t, s, false, "within the grace")
	}
	if len(tr.added) != 0 || strings.Count(log.String(), "no exact process start") != 1 {
		t.Errorf("owners taken on %v; stderr:\n%s\nwant none and one line", tr.added, log.String())
	}
}
