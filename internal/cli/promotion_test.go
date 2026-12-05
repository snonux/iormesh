package cli

// Decision #52: a followed process that becomes a target takes its
// descendants along, in the kernel too, each with its own identity as the
// bound, and a followed process's activation record names its creator, so
// a lost fork record hides no descendant. Each record has what the kernel
// makes, as the fakes have no kernel; /proc starts are startTick, the tick
// of every exact start here. These tests reverse what jq4 recorded as
// known limits (TestPatternLostChildKeepsSession and
// TestKnownLimitPortOwnerOldChild, which ended a port session while a
// target's descendant ran).

import (
	"slices"
	"strings"
	"testing"
	"time"

	"git.buetow.org/iormesh/internal/schema"
	"git.buetow.org/iormesh/internal/target"
	"git.buetow.org/iormesh/internal/types"
)

// actLinked is the activation record of pid's followed process that
// started at start (exact), with the link its fork hook wrote: creator,
// which started at cstart (exact).
func actLinked(pid uint32, start uint64, creator uint32, cstart uint64) *types.ActivationEvent {
	r := actAt(pid, start, start+1, types.ClassFollowed)
	r.CreatorPid, r.CreatorStart = creator, cstart
	return r
}

// wantHop checks that pid, whose /proc start is startTick, is traced at
// hop, and whether it counts as a target.
func (ft *followTest) wantHop(pid uint32, hop int) {
	ft.t.Helper()
	got, ok := ft.s.local.graph.traced(incarnation{pid, startTick})
	if target := ft.s.isTarget(pid, startTick); !ok || got != hop || target != (hop == 0) {
		ft.t.Fatalf("pid %d is at hop %s, traced %v, a target %v; want hop %s",
			pid, hopText(got), ok, target, hopText(hop))
	}
}

// wantPromoted checks the moves the session asked of the tracer.
func (ft *followTest) wantPromoted(want ...promotion) {
	ft.t.Helper()
	if !slices.Equal(ft.tr.promoted, want) {
		ft.t.Fatalf("moved %v, want %v; stderr:\n%s", ft.tr.promoted, want, ft.log.String())
	}
}

// patternFollowTest is a pattern session whose followed 20 runs.
func patternFollowTest(t *testing.T, pattern string, pids ...uint32) *followTest {
	t.Helper()
	ft := newFollowTest(t, runConfig{spec: target.Spec{Pattern: pattern}})
	for _, pid := range pids {
		ft.starts[pid] = startTick
	}
	ft.up(pids...)
	ft.reveal(10, 20)
	ft.wantHop(20, 1)
	return ft
}

// matchedExec is 20's exec that matches the pattern, by the process that
// started at startTick+3 (exact).
func matchedExec() *types.ExecArgvEvent {
	exec := execRecord(20, 2*startTick, "/usr/bin/app", "app", "iormesh.test.NoSuchRestartApp")
	exec.EventType, exec.LeaderStart = types.PROCESS_ARGV_EVENT, startTick+3
	return exec
}

// TestPatternMatchPromotes reverses TestPatternLostChildKeepsSession. The
// exec of the followed 20 matches the pattern: the session moves 20 with
// the exec's exact start as its bound. 21's fork record is lost, but its
// activation record names 20, so 21 moves too, with its own exact start,
// and 22's followed fork record then has a known creator at hop 0: 22 moves
// with its fork bound. None has an unknown hop, and the exec event links
// 20 to the app. Before #52: no move, and 22 at an unknown hop.
func TestPatternMatchPromotes(t *testing.T) {
	const pattern = "*iormesh.test.NoSuchRestartApp*"
	ft := patternFollowTest(t, pattern, 20, 21, 22)
	ft.handle(matchedExec())
	ft.wantHop(20, 0)
	ft.wantPromoted(promotion{20, startTick + 3})
	ft.handle(actLinked(21, startTick+5, 20, startTick+3))
	ft.wantHop(21, 0)
	ft.handle(classed(types.ClassFollowed, forkAt(21, 22, 3*startTick)))
	ft.wantHop(22, 0)
	ft.wantPromoted(promotion{20, startTick + 3}, promotion{21, startTick + 5}, promotion{22, 3 * startTick})
	if len(ft.tr.targeted) != 0 {
		t.Errorf("take-ons %v: a move is no new take-on", ft.tr.targeted)
	}
	if err := ft.c.Close(); err != nil {
		t.Fatal(err)
	}
	linked := 0
	for _, e := range readEvents(t, ft.dir) {
		switch {
		case e.Event == schema.KindExec && e.PID == 20 && e.Args.Pattern != nil && *e.Args.Pattern == pattern:
			linked++
		case e.Event == schema.KindAttach && e.PID == 20 && e.Args.Pattern != nil:
			t.Errorf("an attach with a pattern for 20: %+v", e)
		}
	}
	if linked != 1 {
		t.Errorf("%d exec events of 20 with the pattern, want 1", linked)
	}
}

// TestStaleExecMovesNothing (review U1 of task oq4): the matching exec
// record is of an earlier process of pid 20 (exact start startTick+3),
// which has exited; the session follows 20's next process, whose /proc
// start is 2*startTick, and its followed child 21. The record must not make
// that process a target: no move, 20 stays at hop 1, and no exec event
// links it to the app.
func TestStaleExecMovesNothing(t *testing.T) {
	staleExecMovesNothing(t, matchedExec())
}

// TestStaleExecNoStartMovesNothing (task ps4) is TestStaleExecMovesNothing
// with a record that has no start (a failed start read, or a kernel
// without the fields): the exec's time, before the live process's /proc
// start, shows the record is an earlier process's. Before ps4 a record
// without a start was taken as the live process's, and moved 20 and 21.
func TestStaleExecNoStartMovesNothing(t *testing.T) {
	exec := matchedExec()
	exec.Time, exec.LeaderStart = startTick+4, 0
	staleExecMovesNothing(t, exec)
}

// staleExecMovesNothing runs exec, an exec record of an earlier process of
// pid 20, against 20's next process and its followed child 21.
func staleExecMovesNothing(t *testing.T, exec *types.ExecArgvEvent) {
	t.Helper()
	const pattern = "*iormesh.test.NoSuchRestartApp*"
	ft := newFollowTest(t, runConfig{spec: target.Spec{Pattern: pattern}})
	ft.starts[20], ft.starts[21] = 2*startTick, 2*startTick+5
	ft.up(20, 21)
	ft.reveal(10, 20)
	ft.handle(classed(types.ClassFollowed, forkAt(20, 21, 2*startTick+10)))
	ft.handle(exec)
	ft.wantPromoted()
	for _, p := range []incarnation{{20, 2 * startTick}, {21, 2*startTick + 5}} {
		if hop, ok := ft.s.local.graph.traced(p); !ok || hop != 1 || ft.s.isTarget(p.pid, p.start) {
			t.Fatalf("%v is at hop %s, traced %v; want hop 1, not a target", p, hopText(hop), ok)
		}
	}
	if err := ft.c.Close(); err != nil {
		t.Fatal(err)
	}
	for _, e := range readEvents(t, ft.dir) {
		if e.Event == schema.KindExec && e.Args.Pattern != nil {
			t.Errorf("an exec event with the pattern: %+v", e)
		}
	}
}

// TestStaleExecSameTickMovesNothing (task ps4): two processes of pid 20
// started within one clock tick. The live one's activation record gave
// the correlator its exact start, startTick+7; the matching exec record is
// the earlier one's (startTick+3). The ticks agree, but the exact starts
// the correlator knows do not (Correlator.StampOf, as for an exit): no
// move, and 20 stays at hop 1. Before ps4 the tick alone decided, and 20
// moved.
func TestStaleExecSameTickMovesNothing(t *testing.T) {
	ft := patternFollowTest(t, "*iormesh.test.NoSuchRestartApp*", 20)
	ft.handle(actAt(20, startTick+7, startTick+8, types.ClassFollowed))
	ft.handle(matchedExec())
	ft.wantPromoted()
	ft.wantHop(20, 1)
}

// TestExecNoStartPromotes (ps4's review): a matching exec record without a
// start (a failed start read, or a kernel without the fields) made at or
// after the live process's /proc start is that process's own: the followed
// 20 becomes a target (hop 0), and its exec event links it to the app.
// ps4's two tests of such records are negative; this one guards a real
// promotion against being missed.
func TestExecNoStartPromotes(t *testing.T) {
	const pattern = "*iormesh.test.NoSuchRestartApp*"
	for _, at := range []uint64{startTick, 2 * startTick} {
		ft := patternFollowTest(t, pattern, 20)
		exec := matchedExec()
		exec.Time, exec.LeaderStart = at, 0
		ft.handle(exec)
		ft.wantHop(20, 0)
		if err := ft.c.Close(); err != nil {
			t.Fatal(err)
		}
		linked := 0
		for _, e := range readEvents(t, ft.dir) {
			if e.Event == schema.KindExec && e.PID == 20 && e.Args.Pattern != nil && *e.Args.Pattern == pattern {
				linked++
			}
		}
		if linked != 1 {
			t.Errorf("exec at %d: %d exec events of 20 with the pattern, want 1", at, linked)
		}
	}
}

// TestRefusedTargetWordOfFollowedTarget (review of task oq4): 21, forked
// followed by the promoted 20, is a target in the session (hop 0), but
// target_map is full, so the kernel still follows it. Its first event
// refuses a stale target word of the pid and then activates its followed
// word, as the pid's next record. The refusal must wait for that record,
// as for any process the kernel follows: 21 stays live. Judged by the hop,
// as before, 21 left the live set at the refusal.
func TestRefusedTargetWordOfFollowedTarget(t *testing.T) {
	ft := patternFollowTest(t, "*iormesh.test.NoSuchRestartApp*", 20, 21)
	ft.tr.full = map[uint32]bool{21: true}
	ft.handle(matchedExec())
	ft.handle(classed(types.ClassFollowed, forkAt(20, 21, startTick+10)))
	ft.wantHop(21, 0)
	ft.handle(refusalAt(21, startTick+5, startTick+2, types.ClassTarget))
	if ft.s.live[21] != startTick {
		t.Fatalf("21 is live since %d after the refusal of its target word; want %d", ft.s.live[21], startTick)
	}
	ft.handle(actAt(21, startTick+5, startTick+20, types.ClassFollowed))
	if ft.s.live[21] != startTick {
		t.Fatalf("21 is live since %d after its followed activation; want %d", ft.s.live[21], startTick)
	}
}

// TestPortOwnerOldChildKeepsSession reverses
// TestKnownLimitPortOwnerOldChild. The followed 20 forks 21 and becomes
// the port's owner; 21 moves with its fork bound. 21 forks 22, whose fork
// record is lost: 22's activation record names 21, so 22 is known, live
// and moved. 22 forks 23, whose record has 22 as its creator: 23 is a
// target. 20, 21 and 22 exit, no new owner comes, and the grace is over:
// the session goes on while 23 runs.
func TestPortOwnerOldChildKeepsSession(t *testing.T) {
	ft := newFollowPortTest(t)
	for _, pid := range []uint32{20, 21, 22, 23} {
		ft.starts[pid] = startTick
	}
	ft.up(20, 21, 22, 23)
	ft.reveal(10, 20)
	ft.wantAdded(20)
	ft.handle(classed(types.ClassFollowed, forkAt(20, 21, startTick+10)))
	ft.live[10], ft.holders = false, nil
	ft.handle(exitOf(10))
	mustEnded(t, ft.s, false, "within the grace")
	ft.now = ft.now.Add(2 * time.Second)
	ft.holders = []uint32{20}
	mustEnded(t, ft.s, false, "the followed process owns the port")
	ft.wantHop(21, 0)
	ft.wantPromoted(promotion{21, startTick + 10})

	ft.handle(actLinked(22, startTick+20, 21, startTick+5))
	ft.wantHop(22, 0)
	if ft.s.live[22] != startTick {
		t.Fatalf("22 is live since %d; want %d, from its activation record", ft.s.live[22], startTick)
	}
	ft.handle(classed(types.ClassFollowed, forkAt(22, 23, 2*startTick)))
	ft.wantHop(23, 0)
	ft.wantPromoted(promotion{21, startTick + 10}, promotion{22, startTick + 20}, promotion{23, 2 * startTick})

	ft.holders = nil
	for _, pid := range []uint32{20, 21, 22} {
		ft.live[pid] = false
		ft.handle(exitAt(pid, 3*startTick))
	}
	mustEnded(t, ft.s, false, "within the grace")
	ft.now = ft.now.Add(time.Minute)
	mustEnded(t, ft.s, false, "23, a target's descendant, still runs")
	ft.live[23] = false
	mustEnded(t, ft.s, false, "the activation pass before the end, which starts the grace")
	ft.now = ft.now.Add(2 * time.Minute)
	mustEnded(t, ft.s, true, "nothing runs, and the grace is over")
}

// TestPromotionGoneDescendant: 20 forks 21 and 22 while followed. 21 has
// exited when 20's exec matches: its move finds it gone (the identity), so
// nothing is written for its pid. 22's move finds target_map full: 22
// stays followed in the kernel and a target in the session, one line names
// it, the summary counts it, and the session goes on.
func TestPromotionGoneDescendant(t *testing.T) {
	ft := patternFollowTest(t, "*iormesh.test.NoSuchRestartApp*", 20, 21, 22)
	ft.handle(classed(types.ClassFollowed, forkAt(20, 21, startTick+10)))
	ft.handle(classed(types.ClassFollowed, forkAt(20, 22, startTick+11)))
	ft.live[21] = false
	ft.tr.full = map[uint32]bool{22: true}
	ft.handle(matchedExec())
	ft.wantPromoted(promotion{20, startTick + 3})
	ft.wantHop(22, 0)
	ft.wantLog(1, "pid 22, a target's descendant, could not be moved to the targets")
	mustEnded(t, ft.s, false, "a pattern session")
	if text := ft.s.activationText(); !strings.Contains(text, "descendants not moved to the targets 1") {
		t.Errorf("summary %q does not count the descendant not moved", text)
	}
}

// TestPortPassBeforeEnd (decision #52, the orchestrator's answer): a port
// session runs the activation pass once before it ends, so a descendant
// whose fork record was lost and that has made no record yet shows itself.
// Since decision #57 that pass is the end check's, with a mark after it,
// which mustEnded hands in.
func TestPortPassBeforeEnd(t *testing.T) {
	ft := newFollowPortTest(t)
	ft.live[10], ft.holders = false, nil
	ft.handle(exitOf(10))
	mustEnded(t, ft.s, false, "the activation pass first")
	if ft.tr.fullPasses != 1 {
		t.Fatalf("%d activation passes, want 1 before the end", ft.tr.fullPasses)
	}
	ft.now = ft.now.Add(2 * time.Minute)
	mustEnded(t, ft.s, true, "nothing runs, and the grace is over")
	if ft.tr.fullPasses != 1 {
		t.Fatalf("%d activation passes, want 1", ft.tr.fullPasses)
	}
}

// TestUnknownTargetJoinsLive (decision #52, the orchestrator's answer): an
// activation record of the target class of a process the session does not
// know, a target's child whose fork record was lost, adds it to the live
// set, as a target: the session does not end while it runs.
func TestUnknownTargetJoinsLive(t *testing.T) {
	ft := newFollowTest(t, runConfig{spec: target.Spec{}})
	ft.starts[30] = startTick
	ft.up(30)
	ft.handle(actAt(30, startTick+2, startTick+3, types.ClassTarget))
	if ft.s.live[30] != startTick {
		t.Fatalf("30 is live since %d; want %d, from its activation record", ft.s.live[30], startTick)
	}
	ft.live[10] = false
	ft.handle(exitOf(10))
	mustEnded(t, ft.s, false, "30, a target, runs")
}

// TestUnknownTargetJoinsLiveNoFollow is TestUnknownTargetJoinsLive in a
// session that does not follow: the live set is the session's, not the
// follow graph's, so the record adds 31 there too (#52).
func TestUnknownTargetJoinsLiveNoFollow(t *testing.T) {
	ot := newOrderTest(t, false)
	ot.starts[31] = startTick
	ot.live[31] = true
	ot.handle(actAt(31, startTick+2, startTick+3, types.ClassTarget))
	if ot.s.live[31] != startTick {
		t.Fatalf("31 is live since %d; want %d, from its activation record", ot.s.live[31], startTick)
	}
	ot.live[10], ot.live[30] = false, false
	ot.handle(exitOf(10))
	mustEnded(t, ot.s, false, "31, a target, runs")
}
