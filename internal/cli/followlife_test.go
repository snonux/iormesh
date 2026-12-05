package cli

import (
	"testing"
	"time"

	"git.buetow.org/iormesh/internal/types"
)

// forkAt and exitAt are forkOf and exitOf for a record made at at.
func forkAt(parent, child uint32, at uint64) any {
	r := forkOf(parent, child)
	r.Time = at
	return r
}

func exitAt(pid uint32, at uint64) any {
	r := exitOf(pid)
	r.Time = at
	return r
}

// TestForkAfterLivenessCheck (phase 2 review): no record is lost, but the
// parent is gone by the liveness check before its fork record is handled.
// The child keeps the parent's class all the same, however long the
// record waited: a followed process's stays followed, within the hop limit
// and not holding the session up, and a target's stays a target.
func TestForkAfterLivenessCheck(t *testing.T) {
	for _, c := range []struct {
		name   string
		parent uint32
		hop    int
		class  types.Class
	}{{"followed", 20, 1, types.ClassFollowed}, {"target", 11, 0, types.ClassTarget}} {
		for _, late := range []time.Duration{0, 2 * exitedPeerFor} {
			t.Run(c.name+" "+late.String(), func(t *testing.T) {
				ft := newFollowTest(t, runConfig{followHops: 1})
				ft.up(11, 20, 22)
				ft.handle(forkOf(10, 11))
				ft.reveal(10, 20)
				ft.live[c.parent] = false
				mustEnded(t, ft.s, false, "target 10 runs")
				ft.s.local.now = func() time.Time { return time.Now().Add(late) }
				if err := ft.s.retryPeers(); err != nil {
					t.Fatal(err)
				}
				ft.handle(classed(c.class, forkAt(c.parent, 22, 2)))
				ft.handle(exitAt(c.parent, 3))
				hop, ok := ft.s.local.graph.traced(incarnation{22, 1})
				if !ok || hop != c.hop || ft.s.isTarget(22, 1) != (c.hop == 0) {
					t.Fatalf("child at hop %d, traced %v, a target %v; want hop %d", hop, ok,
						ft.s.isTarget(22, 1), c.hop)
				}
				ft.live[10], ft.live[11] = false, false
				ft.handle(exitAt(10, 4))
				mustEnded(t, ft.s, c.hop != 0, "targets 10 and 11 have exited")
			})
		}
	}
}

// TestForkOfReplacedProcess: the records a pid's earlier process left in
// the queue are its own, also after the session took on the pid's new
// process: whether the liveness check saw the old one exit or not, and
// whether its exit record comes or is lost. The new one's records are its
// own too.
func TestForkOfReplacedProcess(t *testing.T) {
	for _, checked := range []bool{false, true} {
		for _, lost := range []bool{false, true} {
			ft := newFollowTest(t, runConfig{followHops: 2})
			ft.up(11, 20, 30, 31)
			ft.handle(forkOf(10, 11)) // 11 is a target's child, so a target
			ft.reveal(10, 20)
			if checked {
				ft.live[11] = false
				mustEnded(t, ft.s, false, "target 10 runs")
				ft.live[11] = true
			}
			ft.starts[11] = 5 * startTick // another process, a peer of 20
			ft.reveal(20, 11)
			ft.wantAdded(20, 11)
			ft.handle(classed(types.ClassTarget, forkAt(11, 30, 2*startTick)))
			if !lost {
				ft.handle(exitAt(11, 3*startTick))
			}
			ft.handle(classed(types.ClassFollowed, forkAt(11, 31, 7*startTick)))
			for pid, want := range map[uint32]int{30: 0, 31: 2} {
				if hop, ok := ft.s.local.graph.traced(incarnation{pid, 1}); !ok || hop != want {
					t.Errorf("checked %v, exit lost %v: child %d at hop %d, traced %v; want hop %d",
						checked, lost, pid, hop, ok, want)
				}
			}
			if ft.s.live[11] != 5*startTick {
				t.Errorf("checked %v, exit lost %v: pid 11 is live since %d", checked, lost, ft.s.live[11])
			}
		}
	}
}

// TestGoneChildReplaced: a child that had exited by its fork record and
// whose exit record was lost does not stand for a running process taken on
// under its pid: its records are the running one's.
func TestGoneChildReplaced(t *testing.T) {
	ft := newFollowTest(t, runConfig{followHops: 2})
	ft.up(20, 31, 32)
	ft.reveal(10, 20)
	ft.lateFork(20, 21, types.ClassFollowed, true) // at 123456, hop 1
	ft.up(21)
	ft.starts[21] = 5 * startTick
	ft.reveal(10, 20, 21)
	ft.handle(classed(types.ClassFollowed, forkAt(21, 31, 7*startTick)))
	if kin := ft.s.local.graph.kin(incarnation{31, 1}); kin[0].StartNS != 5*startTick {
		t.Fatalf("the child's parent is %+v, want the running process", kin[0])
	}
	rec := tcpRecord(21, tcpSynSentRec, tcpEstablishedRec, 40000, 8080)
	rec.Time = 8 * startTick
	ft.handle(rec)
	for q := range ft.s.local.finder.pending {
		if q.PID != 21 || q.StartNS != 5*startTick {
			t.Fatalf("the connection is credited to pid %d since %d, not the running process", q.PID, q.StartNS)
		}
	}
	if len(ft.s.local.finder.pending) != 1 {
		t.Fatal("the running process's connection starts no lookup")
	}
}
