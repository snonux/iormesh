package cli

import (
	"testing"
	"time"

	"git.buetow.org/iormesh/internal/bpf"
	"git.buetow.org/iormesh/internal/types"
)

// lateFork handles the fork record of child, which the kernel gave class
// and which had already exited (gone), or not.
func (ft *followTest) lateFork(parent, child uint32, class types.Class, gone bool) {
	ft.t.Helper()
	if gone {
		ft.starts[child] = 0
	} else {
		ft.up(child)
	}
	rec := forkOf(parent, child)
	rec.Time = 123456
	ft.handle(classed(class, rec))
}

// TestFollowDoubleFork (review of phase 1): a process keeps the class of
// its ancestors when the one between has exited before its fork record
// is handled, however late the next record comes. A followed process's
// grandchild stays followed: it is within the hop limit and does not
// keep the session going. A target's stays a target and does.
func TestFollowDoubleFork(t *testing.T) {
	for _, c := range []struct {
		name  string
		from  uint32
		hop   int
		ended bool
		class types.Class
	}{{"followed", 20, 1, true, types.ClassFollowed}, {"target", 10, 0, false, types.ClassTarget}} {
		t.Run(c.name, func(t *testing.T) {
			ft := newFollowTest(t, runConfig{followHops: 1})
			ft.up(20, 30)
			ft.reveal(10, 20)
			ft.lateFork(c.from, 21, c.class, true)
			ft.s.local.now = func() time.Time { return time.Now().Add(2 * exitedPeerFor) }
			if err := ft.s.retryPeers(); err != nil {
				t.Fatal(err)
			}
			ft.lateFork(21, 22, c.class, false)
			ft.handle(exitOf(21))
			hop, ok := ft.s.local.graph.traced(incarnation{22, 1})
			if !ok || hop != c.hop || ft.s.isTarget(22, 1) == c.ended {
				t.Fatalf("grandchild at hop %d, traced %v, a target %v; want hop %d, target %v",
					hop, ok, ft.s.isTarget(22, 1), c.hop, !c.ended)
			}
			ft.reveal(22, 30)
			if _, ok := ft.s.local.graph.traced(incarnation{30, 1}); ok == c.ended {
				t.Fatalf("the grandchild's peer is traced %v, want %v", ok, !c.ended)
			}
			ft.live[10] = false
			ft.handle(exitOf(10))
			mustEnded(t, ft.s, c.ended, "the target has exited")
		})
	}
}

// TestFollowGoneChildForgotten: a child that was gone is forgotten a while
// after its exit record. If that is lost, it is once a mark asked for
// since has come, and not before, however long that takes: until then its
// children's fork records may still be queued.
func TestFollowGoneChildForgotten(t *testing.T) {
	ft := newFollowTest(t, runConfig{})
	after := time.Duration(0)
	ft.s.local.now = func() time.Time { return time.Now().Add(after) }
	want := func(n int) {
		t.Helper()
		after += 2 * exitedPeerFor
		if err := ft.s.retryPeers(); err != nil {
			t.Fatal(err)
		}
		if got := len(ft.s.local.past); got != n {
			t.Fatalf("after %v: %d gone children remembered, want %d", after, got, n)
		}
	}
	ft.lateFork(10, 11, types.ClassTarget, true)
	ft.lateFork(10, 12, types.ClassTarget, true)
	left := exitOf(11)
	left.Time = 123460
	ft.handle(left)
	want(1)
	after += time.Hour
	want(1)
	if ft.tr.marks != 1 {
		t.Fatalf("%d marks asked for, want one for the child whose exit record is lost", ft.tr.marks)
	}
	ft.handle(bpf.DrainMark{})
	want(0)
}

// TestLateExitOfReusedPID: the exit record of a pid's earlier process,
// handled after the session took on the pid's new one, changes nothing,
// also if both fall into one clock tick, to which /proc rounds start
// times down. The new process's own exit counts. Following on or off.
func TestLateExitOfReusedPID(t *testing.T) {
	for _, follow := range []bool{true, false} {
		for name, start := range map[string]uint64{"a later tick": 5 * startTick, "the same tick": 3 * startTick} {
			t.Run(name, func(t *testing.T) {
				f := newFakePort(t)
				f.live[10], f.starts[10] = true, start
				dir := t.TempDir()
				c := testCorrelator(t, dir)
				cfg := runConfig{project: "p", followLocal: follow}
				cfg.spec.PIDs = []uint32{10}
				s := newSession(newFakeTracer(), c, cfg)
				if err := s.start([]uint32{10}); err != nil {
					t.Fatal(err)
				}
				late := exitOf(10)
				late.Time = 3*startTick + 5 // the earlier process's
				if err := s.handle(late); err != nil {
					t.Fatal(err)
				}
				if s.live[10] != start {
					t.Fatalf("live since %d, want the new process since %d", s.live[10], start)
				}
				f.live[10] = false
				own := exitOf(10)
				own.Time = 9 * startTick
				if err := s.handle(own); err != nil {
					t.Fatal(err)
				}
				if _, ok := s.live[10]; ok {
					t.Fatal("the new process's own exit does not count")
				}
			})
		}
	}
}
