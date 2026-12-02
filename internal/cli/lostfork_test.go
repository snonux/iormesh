package cli

// A process that was followed is a target of the session, but some of its
// children still get the followed class from the kernel (decision #48,
// open until oq4). If a fork record is lost, only the class in the next one
// says whose the child is. Each record here has the class that the kernel
// gives it, as the fakes have no kernel.

import (
	"slices"
	"testing"
	"time"

	"iormesh/internal/target"
	"iormesh/internal/types"
)

// TestPatternLostChildKeepsSession: the exec of the followed 20 matches the
// pattern, so it is a target, but the kernel still follows it. Its child
// 21's fork record is lost, so 21's child 22 has an unknown hop. That does
// not end the session, also once all others, or all, have exited: a pattern
// session is never over.
func TestPatternLostChildKeepsSession(t *testing.T) {
	// Like patternSession's, it matches no process on the test host.
	ft := newFollowTest(t, runConfig{spec: target.Spec{Pattern: "*iormesh.test.NoSuchRestartApp*"}})
	ft.up(20, 21, 22)
	ft.reveal(10, 20)
	ft.wantClass(20, 1)
	exec := execRecord(20, 2, "/usr/bin/app", "app", "iormesh.test.NoSuchRestartApp")
	exec.EventType = types.PROCESS_ARGV_EVENT
	ft.handle(exec)
	ft.wantClass(20, 0)
	if len(ft.tr.targeted) != 0 {
		t.Fatalf("targets added %v; want none, as the kernel still follows 20 (oq4)", ft.tr.targeted)
	}
	ft.handle(classed(types.ClassFollowed, forkOf(21, 22)))
	ft.wantClass(22, farHop)
	for _, gone := range [][]uint32{{10, 20, 21}, {22}} {
		for _, pid := range gone {
			ft.live[pid] = false
			ft.handle(exitOf(pid))
		}
		if ft.s.over() {
			t.Errorf("%v have exited: the pattern session is over", gone)
		}
		mustEnded(t, ft.s, false, "a pattern session")
	}
}

// TestKnownLimitPortOwnerOldChild records a KNOWN LIMIT, not what the
// session should do: it ends while 23, which descends from a target, runs.
// oq4 moves a promoted process's descendants too and must REVERSE this
// test: 23 is then a target and keeps the session going.
//
//  1. The followed 20 forks 21 and then becomes the port's owner. The
//     kernel moves 20 to target_map, but 21 keeps the followed class.
//  2. 21 forks 22, whose fork record is lost.
//  3. 22 forks 23. Its record says followed, and its creator is unknown.
//  4. 20, 21 and 22 exit, and no new owner comes within the grace.
func TestKnownLimitPortOwnerOldChild(t *testing.T) {
	ft := followedOwner(t)
	ft.up(21, 22, 23)
	ft.handle(classed(types.ClassFollowed, forkOf(20, 21)))
	ft.wantClass(21, 1)
	mustEnded(t, ft.s, false, "the followed process owns the port")
	ft.wantClass(20, 0)
	ft.wantClass(21, 0) // only in the session
	graph, owner := ft.s.local.graph, incarnation{20, 1}
	if !slices.Equal(ft.tr.targeted, []uint32{20}) || !graph.gives(owner, types.ClassFollowed) ||
		!graph.gives(owner, types.ClassTarget) {
		t.Fatalf("targets added %v; want 20, with children of both classes (movedTarget)", ft.tr.targeted)
	}

	// Nothing handles a fork record of 22.
	ft.handle(classed(types.ClassFollowed, forkOf(22, 23)))
	if hop, ok := graph.traced(incarnation{23, 1}); !ok || hop != farHop {
		t.Errorf("23 is at hop %s, traced %v; until oq4 its hop is unknown", hopText(hop), ok)
	}
	mustEnded(t, ft.s, false, "20 and 21 run")

	ft.holders = nil
	for _, pid := range []uint32{20, 21, 22} {
		ft.live[pid] = false
		ft.handle(exitOf(pid))
	}
	mustEnded(t, ft.s, false, "within the grace")
	ft.now = ft.now.Add(time.Minute)
	if !ft.live[23] || ft.s.live[23] != 1 {
		t.Fatalf("23 runs %v, live since %d in the session; want it to run", ft.live[23], ft.s.live[23])
	}
	mustEnded(t, ft.s, true, "KNOWN LIMIT until oq4: the grace is over, and 23 still runs")
	ft.wantLog(1, "port 8080: no new owner within 1m0s")
}
