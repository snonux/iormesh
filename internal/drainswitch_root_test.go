package internal_test

// Root tests of the drain switch (decision #53, task nq4): at a session's
// end one kernel switch stops the records of every followed process, its
// children's included, while the targets trace on. A mark asked for once
// the switch has returned comes after every record a followed process
// made itself; none comes after it.

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	ibpf "git.buetow.org/iormesh/internal/bpf"
	"git.buetow.org/iormesh/internal/types"
)

// drainBusyScript appends a line to the file $1 and has a child open
// probePath, round after round without a pause, until it is killed: a
// followed process that forks all the time.
var drainBusyScript = fmt.Sprintf(`while :; do echo x >> "$1"; bash -c 'exec 3< %s'; done`, probePath)

// startBusy starts drainBusyScript and returns it with the file it
// appends to. It is killed when the test ends, before startScript's
// cleanup waits for it.
func startBusy(t *testing.T) (*target, string) {
	t.Helper()
	rounds := filepath.Join(t.TempDir(), "rounds")
	p := startScript(t, "bash", "-c", drainBusyScript, "busy", rounds)
	t.Cleanup(func() { _ = p.cmd.Process.Kill() })
	return p, rounds
}

// followedTree reads records until root's descendants have forked n
// children, and returns the pids of root and of every descendant a fork
// record named. Every other record must be one of target's.
func followedTree(t *testing.T, tr *ibpf.Tracer, root, target uint32, n int) map[uint32]bool {
	t.Helper()
	tree, forks := map[uint32]bool{root: true}, 0
	// Whole batches: a fork record left unread in one would make its
	// child's later records look like a stranger's.
	for deadline := time.After(10 * time.Second); forks < n; {
		select {
		case batch, ok := <-tr.Records():
			if !ok {
				t.Fatal("the records ended")
			}
			for _, rec := range batch {
				forks += noteTree(t, tree, target, rec)
			}
		case <-deadline:
			t.Fatalf("the followed process: %d forks seen, want %d", forks, n)
		}
	}
	return tree
}

// noteTree adds the child of a fork record whose creator is in tree, and
// returns 1 for it. A record of a process neither in tree nor target
// fails the test: nothing else is traced.
func noteTree(t *testing.T, tree map[uint32]bool, target uint32, rec any) int {
	t.Helper()
	if r, ok := rec.(*types.TaskNewtaskEvent); ok && tree[r.CreatorPid] && r.Pid == r.Tid && r.Pid != r.CreatorPid {
		tree[r.Pid] = true
		return 1
	}
	if pid, ok := recordPid(rec); ok && pid != target && !tree[pid] {
		t.Fatalf("a record (%T) of pid %d, which is neither the target %d nor followed", rec, pid, target)
	}
	return 0
}

// recordsAfterMark reads the records up to the next mark, noting the
// followed tree's new children, then runs then, and returns the records
// that come within wait. The reader may deliver records placed after the
// mark ahead of it, in the batch it read last (bpf.Tracer.MarkDrain
// promises only what was placed before), so then pokes the target only
// once the mark has come: its records are then certainly after it.
func recordsAfterMark(t *testing.T, tr *ibpf.Tracer, tree map[uint32]bool, target uint32,
	then func(), wait time.Duration) []any {
	t.Helper()
	if _, err := recordsUntil(tr, 10*time.Second, func(rec any) bool {
		if _, ok := rec.(ibpf.DrainMark); ok {
			return true
		}
		noteTree(t, tree, target, rec)
		return false
	}); err != nil {
		t.Fatalf("no mark: %v", err)
	}
	then()
	after, _ := recordsUntil(tr, wait, func(any) bool { return false })
	return after
}

// TestDrainSwitchStopsFollowed (decision #53): a followed process forks
// children without a pause, and they make records, until the switch. After
// the mark asked for once StopFollowed has returned, only the target's
// records come: none of the followed process, of a child it forked before
// the switch, or of one it forks after. The followed process runs on, and
// keeps its entry. Widened, the fork hook spends a while between its look
// at the switch and its reserve (Config.TestWiden): without the barrier, a
// fork record could then come after the mark. That shows a missing barrier
// only by chance.
func TestDrainSwitchStopsFollowed(t *testing.T) {
	for _, widen := range []bool{false, true} {
		t.Run(fmt.Sprintf("widen=%v", widen), func(t *testing.T) {
			tg := startTarget(t)
			busy, rounds := startBusy(t)
			tr := openTracerWith(t, ibpf.Config{Pids: []uint32{tg.pid()}, Followed: 64, TestWiden: widen})
			if added, err := tr.AddFollowed(busy.pid()); !added || err != nil {
				t.Fatalf("AddFollowed: %v, %v", added, err)
			}
			tree := followedTree(t, tr, busy.pid(), tg.pid(), 20)
			if err := tr.StopFollowed(); err != nil {
				t.Fatal(err)
			}
			if err := tr.MarkDrain(); err != nil {
				t.Fatal(err)
			}
			before := fileSize(t, rounds)
			after := recordsAfterMark(t, tr, tree, tg.pid(), func() { tg.poke(t) }, time.Second)
			wantOnlyTarget(t, after, tg.pid())
			if fileSize(t, rounds) <= before {
				t.Error("the followed process did not run on after the switch")
			}
			wantEntry(t, tr, "the followed process after the switch", busy.pid(), types.ClassFollowed)
			if err := syscall.Kill(int(busy.pid()), 0); err != nil {
				t.Errorf("the followed process is gone: %v", err)
			}
		})
	}
}

// wantOnlyTarget requires the target's open of probePath among after, and
// no record a process makes itself of any other pid, nor an activation or
// a fork record of the followed class.
func wantOnlyTarget(t *testing.T, after []any, target uint32) {
	t.Helper()
	opened, followed, others, first := false, 0, 0, ""
	for _, rec := range after {
		switch r := rec.(type) {
		case *types.OpenEvent:
			opened = opened || (r.Pid == target && types.StringValue(r.Filename[:]) == probePath)
		case *types.ActivationEvent:
			if types.Class(r.Class) == types.ClassFollowed {
				followed++
			}
		case *types.TaskNewtaskEvent:
			if r.Class() == types.ClassFollowed {
				followed++
			}
		}
		if pid, ok := recordPid(rec); ok && pid != target {
			if others++; others == 1 {
				first = fmt.Sprintf("%T of pid %d", rec, pid)
			}
		}
	}
	if others != 0 || followed != 0 {
		t.Errorf("after the mark: %d records of other pids than the target %d (the first: %s), "+
			"%d fork or activation records of the followed class; want none", others, target, first, followed)
	}
	if !opened {
		t.Errorf("the target's open after the mark is missing from %d records", len(after))
	}
}

// fileSize is the size of the file at path.
func fileSize(t *testing.T, path string) int64 {
	t.Helper()
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return st.Size()
}

// waitInRead waits, at most 5 s, until pid's thread waits in a read, as
// /proc/<pid>/syscall shows: it makes no event until something wakes it.
func waitInRead(t *testing.T, pid uint32) {
	t.Helper()
	read := strconv.Itoa(unix.SYS_READ)
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		b, err := os.ReadFile(fmt.Sprintf("/proc/%d/syscall", pid))
		if err != nil {
			t.Fatal(err)
		}
		if f := strings.Fields(string(b)); len(f) > 0 && f[0] == read {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("pid %d does not wait in a read: %q", pid, b)
		}
	}
}

// TestDrainSwitchKeepsMove (decision #53): a followed process that is being
// moved to the targets (decision #52) when the switch flips is not cut
// off. Its target word is UNANN at the switch; its next event activates it
// as a target, after the mark, and its child is a target's.
func TestDrainSwitchKeepsMove(t *testing.T) {
	p := startScript(t, "bash", "-c", forkingScript)
	tr := openTracerWith(t, ibpf.Config{Followed: 8})
	takeOn := func(class types.Class) {
		t.Helper()
		if _, a, err := tr.TakeOn(p.pid(), class, func() bool { return true }); err != nil || !a.Taken() {
			t.Fatalf("take %d on as class %d: %d, %v", p.pid(), class, a, err)
		}
	}
	takeOn(types.ClassFollowed)
	first := pokeChild(t, p)
	if forks, _ := classRecords(tr, first); forks[first] != types.ClassFollowed {
		t.Fatalf("fork records %v; want the followed process's child %d followed", forks, first)
	}
	// Its acknowledgement comes before its next read: until it waits in
	// that read, its next event could activate the move before the switch
	// (one run of the final checks saw U-, the activation half done).
	waitInRead(t, p.pid())
	takeOn(types.ClassTarget)
	if e, err := rawEntries(tr, p.pid()); err != nil || e != "UF" {
		t.Fatalf("entries %s (%v) before the switch; want UF: moving, still followed", e, err)
	}
	if err := tr.StopFollowed(); err != nil {
		t.Fatal(err)
	}
	if err := tr.MarkDrain(); err != nil {
		t.Fatal(err)
	}
	if _, err := recordsUntil(tr, 5*time.Second, func(rec any) bool {
		_, ok := rec.(ibpf.DrainMark)
		return ok
	}); err != nil {
		t.Fatalf("no mark: %v", err)
	}
	child := pokeChild(t, p)
	if forks, exits := classRecords(tr, child); forks[child] != types.ClassTarget || exits[child] != types.ClassTarget {
		t.Fatalf("after the switch, p forked %d: fork records %v, exit records %v; want a target's child",
			child, forks, exits)
	}
	// Its own fork activated the target word, which frees its followed
	// room as before the switch (decision #52).
	if e, err := rawEntries(tr, p.pid()); err != nil || e != "T-" {
		t.Fatalf("entries %s (%v) after the switch; want T-: a target, its followed room freed", e, err)
	}
}

// TestDrainSwitchNoActivation (decision #53): a followed word taken on
// before the switch, and not activated yet, never activates after it: the
// process's events, and an activation pass, neither activate nor refuse
// it, and none of its records comes. The word stays UNANN. A followed
// adoption after the switch is refused, and writes nothing.
func TestDrainSwitchNoActivation(t *testing.T) {
	tg, q, late := startTarget(t), startTarget(t), startTarget(t)
	tr := openTracerWith(t, ibpf.Config{Pids: []uint32{tg.pid()}, Followed: 8})
	if _, a, err := tr.TakeOn(q.pid(), types.ClassFollowed, func() bool { return true }); err != nil || !a.Taken() {
		t.Fatalf("take %d on as followed: %d, %v", q.pid(), a, err)
	}
	if err := tr.StopFollowed(); err != nil {
		t.Fatal(err)
	}
	if _, a, err := tr.TakeOn(late.pid(), types.ClassFollowed, func() bool { return true }); a != ibpf.AdoptStopped || err != nil {
		t.Fatalf("a followed take-on after the switch: %d, %v; want AdoptStopped", a, err)
	}
	if e, err := rawEntries(tr, late.pid()); err != nil || e != "--" {
		t.Fatalf("entries %s (%v) of a process taken on after the switch; want none", e, err)
	}
	if err := tr.MarkDrain(); err != nil {
		t.Fatal(err)
	}
	after := recordsAfterMark(t, tr, map[uint32]bool{}, tg.pid(), func() {
		q.poke(t)
		if err := tr.ActivationPass(); err != nil {
			t.Fatal(err)
		}
		tg.poke(t)
	}, time.Second)
	for _, rec := range after {
		if r, ok := rec.(*types.ActivationEvent); ok && r.Pid == q.pid() {
			t.Errorf("an activation or refusal record (type %d) of %d after the switch", r.EventType, q.pid())
		}
	}
	wantOnlyTarget(t, after, tg.pid())
	if e, err := rawEntries(tr, q.pid()); err != nil || e != "-U" {
		t.Fatalf("entries %s (%v); want -U: the followed word never activated", e, err)
	}
	if refused, _, err := tr.Activations(); err != nil || refused != 0 {
		t.Errorf("%d activations refused (%v); want none", refused, err)
	}
}
