package cli

// Decision #51's take-on as the session uses it: the tracer's TakeOn (the
// pidfd, the bound, the check, then the word; never an undo), the start
// targets the tracer took on at load, and no take-on of a running peer or
// port owner on a kernel without exact starts. The fake's TakeOn follows
// the real order (fakeTracer.TakeOn).
//
// The tests named TestAct... below are #46's sequences with the records the
// kernel makes under #51: an activation record before a taken-on process's
// first traced record, fork records whose time is the bound the hook gave
// the child, and the exact starts of #47. Each says which kernel fact
// decides it. They come from kq4's phase-1 draft; where its fake /proc
// disagreed with the exact starts it gave, the /proc start is set to the
// tick of the exact one, as a real host shows it.

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"git.buetow.org/iormesh/internal/bpf"
	"git.buetow.org/iormesh/internal/schema"
	"git.buetow.org/iormesh/internal/target"
	"git.buetow.org/iormesh/internal/types"
)

// actAt is the activation record of pid's process that started at start
// (exact), made at at, with the class of the entry it activated.
func actAt(pid uint32, start, at uint64, class types.Class) *types.ActivationEvent {
	return &types.ActivationEvent{EventType: types.ACTIVATION_EVENT, Time: at, Pid: pid,
		Start: start, Class: uint32(class)}
}

// forkClassAt is a fork record of class, made at at: at is also the bound
// the hook gave the child (#51).
func forkClassAt(parent, child uint32, at uint64, class types.Class) *types.TaskNewtaskEvent {
	r := forkOf(parent, child)
	r.Time, r.ScopeFlags = at, class.Flags()
	return r
}

// exitStartAt is the exit record of pid's process that started at start.
func exitStartAt(pid uint32, at, start uint64) *types.ProcessExitEvent {
	r := exitOf(pid)
	r.Time, r.LeaderStart = at, start
	return r
}

// wantSeededRead closes the trace and checks pid's last event: a read by
// its process that started at inc, on the connection seeded for it.
func (ot *orderTest) wantSeededRead(pid uint32, inc uint64) {
	ot.t.Helper()
	evs := ot.events(pid)
	if len(evs) == 0 {
		ot.t.Fatalf("pid %d has no events", pid)
	}
	e := evs[len(evs)-1]
	if e.Event != schema.KindRead || e.PIDInc != inc || e.ConnID == "" {
		ot.t.Errorf("the last event is a %s of incarnation %d, connection %q; want a read of %d on the seeded one",
			e.Event, e.PIDInc, e.ConnID, inc)
	}
}

// TestActForkRecordResets: P1 (pid 30, a target's child) opens a file and
// perhaps exits; the session takes P2 on under the same pid meanwhile, and
// P2's own fork record comes after P1's records. Whatever the clock tick:
// P2's activation record after its fork record has another exact start
// than P1's, so the fork resets the state, and P2's fd 3 is the one it got
// from pid 10 (generation 2). Decides: the starts of the two activation
// records.
func TestActForkRecordResets(t *testing.T) {
	for _, c := range []struct {
		name     string
		p2Tick   uint64 // P2's start in /proc's ticks: P1's (1) or later
		p1Exits  bool
		p1Socket bool // P1's record is a seeded socket, not an open
	}{
		{"later tick, exit record", 5, true, false},
		{"later tick, exit record lost", 5, false, false},
		{"one tick, exit record lost", 1, false, false},
		{"socket, exit record lost", 5, false, true},
		{"socket, one tick", 1, true, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			ot := newOwnerTest(t)
			p1, p2 := startTick+10, c.p2Tick*startTick+20 // exact starts
			ot.inherited()
			ot.starts[30] = c.p2Tick * startTick
			ot.tr.bound = p2 + 1000
			ot.takeOwner(30, true)
			ot.handle(forkClassAt(10, 30, p1+1, types.ClassTarget), actAt(30, p1, p1+2, types.ClassTarget))
			if c.p1Socket {
				old := tcpRecord(30, types.TCP_STATE_INITIAL_CLIENT, tcpEstablishedRec, 40000, 8080)
				old.Time, old.OwnerStart = p1+3, p1
				ot.handle(old)
			} else {
				ot.handle(openOf(30, p1+3, "/tmp/old")...)
			}
			if c.p1Exits {
				ot.handle(exitStartAt(30, p1+4, p1))
			}
			ot.handle(forkClassAt(10, 30, p2+1, types.ClassTarget), actAt(30, p2, p2+2, types.ClassTarget))
			ot.handle(actAt(30, p2, ot.tr.bound+1, types.ClassTarget)) // the take-on's re-arm
			ot.handle(readOf(30, 3, ot.tr.bound+2)...)
			ot.wantRead(30, c.p2Tick*startTick, 2)
		})
	}
}

// TestActAdoptedBeforeItsForkRecord: the session takes a peer on before
// its fork record; the seeding activates it and seeds a socket; then the
// fork record comes, and the hook's new word makes it activate again. Both
// activation records have its exact start, so it keeps its state, the
// socket and its incarnation, also once it is gone. Decides: the same
// exact start. The hop is decided by the fork record's class: an untraced
// pid 1, or an untraced creator older than the session's epoch, gives
// none, and the peer stays at hop 1 (#51's proof); a target creator makes
// it a target. An untraced creator younger than the session gives an
// unknown class, which the kernel cannot tell from a target's descendant
// whose hook was skipped (#48), so the peer becomes a target, as before:
// a known limit, named in one stderr line.
func TestActAdoptedBeforeItsForkRecord(t *testing.T) {
	for _, c := range []struct {
		name    string
		creator uint32
		class   types.Class
		hop     int
		limit   bool // the stderr line of the known limit
	}{
		{"pid 1", 1, types.ClassNone, 1, false},
		{"a daemon older than the session", 99, types.ClassNone, 1, false},
		{"a target", 10, types.ClassTarget, 0, false},
		{"an untraced creator younger than the session", 99, types.ClassUnknown, 0, true},
	} {
		for _, gone := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, gone %v", c.name, gone), func(t *testing.T) {
				ot := newOrderTest(t, true)
				var log strings.Builder
				ot.s.log = &log
				tick, exact := 5*startTick, 5*startTick+7
				ot.starts[30] = tick
				ot.tr.bound = exact + 100
				p := incarnation{30, tick}
				ot.s.local.graph.see(incarnation{10, 1}, p)
				if err := ot.s.takePeers([]incarnation{p}); err != nil {
					t.Fatal(err)
				}
				seeded := tcpRecord(30, types.TCP_STATE_INITIAL_CLIENT, tcpEstablishedRec, 40000, 8080)
				seeded.Time, seeded.OwnerStart = ot.tr.bound+2, exact
				ot.handle(actAt(30, exact, ot.tr.bound+1, types.ClassFollowed), seeded)
				if gone {
					ot.live[30], ot.starts[30] = false, 0
				}
				ot.handle(forkClassAt(c.creator, 30, ot.tr.bound+3, c.class))
				activated := types.ClassFollowed
				if c.class != types.ClassNone {
					activated = types.ClassTarget // the hook's word, or a raise
				}
				ot.handle(actAt(30, exact, ot.tr.bound+4, activated))
				if hop, ok := ot.s.local.graph.traced(p); !ok || hop != c.hop {
					t.Errorf("pid 30 is at hop %d, traced %v; want hop %d", hop, ok, c.hop)
				}
				if said := strings.Count(log.String(), "creator is younger than the session"); said != boolInt(c.limit) {
					t.Errorf("the known limit is named %d times, want %d:\n%s", said, boolInt(c.limit), log.String())
				}
				ot.handle(readOf(30, 5, ot.tr.bound+5)...)
				ot.wantSeededRead(30, tick)
			})
		}
	}
}

// TestActLateFork: P1, a target's child, is pid 30 until it exits; the
// session takes on P2 under that pid before it handles P1's records, and
// P1's exit record may be lost. P1's fork record, its activation and its
// open stay P1's; P2's open is P2's, with its incarnation; P2 keeps the
// session going. Decides: the fork record's time (P1's bound) and the
// adoption's bound, against the activation records' times and starts.
func TestActLateFork(t *testing.T) {
	for _, exits := range []bool{false, true} {
		for _, follow := range []bool{false, true} {
			t.Run(fmt.Sprintf("exit record %v, following %v", exits, follow), func(t *testing.T) {
				ot := newOrderTest(t, follow)
				ot.s.follow = newPortFollow(runConfig{})
				p1, p2 := 2*startTick+1, 5*startTick+3
				ot.starts[30] = 5 * startTick
				ot.tr.bound = p2 + 50
				ot.takeOwner(30, true)
				ot.handle(forkClassAt(10, 30, p1+1, types.ClassTarget), actAt(30, p1, p1+2, types.ClassTarget))
				ot.handle(openOf(30, p1+3, "/tmp/old")...)
				if exits {
					ot.handle(exitStartAt(30, p1+4, p1))
				}
				ot.handle(actAt(30, p2, ot.tr.bound+1, types.ClassTarget))
				ot.handle(openOf(30, ot.tr.bound+2, "/tmp/new")...)
				ot.live[10] = false
				if ot.s.live[30] != 5*startTick || ot.s.over() {
					t.Errorf("live[30] = %d, over while it runs: %v", ot.s.live[30], ot.s.over())
				}
				got := map[string]uint64{}
				for _, e := range ot.events(30) {
					if e.Event == schema.KindOpenat {
						got[*e.Args.Path] = e.PIDInc
					}
				}
				// P1 had gone by the time its fork record was handled: its
				// incarnation is unknown (0), as /proc cannot tell it.
				if got["/tmp/old"] == 5*startTick || got["/tmp/new"] != 5*startTick {
					t.Errorf("opens by incarnation %v; want /tmp/old not P2's and /tmp/new P2's", got)
				}
			})
		}
	}
}

// TestActSocketKeepsItsProcess: a socket's records after its process has
// gone name that one, also when its pid is another process's by then; that
// one's own socket is its own. Decides: the owner's start in each record.
func TestActSocketKeepsItsProcess(t *testing.T) {
	ot := newOwnerTest(t)
	p1, p2 := startTick+5, 5*startTick+5
	ot.starts[30] = startTick // /proc's tick of p1
	ot.handle(forkClassAt(10, 30, p1+1, types.ClassTarget), actAt(30, p1, p1+2, types.ClassTarget))
	rec := func(old, new int32, local uint32, at, start uint64) *types.TcpStateEvent {
		r := tcpRecord(30, old, new, local, 8080)
		r.Time, r.OwnerStart = at, start
		return r
	}
	ot.handle(rec(7, 2, 40000, p1+3, p1), rec(2, 1, 40000, p1+4, p1), rec(1, 4, 40000, p1+5, p1),
		exitStartAt(30, p1+6, p1))
	ot.starts[30] = 5 * startTick
	ot.tr.bound = p2 + 10
	ot.takeOwner(30, true)
	ot.handle(actAt(30, p2, ot.tr.bound+1, types.ClassTarget))
	ot.handle(rec(7, 2, 40001, ot.tr.bound+2, p2), rec(4, 5, 40000, ot.tr.bound+3, p1),
		rec(5, 7, 40000, ot.tr.bound+4, p1))
	var got []string
	for _, e := range ot.events(30) {
		if e.Event == schema.KindTCPState {
			got = append(got, fmt.Sprintf("%d %s", e.PIDInc/startTick, *e.Args.SockState))
		}
	}
	want := []string{"1 SYN_SENT", "1 ESTABLISHED", "1 FIN_WAIT1", "5 SYN_SENT", "1 FIN_WAIT2", "1 CLOSE"}
	if !slices.Equal(got, want) {
		t.Errorf("states by incarnation %q, want %q", got, want)
	}
}

// TestActReplacedForkTrace: P1, pid 30, forked pid 40 before it exited,
// and the session took on P2 under pid 30 before it handled that fork
// record. The child's parent in the trace is P1. Decides: the creator's
// start in the fork record (#47).
func TestActReplacedForkTrace(t *testing.T) {
	ot := newOwnerTest(t)
	p1 := startTick + 5
	ot.starts[30] = startTick
	ot.handle(forkClassAt(10, 30, p1+1, types.ClassTarget), actAt(30, p1, p1+2, types.ClassTarget))
	ot.starts[30], ot.starts[40] = 5*startTick, startTick
	ot.tr.bound = 5*startTick + 100
	ot.takeOwner(30, true)
	fork := forkClassAt(30, 40, p1+3, types.ClassTarget)
	fork.CreatorStart = p1
	ot.handle(fork)
	evs := ot.events(40)
	if len(evs) == 0 || evs[0].Args.ParentInc == nil || *evs[0].Args.ParentInc != startTick {
		t.Errorf("pid 40's events %v; want a fork from pid 30's incarnation %d", calls(evs), startTick)
	}
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// TestActExitStampDecides: P1, which started in an earlier clock tick,
// exits in the tick in which P2 starts under its pid, and the session
// takes P2 on before it handles P1's exit record, while P2 is exiting
// too. The record's time is in P2's tick, and processAlive says P2 is
// gone, so the clock-tick rule takes it for P2's. The stamp, P1's start,
// says P1's: the session keeps P2 until P2's own exit record, and the
// correlator keeps P2's state for its read. Decides: one table for both,
// by the exit's leader start (#51).
func TestActExitStampDecides(t *testing.T) {
	ot := newOwnerTest(t)
	tick := 5 * startTick
	p1, p2 := startTick+1, tick+9
	ot.starts[30] = startTick
	ot.handle(forkClassAt(10, 30, p1+1, types.ClassTarget), actAt(30, p1, p1+2, types.ClassTarget))
	ot.starts[30] = tick
	ot.tr.bound = p2 + 100
	ot.takeOwner(30, true)
	ot.live[30] = false // P2 exits as well, its record still queued
	ot.handle(exitStartAt(30, tick+1, p1))
	if ot.s.live[30] != tick {
		t.Fatalf("live[30] = %d after P1's exit record, want P2 (%d)", ot.s.live[30], tick)
	}
	ot.handle(actAt(30, p2, ot.tr.bound+1, types.ClassTarget))
	ot.handle(readOf(30, 5, ot.tr.bound+2)...)
	ot.handle(exitStartAt(30, ot.tr.bound+4, p2))
	if _, ok := ot.s.live[30]; ok {
		t.Errorf("live[30] = %d after P2's own exit record, want none", ot.s.live[30])
	}
	ot.wantRead(30, tick, 0)
}

// TestActHeldForkKeepsLive: pid 30 has a state, P1's, that started before
// the fork record of its next process P2, whose exit record was lost. The
// record is held until P2's activation record, and the session runs the
// activation pass for the pid to bound the hold. The hold delays no
// liveness: P2 counts at once, and the session goes on when target 10 has
// gone. Decides: the fork record's class and time, the hold rule of #51.
func TestActHeldForkKeepsLive(t *testing.T) {
	ot := newOwnerTest(t)
	p1, p2 := startTick+3, 5*startTick+3
	ot.handle(forkClassAt(10, 30, p1+1, types.ClassTarget), actAt(30, p1, p1+2, types.ClassTarget))
	ot.starts[30] = 5 * startTick
	ot.handle(forkClassAt(10, 30, p2+1, types.ClassTarget))
	if !slices.Contains(ot.tr.passes, 30) {
		t.Errorf("activation passes %v, want one for pid 30", ot.tr.passes)
	}
	ot.live[10] = false
	if ot.s.live[30] != 5*startTick || ot.s.over() {
		t.Errorf("live[30] = %d, over %v; want P2 live while its fork record is held", ot.s.live[30], ot.s.over())
	}
	ot.handle(actAt(30, p2, p2+2, types.ClassTarget))
	ot.handle(readOf(30, 3, p2+4)...)
	ot.wantRead(30, 5*startTick, 0)
}

// TestActHeldForkCopiesParentAtRecord (review U-NB1 of task kq4): the
// session takes pid 30 on before it handles its fork record, which is then
// held until the child's activation record. Meanwhile the parent opens
// another file at the number the child got from it. The child keeps the
// parent's fd as the fork record found it (generation 1, not 2), and the
// fork event comes before the parent's second open, where the rebuild
// copies the parent's table too. Decides: the copy at the fork record.
func TestActHeldForkCopiesParentAtRecord(t *testing.T) {
	ot := newOwnerTest(t)
	tick := 5 * startTick
	exact := tick + 7
	ot.handle(openOf(10, 2*startTick, "/tmp/old")...) // fd 3, generation 1
	ot.starts[30] = tick
	ot.tr.bound = exact + 100
	ot.takeOwner(30, true)
	ot.handle(actAt(30, exact, ot.tr.bound+1, types.ClassTarget))
	ot.handle(forkClassAt(10, 30, ot.tr.bound+3, types.ClassTarget))
	if !ot.c.Holds(30) {
		t.Fatal("the fork record of the process taken on is not held")
	}
	ot.handle(openOf(10, ot.tr.bound+4, "/tmp/new")...) // fd 3, generation 2
	ot.handle(actAt(30, exact, ot.tr.bound+6, types.ClassTarget))
	ot.handle(readOf(30, 3, ot.tr.bound+7)...)
	ot.wantRead(30, tick, 1)
	var forkSeq, newSeq uint64
	for _, e := range readEvents(t, ot.dir) {
		switch {
		case e.PID == 30 && e.Event == schema.KindFork:
			forkSeq = e.Seq
		case e.PID == 10 && e.Event == schema.KindOpenat && e.Args.Path != nil && *e.Args.Path == "/tmp/new":
			newSeq = e.Seq
		}
	}
	if forkSeq == 0 || newSeq == 0 || forkSeq > newSeq {
		t.Errorf("the fork event is number %d, the parent's second open %d; want the fork first", forkSeq, newSeq)
	}
}

// TestActStampWithinTick (review U-NB2 of task kq4): P1 and P2 start under
// pid 30 within one clock tick, and P1's exit record comes after P2's
// activation. Its stamp is P1's start, the pid's earlier state's: not the
// exit of the live process P2, though both have the same /proc start. The
// session keeps P2 live, as the correlator keeps P2's state, until P2's
// own exit record. Decides: one table, by the exit's leader start.
func TestActStampWithinTick(t *testing.T) {
	ot := newOrderTest(t, false)
	tick := 5 * startTick
	p1, p2 := tick+1, tick+9
	ot.starts[30] = tick
	ot.handle(forkClassAt(10, 30, p1+1, types.ClassTarget), actAt(30, p1, p1+2, types.ClassTarget))
	ot.handle(forkClassAt(10, 30, p2+1, types.ClassTarget), actAt(30, p2, p2+2, types.ClassTarget))
	ot.handle(exitStartAt(30, p2+3, p1))
	if ot.s.live[30] != tick {
		t.Fatalf("live[30] = %d after P1's exit record, want P2 (%d)", ot.s.live[30], tick)
	}
	ot.handle(readOf(30, 5, p2+4)...)
	ot.handle(exitStartAt(30, p2+6, p2))
	if _, ok := ot.s.live[30]; ok {
		t.Errorf("live[30] = %d after P2's own exit record, want none", ot.s.live[30])
	}
	ot.wantRead(30, tick, 0)
}

// refusalAt is a refusal record of pid's process that started at start,
// which found an entry of class with bound.
func refusalAt(pid uint32, start, bound uint64, class types.Class) *types.ActivationEvent {
	return &types.ActivationEvent{EventType: types.REFUSAL_EVENT, Time: start + 100, Pid: pid, Start: start,
		Bound: bound, Class: uint32(class)}
}

// TestActRefusalReported: a refusal record (a process that started after
// its entry's bound) gives one stderr line with the margin, for the first
// ten, then one line that more follow, and a count in the summary, which
// is the kernel's if that is larger (a full ring lost the record); the
// kernel cannot tell a refused real child from a stranger, so the count is
// what shows it (#51). The summary names what it counts.
func TestActRefusalReported(t *testing.T) {
	ot := newOrderTest(t, false)
	var log strings.Builder
	ot.s.log = &log
	ot.handle(refusalAt(31, 800, 795, types.ClassTarget))
	if !strings.Contains(log.String(), "pid 31") || !strings.Contains(log.String(), "5ns after") {
		t.Errorf("stderr %q, want a line naming pid 31 and the 5ns margin", log.String())
	}
	for pid := uint32(32); pid < 44; pid++ {
		ot.handle(refusalAt(pid, 800, 790, types.ClassFollowed))
	}
	lines := strings.Split(strings.TrimSpace(log.String()), "\n")
	if len(lines) != maxRefusalLines+1 || !strings.Contains(lines[maxRefusalLines], "more processes refused") ||
		strings.Contains(log.String(), "pid 41 ") {
		t.Errorf("stderr has %d lines, want %d lines and the last that more follow:\n%s",
			len(lines), maxRefusalLines+1, log.String())
	}
	if ot.s.refused != 13 {
		t.Errorf("refusals counted %d, want 13", ot.s.refused)
	}
	ot.tr.refusedN, ot.tr.unboundN = 2, 4
	ot.s.withdrawn = 5
	want := ", activations refused 13, bounds not taken 4, words withdrawn 5"
	if got := ot.s.activationText(); got != want {
		t.Errorf("summary %q, want %q", got, want)
	}
	ot.tr.refusedN = 20 // the kernel's count has those a full ring lost
	if got := ot.s.activationText(); !strings.HasPrefix(got, ", activations refused 20,") {
		t.Errorf("summary %q, want the kernel's 20 refusals", got)
	}
}

// refusalCase is one of TestActRefusalLeavesLive's sequences: pid 30, whose
// /proc start is 5 ticks, gets the records of recs in turn, in a session
// that follows local peers or not. fork, if not 0, is the class of its fork
// record by pid 20, made first, at 5 ticks + 8: that is the bound the hook
// gave the child (#51). takeOn, if not 0, is the class as which the session
// takes the process on first, with the bound 5 ticks + 1000.
type refusalCase struct {
	name         string
	follow       bool
	takeOn, fork types.Class
	recs         []any
	stays        bool
}

// refusalCases are the records the kernel makes (activate.c): a refusal's
// bound is the refused word's, a fork child's is its fork record's time,
// and a refused real child started after it by the clocks' difference. A
// target entry the process refuses is followed, in the same hook run, by
// the look at its followed entry: an activation record if the process
// passes that, nothing if it has none. Review items 1 to 4 of task os4.
func refusalCases() []refusalCase {
	at := func(n uint64) uint64 { return 5*startTick + n }
	late := tcpRecord(30, types.TCP_STATE_INITIAL_CLIENT, tcpEstablishedRec, 40000, 8080)
	late.Time, late.OwnerStart = at(150), at(2) // the pid's earlier process's
	target, followed := types.ClassTarget, types.ClassFollowed
	return []refusalCase{
		{"target child, the kernel follows nothing", false, 0, target,
			[]any{refusalAt(30, at(9), at(8), target)}, false},
		{"target child, not a followed process", true, 0, target,
			[]any{refusalAt(30, at(9), at(8), target)}, false},
		{"followed child", true, 0, followed, []any{refusalAt(30, at(9), at(8), followed)}, false},
		{"followed child, a stale target entry, then its followed activation", true, 0, followed,
			[]any{refusalAt(30, at(7), at(2), target), actAt(30, at(7), at(120), followed)}, true},
		{"followed child, a stale target entry, a late record of the earlier process", true, 0, followed,
			[]any{refusalAt(30, at(7), at(2), target), late, actAt(30, at(7), at(160), followed)}, true},
		{"a followed refusal from before the take-on", true, target, 0,
			[]any{refusalAt(30, at(5), at(3), followed)}, true},
		{"a target refusal from before the take-on", false, target, 0,
			[]any{refusalAt(30, at(5), at(3), target)}, true},
		{"a target refusal from before a followed take-on", true, followed, 0,
			[]any{refusalAt(30, at(5), at(3), target)}, true},
		{"a stranger refuses the take-on's word", false, target, 0,
			[]any{refusalAt(30, at(1005), at(1000), target)}, false},
	}
}

// takeOnAs has the session take pid, whose /proc start is start, on as
// class: a target as a port's new owner is, a followed process as a peer.
func (ot *orderTest) takeOnAs(pid uint32, start uint64, class types.Class) {
	ot.t.Helper()
	taken := false
	if class == types.ClassTarget {
		added, err := ot.s.addRunning(pid, start)
		taken = added && err == nil
	} else {
		taken = ot.s.followPeer(incarnation{pid, start})
	}
	if !taken {
		ot.t.Fatalf("pid %d not taken on as %s", pid, classWord(class))
	}
	if err := ot.s.takeOn(pid, attachIdentity(pid)); err != nil {
		ot.t.Fatal(err)
	}
}

// TestActRefusalLeavesLive (review of task kq4): a process the kernel
// refused, a stranger or a child the clocks refused, is untraced, so it
// leaves the live set and no longer keeps the session going. A refused
// followed entry drops it at once, and so does a refused target entry of a
// process the session does not follow; one it follows waits for the pid's
// next record, which keeps it if it is that process's activation of its
// followed entry. A record stamped as an earlier process's does not settle
// that. A refusal of a process the session took on since, with a bound
// after that process's start, is of an earlier word: the process passes
// the take-on's own, so it stays (task os4).
func TestActRefusalLeavesLive(t *testing.T) {
	for _, c := range refusalCases() {
		t.Run(c.name, func(t *testing.T) {
			ot := newOrderTest(t, c.follow)
			ot.starts[30] = 5 * startTick
			if c.fork != 0 {
				ot.handle(forkClassAt(20, 30, 5*startTick+8, c.fork))
			}
			if c.takeOn != 0 {
				ot.tr.bound = 5*startTick + 1000
				ot.takeOnAs(30, 5*startTick, c.takeOn)
			}
			ot.handle(c.recs...)
			if _, live := ot.s.live[30]; live != c.stays {
				t.Errorf("pid 30 live %v, want %v", live, c.stays)
			}
			ot.live[10] = false
			if over := ot.s.over(); !c.follow && over == c.stays {
				t.Errorf("over %v, want %v", over, !c.stays)
			}
		})
	}
}

// TestActFailedTakeOnKeepsEntry: a take-on whose pidfd check fails writes
// and removes nothing (#51: the bound, the check, then the word; no undo).
// The child the kernel followed before is announced by its fork record
// and its activation record, and its read is of its parent's fd. Decides:
// no RemoveTarget, and the activation after the fork record.
func TestActFailedTakeOnKeepsEntry(t *testing.T) {
	for _, follow := range []bool{false, true} {
		t.Run(fmt.Sprintf("following %v", follow), func(t *testing.T) {
			ot, start := newOrderTest(t, follow), 5*startTick
			ot.handle(openOf(10, start, "/tmp/inherited")...) // fd 3, generation 1
			ot.starts[30], ot.live[30] = start, false
			ot.tr.bound = start + 100
			if added, err := ot.s.addRunning(30, start); added || err != nil || len(ot.tr.removed) != 0 {
				t.Fatalf("added %v, %v, removed %v; want a failed take-on that removes nothing",
					added, err, ot.tr.removed)
			}
			ot.handle(forkClassAt(10, 30, start+2, types.ClassTarget), actAt(30, start+1, start+3, types.ClassTarget))
			ot.handle(append(readOf(30, 3, start+4), exitStartAt(30, start+6, start+1))...)
			want := []string{fmt.Sprintf("fork of %d, generation 0", start),
				fmt.Sprintf("read of %d, generation 1", start)}
			if got := calls(ot.events(30)); !slices.Equal(got, want) {
				t.Errorf("pid 30's events are %q, want %q", got, want)
			}
		})
	}
}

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
