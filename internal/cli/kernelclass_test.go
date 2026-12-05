package cli

// The class comes from the fork record, as the kernel gave it (decision
// #48). The fakes have no kernel, so a test says which class a record has.
// A record without one is unknown, and counts as a target's.

import (
	"testing"

	"git.buetow.org/iormesh/internal/bpf"
	"git.buetow.org/iormesh/internal/correlate"
	"git.buetow.org/iormesh/internal/schema"
	"git.buetow.org/iormesh/internal/target"
	"git.buetow.org/iormesh/internal/types"
)

// classed is the fork record rec with class.
func classed(class types.Class, rec any) any {
	rec.(*types.TaskNewtaskEvent).ScopeFlags = class.Flags()
	return rec
}

// wantClass checks that pid, which started at 1, is traced at hop, and
// whether it counts as a target.
func (ft *followTest) wantClass(pid uint32, hop int) {
	ft.t.Helper()
	got, ok := ft.s.local.graph.traced(incarnation{pid, 1})
	if target := ft.s.isTarget(pid, 1); !ok || got != hop || target != (hop == 0) {
		ft.t.Fatalf("pid %d is at hop %s, traced %v, a target %v; want hop %s",
			pid, hopText(got), ok, target, hopText(hop))
	}
}

// TestForkClass: the class is the record's, and the creator only gives the
// hop. Its fork record is lost, so the session does not know it, or it
// knows a creator of the other class. Only followed is not a target: an
// unknown class and one no version knows count as one. None for a process
// the session has not taken on is an untraced child (decision #51): its
// entry, if any, is an earlier process's, which its bound refuses; neither
// it nor its own child is traced, and the session ends with its target.
func TestForkClass(t *testing.T) {
	for _, c := range []struct {
		name    string
		class   types.Class
		creator uint32
		hop     int // untraced: -1
	}{
		{"a followed creator's fork record is lost", types.ClassFollowed, 99, farHop},
		{"a target creator's fork record is lost", types.ClassTarget, 99, 0},
		{"followed, the session knows a target", types.ClassFollowed, 10, farHop},
		{"target, the session knows a followed creator", types.ClassTarget, 20, 0},
		{"followed, with its creator's hop", types.ClassFollowed, 20, 1},
		{"unknown, the session knows a followed creator", types.ClassUnknown, 20, 0},
		{"a class no version knows", types.Class(7), 20, 0},
		{"none, not taken on", types.ClassNone, 1, -1},
	} {
		t.Run(c.name, func(t *testing.T) {
			ft := newFollowTest(t, runConfig{})
			ft.up(20, 30, 31)
			ft.reveal(10, 20)
			ft.handle(classed(c.class, forkOf(c.creator, 30)))
			ft.handle(classed(c.class, forkOf(30, 31))) // its child
			for _, pid := range []uint32{30, 31} {
				if c.hop >= 0 {
					ft.wantClass(pid, c.hop)
				} else if _, ok := ft.s.local.graph.traced(incarnation{pid, 1}); ok || ft.s.live[pid] != 0 {
					t.Errorf("pid %d is traced %v, live %d; want an untraced child", pid, ok, ft.s.live[pid])
				}
			}
			ft.live[10] = false
			ft.handle(exitOf(10))
			mustEnded(t, ft.s, c.hop != 0, "target 10 has exited")
		})
	}
}

// TestForkClassOfTakenOn: the fork record of a peer comes after the
// session has taken it on. An untraced creator (none) leaves it followed at
// its hop, also without a limit. An unknown one makes it a target, as
// before, and so does a target's child's record. A followed creator leaves
// its hop if it is lower.
func TestForkClassOfTakenOn(t *testing.T) {
	for class, hop := range map[types.Class]int{types.ClassNone: 1, types.ClassUnknown: 0,
		types.ClassTarget: 0, types.ClassFollowed: 1} {
		ft := newFollowTest(t, runConfig{})
		ft.up(30)
		ft.reveal(10, 30)
		ft.wantAdded(30)
		ft.handle(classed(class, forkOf(1, 30)))
		ft.wantClass(30, hop)
		ft.live[10] = false
		ft.handle(exitOf(10))
		mustEnded(t, ft.s, hop != 0, "target 10 has exited")
	}
}

// TestFollowedHopUnknown: with a hop limit, the peers of a followed process
// of unknown hop are not followed, until a shorter path to it is found.
// Without one they are, and stderr says that their hop is unknown.
func TestFollowedHopUnknown(t *testing.T) {
	for limit, added := range map[int][]uint32{0: {40}, 2: nil} {
		ft := newFollowTest(t, runConfig{followHops: limit})
		ft.up(30, 40)
		ft.handle(classed(types.ClassFollowed, forkOf(99, 30)))
		ft.wantClass(30, farHop)
		ft.reveal(30, 40)
		ft.wantAdded(added...)
		if limit == 0 {
			ft.wantClass(40, farHop)
			ft.wantLog(1, "following pid 40 (hop unknown)")
		}
		ft.reveal(10, 30)
		ft.wantClass(30, 1)
		ft.wantAdded(40)
		ft.wantClass(40, 2)
	}
}

// TestSessionMadeTarget: the session makes a followed process a target. A
// peer taken on has no bound for a move until its activation record (the
// fakes send none), so the kernel still follows it (decision #52). Its
// children stay targets although their records say followed, also one
// forked before that whose record comes later, and so do theirs. With
// movedTarget, the kernel's class has changed, so records of both classes
// come.
func TestSessionMadeTarget(t *testing.T) {
	for _, moved := range []bool{false, true} {
		ft := newFollowTest(t, runConfig{})
		ft.up(20, 21, 22, 23)
		ft.reveal(10, 20)
		ft.handle(classed(types.ClassFollowed, forkOf(20, 21)))
		ft.wantClass(21, 1)
		set := ft.s.setTarget
		if moved {
			set = ft.s.movedTarget
		}
		if err := set(20, 1); err != nil {
			t.Fatal(err)
		}
		ft.wantClass(21, 0) // it was known already
		ft.handle(classed(types.ClassFollowed, forkOf(20, 22)))
		ft.wantClass(22, 0)
		ft.handle(classed(types.ClassFollowed, forkOf(22, 23)))
		ft.wantClass(23, 0)
		if gives := ft.s.local.graph.gives(incarnation{20, 1}, types.ClassTarget); gives != moved {
			t.Errorf("moved %v: its children's records can say target: %v", moved, gives)
		}
	}
}

// TestVerdictOnFollowed: the session takes on a process whose exec still
// waits for its verdict. The match makes it a target.
func TestVerdictOnFollowed(t *testing.T) {
	ft := newFollowTest(t, runConfig{spec: target.Spec{Pattern: "*app*"}})
	ft.up(20)
	ft.reveal(10, 20)
	ft.wantClass(20, 1)
	if err := ft.s.adopt(20, correlate.Identity{StartNS: 1}, 0); err != nil {
		t.Fatal(err)
	}
	ft.wantClass(20, 0)
	if !ft.s.local.graph.gives(incarnation{20, 1}, types.ClassTarget) {
		t.Error("its children's records cannot say target")
	}
}

// TestFollowLimitNamed: children without room are named once on stderr and
// counted in the summary, but are no lost records. Without following there
// is neither, not even if a tracer counted some.
func TestFollowLimitNamed(t *testing.T) {
	ft := newFollowTest(t, runConfig{})
	for _, refused := range []uint64{0, 3, 5} {
		ft.tr.setLosses(bpf.Losses{Refused: refused}, nil)
		if err := ft.s.poll(); err != nil {
			t.Fatal(err)
		}
	}
	ft.wantLog(1, "follow_limit")
	ft.wantLog(1, "follow_limit: 3 children of followed processes had no room")
	ft.wantLog(1, "unless the session moves one to the targets as a target's descendant")
	l := bpf.Losses{Refused: 5}
	if got := refusedText(runConfig{followLocal: true}, l); got != ", children of followed processes refused 5 (follow_limit)" {
		t.Errorf("the summary says %q", got)
	}
	if got := refusedText(runConfig{}, l); got != "" || l.Total() != 0 {
		t.Errorf("without following the summary says %q; %d lost records, want none", got, l.Total())
	}
	if err := ft.c.Close(); err != nil {
		t.Fatal(err)
	}
	for _, e := range readEvents(t, ft.dir) {
		if e.Event == schema.KindDrop {
			t.Errorf("a refused child is a drop event: %+v", e.Args)
		}
	}
}

// TestFollowLimitPattern: refused children are no longer said to include
// those of a process whose exec matched -pattern, in any session: it moves
// to the targets with its descendants (decision #52).
func TestFollowLimitPattern(t *testing.T) {
	for _, pattern := range []string{"", "*app*"} {
		ft := newFollowTest(t, runConfig{spec: target.Spec{Pattern: pattern}})
		ft.tr.setLosses(bpf.Losses{Refused: 3}, nil)
		if err := ft.s.poll(); err != nil {
			t.Fatal(err)
		}
		ft.wantLog(1, "follow_limit: 3 children of followed processes had no room")
		ft.wantLog(0, "matched -pattern")
	}
}

// TestFollowedRoom: only a session that follows gives followed processes
// room in the kernel.
func TestFollowedRoom(t *testing.T) {
	if off, on := followedRoom(runConfig{}), followedRoom(runConfig{followLocal: true}); off != 0 || on != bpf.DefaultFollowed {
		t.Errorf("room for %d followed processes without following, %d with it; want 0 and %d", off, on, bpf.DefaultFollowed)
	}
}

// TestZSameTick: a target's old process and the followed one that has its
// pid now start within one clock tick of a fork record of the old one. The
// child is a target's, also if the liveness check has seen both exit.
func TestZSameTick(t *testing.T) {
	for _, bothPast := range []bool{false, true} {
		ft := newFollowTest(t, runConfig{followHops: 2})
		ft.up(11, 20, 30)
		ft.handle(classed(types.ClassTarget, forkOf(10, 11))) // target 11, start 1
		ft.reveal(10, 20)
		ft.starts[11] = 5 * startTick
		ft.reveal(20, 11) // new 11: followed at hop 2
		ft.wantAdded(20, 11)
		if bothPast {
			ft.live[11] = false
			mustEnded(t, ft.s, false, "target 10 runs")
		}
		ft.handle(classed(types.ClassTarget, forkAt(11, 30, 5*startTick+1000))) // old 11's, same tick
		hop, ok := ft.s.local.graph.traced(incarnation{30, 1})
		ft.handle(exitAt(11, 5*startTick+2000)) // old 11's
		ft.live[10] = false
		ft.handle(exitAt(10, 6*startTick))
		done, err := ft.s.ended()
		if err != nil || !ok || hop != 0 || done {
			t.Errorf("next process past %v: the old target's child is at hop %d, traced %v, the session is over %v (%v); "+
				"want hop 0 and a session that goes on", bothPast, hop, ok, done, err)
		}
	}
}

// TestZThree: three processes of one pid. The first's exit record is lost,
// the second's was handled, and the third is live and makes a fork record
// in its first clock tick. The child is the third's.
func TestZThree(t *testing.T) {
	ft := newFollowTest(t, runConfig{followHops: 3})
	ft.up(11, 20, 21, 30)
	ft.handle(classed(types.ClassTarget, forkOf(10, 11))) // the first: a target
	ft.reveal(10, 20)
	ft.reveal(20, 21) // hop 2
	ft.starts[11] = 3 * startTick
	ft.reveal(20, 11) // the second: hop 2
	ft.handle(exitAt(11, 4*startTick+1))
	ft.starts[11] = 5 * startTick
	ft.reveal(21, 11) // the third: hop 3
	ft.handle(classed(types.ClassFollowed, forkAt(11, 30, 5*startTick+1000)))
	if hop, ok := ft.s.local.graph.traced(incarnation{30, 1}); !ok || hop != 3 {
		t.Errorf("the third process's child is at hop %d, traced %v; want hop 3 (the first is at 0, the second at 2)",
			hop, ok)
	}
}

// TestZPeerGoneAtAdoption: a peer forks and exits between its insert and
// the session's check that it still runs. It is not taken on, and its child
// is no target. No record is lost.
func TestZPeerGoneAtAdoption(t *testing.T) {
	ft := newFollowTest(t, runConfig{followHops: 1})
	ft.up(20, 22)
	orig := processAlive
	defer func() { processAlive = orig }()
	processAlive = func(pid uint32, start uint64) bool { return pid != 20 && orig(pid, start) }
	ft.reveal(10, 20)
	ft.handle(classed(types.ClassFollowed, forkAt(20, 22, 2)))
	ft.handle(exitAt(20, 3))
	ft.live[10] = false
	ft.handle(exitAt(10, 4))
	done, err := endedWithMarks(ft.s) // the end check's marks (decision #57) come at once
	if err != nil || ft.s.isTarget(22, 1) || !done {
		t.Errorf("the child of a peer that was not followed is a target %v, the session is over %v (%v); want false, true",
			ft.s.isTarget(22, 1), done, err)
	}
}
