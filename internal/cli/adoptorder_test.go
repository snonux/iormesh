package cli

// The sequences that broke the rejected approaches of decision #46: a
// session takes on a running process, P2, while older records of its pid
// are still queued. They may be those of the pid's earlier process P1, or
// P2's own. Today's code gets all of these right, and so must any fix.
//
// The fakes have no kernel: a test hands the session its records in the
// order in which the ring has them. Records that are handled after the
// session took P2 on were still queued then.

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"git.buetow.org/iormesh/internal/bpf"
	"git.buetow.org/iormesh/internal/correlate"
	"git.buetow.org/iormesh/internal/schema"
	"git.buetow.org/iormesh/internal/target"
	"git.buetow.org/iormesh/internal/types"
)

// orderTest is a -pid session over pid 10, which started at 1. Like the
// session, its correlator reads the fake /proc.
type orderTest struct {
	*fakePort
	t   *testing.T
	tr  *fakeTracer
	s   *session
	c   *correlate.Correlator
	dir string
	// now is the correlator's clock. Like a real one, it is far ahead of
	// the small times of the records, unless a test sets it.
	now uint64
}

func newOrderTest(t *testing.T, follow bool) *orderTest {
	t.Helper()
	ot := &orderTest{fakePort: newFakePort(t), t: t, tr: newFakeTracer(), dir: t.TempDir(), now: 1 << 40}
	ot.live[10], ot.live[30] = true, true
	out, err := os.Create(filepath.Join(ot.dir, EventsFile))
	if err != nil {
		t.Fatal(err)
	}
	ot.c = correlate.New(correlate.Config{Host: correlate.Host{ID: "h", Project: "p"},
		Sink:     schema.NewNDJSONSink(out),
		Clock:    func() uint64 { return ot.now },
		ProcInfo: func(pid uint32) (string, uint64) { return "x", ot.start(pid) }})
	if err := ot.c.Session(schema.Session{BootID: "b", FQDN: "h.example", Kernel: "6", Arch: "x86_64"}); err != nil {
		t.Fatal(err)
	}
	ot.s = newSession(ot.tr, ot.c, runConfig{spec: target.Spec{PIDs: []uint32{10}}, project: "p",
		duration: time.Hour, followLocal: follow})
	if err := ot.s.start([]uint32{10}); err != nil {
		t.Fatal(err)
	}
	return ot
}

// newOwnerTest is an orderTest that takes on the owners of a port as well
// (takeOwner), as a -listen-port session does.
func newOwnerTest(t *testing.T) *orderTest {
	t.Helper()
	ot := newOrderTest(t, false)
	ot.s.follow = newPortFollow(runConfig{})
	return ot
}

// takeOwner has the session try to take on pid as its port's new owner,
// and checks whether it did.
func (ot *orderTest) takeOwner(pid uint32, want bool) {
	ot.t.Helper()
	if ok, err := ot.s.traceHolder(pid, attachIdentity(pid), "new owner"); err != nil || ok != want {
		ot.t.Fatalf("pid %d is taken on: %v, %v; want %v", pid, ok, err, want)
	}
}

func (ot *orderTest) handle(recs ...any) {
	ot.t.Helper()
	for _, r := range recs {
		if err := ot.s.handle(r); err != nil {
			ot.t.Fatal(err)
		}
	}
}

// inherited has pid 10 open fd 3 twice. A child it forks then has the
// file of generation 2, while one of its own there would be generation 1.
func (ot *orderTest) inherited() {
	ot.t.Helper()
	ot.handle(openOf(10, 2*startTick, "/tmp/inherited")...)
	ot.handle(openOf(10, 2*startTick+2, "/tmp/inherited")...)
}

// events closes the trace and returns pid's events but its attach events.
func (ot *orderTest) events(pid uint32) []schema.Event {
	ot.t.Helper()
	if err := ot.c.Close(); err != nil {
		ot.t.Fatal(err)
	}
	return slices.DeleteFunc(readEvents(ot.t, ot.dir), func(e schema.Event) bool {
		return e.PID != pid || e.Event == schema.KindAttach
	})
}

// wantRead closes the trace and checks pid's last event: a read by its
// process that started at inc, of fd generation gen and no connection.
func (ot *orderTest) wantRead(pid uint32, inc uint64, gen uint32) {
	ot.t.Helper()
	evs := ot.events(pid)
	if len(evs) == 0 {
		ot.t.Fatalf("pid %d has no events", pid)
	}
	e := evs[len(evs)-1]
	if e.Event != schema.KindRead || e.PIDInc != inc || e.FDGen != gen || e.ConnID != "" {
		ot.t.Errorf("the last event is a %s of incarnation %d, generation %d, connection %q; "+
			"want a read of %d, %d, none", e.Event, e.PIDInc, e.FDGen, e.ConnID, inc, gen)
	}
}

// readOf is a read by pid of fd, one record pair.
func readOf(pid uint32, fd int32, at uint64) []any {
	return []any{&types.FdEvent{EventType: types.ENTER_FD_EVENT, TraceId: types.SYS_ENTER_READ,
		Time: at, Pid: pid, Tid: pid, Fd: fd},
		&types.RetEvent{EventType: types.EXIT_RET_EVENT, TraceId: types.SYS_EXIT_READ,
			Time: at + 1, Pid: pid, Tid: pid, Ret: 1}}
}

// calls names evs, each by its kind, incarnation and fd generation.
func calls(evs []schema.Event) []string {
	var got []string
	for _, e := range evs {
		got = append(got, fmt.Sprintf("%s of %d, generation %d", e.Event, e.PIDInc, e.FDGen))
	}
	return got
}

// TestForkRecordClearsEarlierFile: P1's open of fd 3 is queued when a port
// session takes on P2, which a traced process has forked. P2's fork record
// comes after that open. So the open lands in P2's state, and the fork
// record must reset it: P2's fd 3 is the one it got from its parent. If a
// late fork record keeps the state of the process taken on, P2's read is
// of P1's file. No record has to be lost for that. P1's exit record does
// not help: it is an earlier process's, so nothing clears P1's file. It
// can also be missing without a loss: an earlier try to take on P1 failed
// and removed its entry, so it exited untraced.
//
// A port session looks for an owner only once over() finds no target
// left, so on a real host P2's parent has ended by then or looks so,
// because its leader has exited. After a failed try, something must still
// be able to fork P2, and the records must stay queued until a later
// lookup.
func TestForkRecordClearsEarlierFile(t *testing.T) {
	for _, c := range []struct {
		name   string
		failed bool // P1 has no fork record, but a failed try to take it on
		exits  bool // P1's exit record comes
	}{
		{"nothing lost", false, true},
		{"exit record of P1 lost", false, false},
		{"nothing lost, entry of P1 removed", true, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			ot, start := newOwnerTest(t), 5*startTick // P2's
			if c.failed {
				ot.live[30] = false // P1's leader is exiting
				ot.takeOwner(30, false)
				ot.live[30] = true
			} else {
				ot.handle(forkAt(10, 30, 1))
			}
			ot.inherited()
			ot.starts[30] = start
			ot.takeOwner(30, true)
			ot.handle(openOf(30, 3*startTick, "/tmp/old")...) // P1's
			if c.exits {
				ot.handle(exitAt(30, 4*startTick))
			}
			ot.handle(forkAt(10, 30, start+2))
			ot.handle(readOf(30, 3, start+4)...)
			ot.wantRead(30, start, 2)
		})
	}
}

// TestForkRecordClearsEarlierSocket: what is queued of P1 is the snapshot
// of a socket it had open, and perhaps its exit record. P2's fork record
// must drop that socket too. The snapshot is made in the clock tick in
// which P2 starts, but before P2 does, and /proc shows only the tick. So
// a fix cannot keep all sockets, nor all those recorded at or after P2's
// start. (TestForkRecordClearsTakenSocket is for a fix that goes by when
// the process was taken on.)
//
// On a real host, the pid must be reused within 10 ms, and P1's socket
// must not be registered before that snapshot. It can be one that was
// passed to P1, for example.
func TestForkRecordClearsEarlierSocket(t *testing.T) {
	for _, lost := range []bool{false, true} {
		t.Run(fmt.Sprintf("exit record of P1 lost %v", lost), func(t *testing.T) {
			ot, start := newOwnerTest(t), 5*startTick // P2's, rounded down to its tick
			ot.handle(forkAt(10, 30, 1))
			ot.starts[30] = start
			ot.takeOwner(30, true)
			old := tcpRecord(30, types.TCP_STATE_INITIAL_CLIENT, tcpEstablishedRec, 40000, 8080)
			old.Time = start + 1
			ot.handle(old)
			if !lost {
				ot.handle(exitAt(30, start+2))
			}
			ot.handle(forkAt(10, 30, start+4))
			ot.handle(readOf(30, 5, start+6)...)
			ot.wantRead(30, start, 0)
		})
	}
}

// TestForkRecordClearsTakenSocket: P1 is the process taken on here, and a
// socket is seeded for it after that. It exits, and a traced process forks
// P2 under its pid, all in one clock tick. P2's fork record must drop P1's
// socket. If P1's exit record is lost, the session sees just what it sees
// if P2 was taken on before its own fork record and the socket is its own.
// So a fix that keeps sockets recorded since the process was taken on
// gives P2 a socket of P1's.
func TestForkRecordClearsTakenSocket(t *testing.T) {
	for _, lost := range []bool{false, true} {
		t.Run(fmt.Sprintf("exit record of P1 lost %v", lost), func(t *testing.T) {
			ot, start := newOwnerTest(t), 5*startTick // P1's and P2's
			ot.starts[30] = start
			ot.now = start + 1 // P1 is taken on before the snapshot
			ot.takeOwner(30, true)
			seeded := tcpRecord(30, types.TCP_STATE_INITIAL_CLIENT, tcpEstablishedRec, 40000, 8080)
			seeded.Time = start + 2
			ot.handle(seeded)
			if !lost {
				ot.handle(exitAt(30, start+3))
			}
			ot.handle(forkAt(10, 30, start+5))
			ot.handle(readOf(30, 5, start+7)...)
			ot.wantRead(30, start, 0)
		})
	}
}

// TestForkRecordWithinTick: P1 is the process taken on here. It opens a
// file and exits, and a traced process forks P2 under its pid, all in one
// clock tick. So /proc shows the same start time for both, and it cannot
// say whose a fork record is. P2 runs when P1's exit record is handled, so
// that counts as an earlier process's; the other case loses it. A fork
// record whose start is that of the process taken on must still reset the
// state, or P2's read is of P1's file. On a real host, the pid must be
// reused within 10 ms. A peer that is followed is a likelier P1 than the
// port's owner here.
func TestForkRecordWithinTick(t *testing.T) {
	for _, lost := range []bool{false, true} {
		t.Run(fmt.Sprintf("exit record lost %v", lost), func(t *testing.T) {
			ot, start := newOwnerTest(t), 5*startTick // P1's and P2's
			ot.inherited()
			ot.starts[30] = start
			ot.takeOwner(30, true)
			ot.handle(openOf(30, start+2, "/tmp/old")...) // P1's
			if !lost {
				ot.handle(exitAt(30, start+10))
			}
			ot.handle(forkAt(10, 30, start+20))
			ot.handle(readOf(30, 3, start+30)...)
			ot.wantRead(30, start, 2)
		})
	}
}

// TestLostParentForkKeepsTarget: target 10 forked 99, whose fork record is
// lost. 99 forks 30, which the session takes on as a local peer between
// its first sight in /proc and the kernel's fork hook: after the hook, it
// has an entry, and a peer with one is not taken on. 30's fork record
// comes after that. 30 descends from a target, so it is one and
// keeps the session going. If a fork record from an unknown parent leaves
// the process taken on at its hop, the session ends while 30 runs. If 99
// were untraced, hop 1 would be right, but the records would be the same.
// Only the kernel could tell the two apart (decision #46).
func TestLostParentForkKeepsTarget(t *testing.T) {
	ot, start := newOrderTest(t, true), 5*startTick
	ot.starts[30] = start
	p := incarnation{30, start}
	ot.s.local.graph.see(incarnation{10, 1}, p)
	if err := ot.s.takePeers([]incarnation{p}); err != nil {
		t.Fatal(err)
	}
	if hop, ok := ot.s.local.graph.traced(p); !ok || hop != 1 {
		t.Fatalf("pid 30 is at hop %d, traced %v; want a followed peer at hop 1", hop, ok)
	}
	ot.handle(forkAt(99, 30, start+2))
	ot.live[10] = false
	if over := ot.s.over(); over || !ot.s.isTarget(30, start) {
		t.Errorf("over %v, pid 30 a target %v; want a session that goes on for pid 30",
			over, ot.s.isTarget(30, start))
	}
}

// TestFailedAdoptionKeepsFollowedChild: the kernel has followed P2, pid
// 30, and its fork record is queued. P2 exits before the session's
// take-on, so the kernel has removed its entry, and the take-on's check
// fails: since decision #51 it writes nothing and removes nothing (before,
// an insert succeeded and was removed again). P2 made its last records
// after a mark asked for before
// the insert. They are its own all the same, with the fds it got from its
// parent. So a failed check must not end the pid's process at such a mark.
// The time of that fork record does not say whether the mark may end the
// process: it was made before the try. Nor does the missing entry. P2's
// start can still be read while it is a zombie, or no more (gone). If
// not, its incarnation is unknown today. That is a limit, not a rule: a
// fix that knows the start may write it.
//
// Today the session asks for no mark there. The sequence has one at the
// same place, as the drain's marks come, which nobody waits for.
func TestFailedAdoptionKeepsFollowedChild(t *testing.T) {
	for _, follow := range []bool{false, true} {
		for _, gone := range []bool{false, true} {
			t.Run(fmt.Sprintf("following %v, gone %v", follow, gone), func(t *testing.T) {
				ot, start := newOrderTest(t, follow), 5*startTick
				ot.handle(openOf(10, start, "/tmp/inherited")...) // fd 3, generation 1
				ot.starts[30], ot.live[30] = start, false         // exiting: the check fails
				if added, err := ot.s.addRunning(30, start); added || err != nil || len(ot.tr.removed) != 0 {
					t.Fatalf("added %v, %v, removed %v; want a failed check that removes nothing (#51)",
						added, err, ot.tr.removed)
				}
				if gone {
					ot.starts[30] = 0
				}
				ot.handle(forkAt(10, 30, start+2), bpf.DrainMark{})
				ot.handle(append(readOf(30, 3, start+4), exitAt(30, start+6))...)
				evs, inc := ot.events(30), start
				if gone && len(evs) > 0 && evs[0].PIDInc == 0 {
					inc = 0 // today's limit
				}
				want := []string{fmt.Sprintf("fork of %d, generation 0", inc),
					fmt.Sprintf("read of %d, generation 1", inc)}
				if got := calls(evs); !slices.Equal(got, want) {
					t.Errorf("pid 30's events are %q, want %q", got, want)
				}
			})
		}
	}
}

// TestPortOwnerWithEntry: a port session with no target left takes on the
// port's owner also if that has a target_map entry already, and then goes
// on past its grace. An entry does not mean that a fork record will still
// announce the owner. The record may be lost. Or it was handled long ago:
// the session dropped a target whose leader was exiting because another
// thread exec'd, and which then went on under the same pid and start
// time. So a session that takes nothing on where there is an entry ends
// while the owner runs.
func TestPortOwnerWithEntry(t *testing.T) {
	for name, owner := range map[string]uint32{"fork record lost": 22, "another thread exec'd": 10} {
		t.Run(name, func(t *testing.T) {
			f := newFakePort(t)
			app := target.Owner{Exe: "/usr/bin/app", UID: 1000}
			f.live[10], f.owners[10], f.holders = true, app, []uint32{10}
			tr := newFakeTracer()
			s, _ := portSession(t, f, testCorrelator(t, t.TempDir()), tr, time.Minute, 10)
			f.live[10] = false
			mustEnded(t, s, false, "no target, within the grace")

			f.now = f.now.Add(2 * time.Second)
			f.live[owner], f.owners[owner], f.holders = true, app, []uint32{owner}
			tr.entries = map[uint32]bool{owner: true}
			mustEnded(t, s, false, "the port has an owner")
			f.now = f.now.Add(2 * time.Minute)
			mustEnded(t, s, false, "the owner runs, past the grace")
			if s.live[owner] == 0 {
				t.Errorf("pid %d is not live", owner)
			}
		})
	}
}

// TestOwnerWithQueuedRecords: a port session takes on an owner, P2, that
// was traced before. Its open is queued, before a mark that the session
// asks for before its insert, and no fork record comes before the open.
// The open is P2's, and its file is still open after the mark. So the
// switch to P2 must not wait for that mark. There are two ways to this:
// P2's fork record was lost, or nothing was lost and an earlier try to
// take P2 on failed its check, because its leader was exiting while
// another thread exec'd. That exec keeps the pid and the start time. The
// open then falls between that try's insert and its removal, for example
// by another thread; the fake tracer does not model that window. The pid
// may have had a traced process before (reused).
//
// Today the session asks for no mark there. The sequence has one for each
// try at the same place, as the drain's marks come, which nobody waits
// for. Since decision #51 the take-on re-arms P2's word, and P2's
// activation record, with its exact start, comes after the queued open:
// the state the take-on made is P2's, and the record keeps it.
func TestOwnerWithQueuedRecords(t *testing.T) {
	for _, failed := range []bool{false, true} {
		for _, reused := range []bool{false, true} {
			t.Run(fmt.Sprintf("earlier try failed %v, pid reused %v", failed, reused), func(t *testing.T) {
				ot, start := newOwnerTest(t), 5*startTick // P2's
				first := 0                                // P1's fork event
				if reused {
					ot.handle(forkAt(10, 30, 1), exitAt(30, 2*startTick))
					first = 1
				}
				ot.starts[30] = start
				ot.tr.bound = start + 100
				if failed {
					ot.live[30] = false // its leader is exiting
					ot.takeOwner(30, false)
					ot.live[30] = true
					ot.handle(bpf.DrainMark{}) // the failed try's, before the open
				}
				ot.takeOwner(30, true)
				ot.handle(openOf(30, start+2, "/tmp/a")...) // fd 3, generation 1
				ot.handle(bpf.DrainMark{})
				ot.handle(actAt(30, start+1, ot.tr.bound+1, types.ClassTarget)) // the re-arm's
				ot.handle(readOf(30, 3, ot.tr.bound+4)...)
				want := []string{fmt.Sprintf("openat of %d, generation 1", start),
					fmt.Sprintf("read of %d, generation 1", start)}
				if got := calls(ot.events(30)[first:]); !slices.Equal(got, want) {
					t.Errorf("pid 30's calls are %q, want %q; its earlier process is 1", got, want)
				}
			})
		}
	}
}
