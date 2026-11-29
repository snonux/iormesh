package cli

import (
	"testing"
	"time"
)

// lateFork handles the fork record of child, which had already exited
// (gone), or not.
func (ft *followTest) lateFork(parent, child uint32, gone bool) {
	ft.t.Helper()
	if gone {
		ft.starts[child] = 0
	} else {
		ft.up(child)
	}
	rec := forkOf(parent, child)
	rec.Time = 123456
	ft.handle(rec)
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
	}{{"followed", 20, 1, true}, {"target", 10, 0, false}} {
		t.Run(c.name, func(t *testing.T) {
			ft := newFollowTest(t, runConfig{followHops: 1})
			ft.up(20, 30)
			ft.reveal(10, 20)
			ft.lateFork(c.from, 21, true)
			ft.s.local.now = func() time.Time { return time.Now().Add(2 * exitedPeerFor) }
			if err := ft.s.retryPeers(); err != nil {
				t.Fatal(err)
			}
			ft.lateFork(21, 22, false)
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

// TestFollowGoneChildForgotten: a child that was gone is forgotten after
// its exit record and, should that be lost, after goneChildFor.
func TestFollowGoneChildForgotten(t *testing.T) {
	ft := newFollowTest(t, runConfig{})
	ft.lateFork(10, 11, true)
	ft.lateFork(10, 12, true)
	ft.handle(exitOf(11))
	for _, c := range []struct {
		after time.Duration
		want  int
	}{{2 * exitedPeerFor, 1}, {2 * goneChildFor, 0}} {
		ft.s.local.now = func() time.Time { return time.Now().Add(c.after) }
		for range 2 {
			if err := ft.s.retryPeers(); err != nil {
				t.Fatal(err)
			}
			ft.s.local.now = func() time.Time { return time.Now().Add(c.after + 2*exitedPeerFor) }
		}
		if n := len(ft.s.local.gone); n != c.want {
			t.Fatalf("after %v: %d gone children remembered, want %d", c.after, n, c.want)
		}
	}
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
