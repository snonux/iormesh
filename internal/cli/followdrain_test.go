package cli

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"iormesh/internal/bpf"
	"iormesh/internal/schema"
	"iormesh/internal/types"
)

// busyDrain is a session that follows pid 20, whose target 10 has exited.
// pid 20 keeps the stream busy until the test ends.
func busyDrain(t *testing.T) (*followTest, <-chan string) {
	t.Helper()
	ft := newFollowTest(t, runConfig{})
	ft.up(20)
	ft.reveal(10, 20)
	ft.wantAdded(20)
	ft.live[10] = false
	ft.handle(exitOf(10))
	mustEnded(t, ft.s, true, "the target has exited")
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			select {
			case <-stop:
				return
			case ft.tr.records <- []any{}:
				time.Sleep(quietFor / 20)
			}
		}
	}()
	done := make(chan string, 1)
	go func() {
		reason, err := drainQuiet(context.Background(), ft.s)
		if err != nil {
			reason += ": " + err.Error()
		}
		done <- reason
	}()
	t.Cleanup(func() { close(stop); <-stopped })
	return ft, done
}

// shortDrain sets the drain's last resort.
func shortDrain(t *testing.T, d time.Duration) {
	t.Helper()
	old := followedDrainMax
	followedDrainMax = d
	t.Cleanup(func() { followedDrainMax = old })
}

// openOf is an open by pid of path, one record pair.
func openOf(pid uint32, at uint64, path string) []any {
	enter := &types.OpenEvent{EventType: types.ENTER_OPEN_EVENT, TraceId: types.SYS_ENTER_OPENAT, Time: at, Pid: pid, Tid: pid}
	copy(enter.Filename[:], path)
	return []any{enter, &types.RetEvent{EventType: types.EXIT_RET_EVENT, TraceId: types.SYS_EXIT_OPENAT,
		Time: at + 1, Pid: pid, Tid: pid, Ret: 3}}
}

// TestDrainKeepsTargetsLastRecords (review of phase 1): a followed process
// that stays busy cannot cut off the target's last records, however late
// they come. The drain goes on until the mark, which comes after them,
// even past a long quiet.
func TestDrainKeepsTargetsLastRecords(t *testing.T) {
	shortDrain(t, time.Minute)
	ft := newFollowTest(t, runConfig{})
	ft.up(20)
	ft.reveal(10, 20)
	ft.wantAdded(20)
	ft.live[10] = false
	done := make(chan string, 1)
	go func() {
		reason, _ := drainQuiet(context.Background(), ft.s)
		done <- reason
	}()
	select {
	case reason := <-done:
		t.Fatalf("the drain ended as %q before its mark", reason)
	case <-time.After(3 * quietFor):
	}
	ft.tr.records <- openOf(10, 600, "/tmp/last")
	ft.tr.records <- []any{bpf.DrainMark{}}
	select {
	case reason := <-done:
		if reason != schema.EndTargetsExited {
			t.Fatalf("drain ended as %q", reason)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the drain does not end after its mark")
	}
	if err := ft.c.Close(); err != nil {
		t.Fatal(err)
	}
	kindsSeen := kinds(readEvents(t, ft.dir))
	if !strings.Contains(kindsSeen, schema.KindOpenat) || strings.Contains(kindsSeen, schema.KindDrop) {
		t.Fatalf("kinds %s, want the target's last open and no drop", kindsSeen)
	}
}

// TestDrainStopsTracingPeers: at the drain the followed processes are no
// longer traced, so the stream can become quiet. Nor are children they
// fork meanwhile, nor is anything new followed. Targets' children stay.
func TestDrainStopsTracingPeers(t *testing.T) {
	ft := newFollowTest(t, runConfig{})
	ft.up(11, 20, 21, 30)
	ft.handle(forkOf(10, 11))
	ft.reveal(10, 20)
	if err := ft.s.beginDrain(); err != nil {
		t.Fatal(err)
	}
	ft.handle(forkOf(20, 21))
	ft.reveal(10, 30)
	ft.handle(connectRecord(10, 7))
	ft.handle(acceptRecord(20, 7))
	if !slices.Equal(ft.tr.removed, []uint32{20, 21}) || ft.tr.marks != 1 {
		t.Fatalf("removed %v with %d marks; want 20 and its child 21, and one mark", ft.tr.removed, ft.tr.marks)
	}
	ft.wantAdded(20)
}

// TestDrainCutOffIsLoss: a stream that never becomes quiet ends the drain
// after followedDrainMax, as a last resort. That is loss, in the trace
// and on stderr, whether the mark came or not.
func TestDrainCutOffIsLoss(t *testing.T) {
	for _, marked := range []bool{false, true} {
		shortDrain(t, 2*quietFor)
		ft, done := busyDrain(t)
		if marked {
			ft.tr.records <- []any{bpf.DrainMark{}}
		}
		select {
		case reason := <-done:
			if reason != schema.EndTargetsExited {
				t.Fatalf("drain ended as %q", reason)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("a busy stream keeps the drain going")
		}
		if err := ft.c.Close(); err != nil {
			t.Fatal(err)
		}
		drops := 0
		for _, e := range readEvents(t, ft.dir) {
			if e.Event == schema.KindDrop && e.Args.DropReason == nil && *e.Args.Lost >= 1 {
				drops++
			}
		}
		if drops != 1 {
			t.Errorf("marked %v: %d drop events, want one", marked, drops)
		}
		ft.wantLog(1, "cut off")
		who := "the targets' last records may be among them"
		if marked {
			who = "the targets' records are complete"
		}
		ft.wantLog(1, who)
	}
}

// TestDrainUnfollowed: without following, the drain asks for no mark,
// removes nothing and ends on quiet alone, as before.
func TestDrainUnfollowed(t *testing.T) {
	fakeProcs(t, 10)
	tr := newFakeTracer()
	s, _ := pidSession(t, tr, testCorrelator(t, t.TempDir()), 10)
	began := time.Now()
	reason, err := drainQuiet(context.Background(), s)
	if reason != schema.EndTargetsExited || err != nil {
		t.Fatalf("drainQuiet = %q, %v", reason, err)
	}
	if took := time.Since(began); tr.marks != 0 || len(tr.removed) != 0 || took < quietFor || took > 10*quietFor {
		t.Fatalf("%d marks, removed %v, took %v; want only the quiet", tr.marks, tr.removed, took)
	}
}
