package internal_test

// Root tests of the activation (decision #51, task kq4): a process taken on
// is traced only after its activation record, which carries its exact
// start and the bound it passed, and a process that started after its
// entry's bound is refused, counted and reported. They trace only processes
// they start. Listed in gatecmd.RootBPFTests; `mage bpfRootTest` runs them.

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	ibpf "git.buetow.org/iormesh/internal/bpf"
	"git.buetow.org/iormesh/internal/tracepoints"
	"git.buetow.org/iormesh/internal/types"
)

// pidOf is a record's pid, if it has one.
type pidOf interface{ GetPid() uint32 }

// recordsUntil collects every record until done says the last one is
// there, for at most limit. The batches are not released: the records stay
// the caller's.
func recordsUntil(tr *ibpf.Tracer, limit time.Duration, done func(rec any) bool) ([]any, error) {
	var all []any
	for deadline := time.After(limit); ; {
		select {
		case batch, ok := <-tr.Records():
			if !ok {
				return all, errors.New("the records ended")
			}
			for _, rec := range batch {
				all = append(all, rec)
				if done(rec) {
					return all, nil
				}
			}
		case <-deadline:
			return all, fmt.Errorf("%d records, not the last one", len(all))
		}
	}
}

// groupExitOf says whether rec is pid's group-dead exit record.
func groupExitOf(rec any, pid uint32) bool {
	ev, ok := rec.(*types.ProcessExitEvent)
	return ok && ev.Pid == pid && ev.GroupDead == 1
}

// ownRecord says whether rec is a record of pid's process: any record with
// its pid but the fork record that creates it, which its creator makes.
func ownRecord(rec any, pid uint32) bool {
	if fork, ok := rec.(*types.TaskNewtaskEvent); ok && fork.Pid == fork.Tid && fork.CreatorPid != pid {
		return false
	}
	p, ok := rec.(pidOf)
	return ok && p.GetPid() == pid
}

// activationOrder checks one child's records: a fork record, then its
// activation record before any record of its own, with the fork's class,
// the fork's time as its bound and the exit record's start, which is at or
// before the bound.
func activationOrder(recs []any, child uint32) error {
	var fork *types.TaskNewtaskEvent
	var act *types.ActivationEvent
	for i, rec := range recs {
		switch r := rec.(type) {
		case *types.TaskNewtaskEvent:
			if r.Pid == child && r.Tid == child && r.CreatorPid != child {
				fork = r
				continue
			}
		case *types.ActivationEvent:
			if r.Pid == child && r.EventType == types.ACTIVATION_EVENT && act == nil {
				act = r
				continue
			}
		case *types.ProcessExitEvent:
			if groupExitOf(r, child) && act != nil && act.Start != r.LeaderStart {
				return fmt.Errorf("pid %d: activated with start %d, exits with %d", child, act.Start, r.LeaderStart)
			}
		}
		if act == nil && ownRecord(rec, child) {
			return fmt.Errorf("pid %d: record %d (%T) comes before its activation record", child, i, rec)
		}
	}
	switch {
	case fork == nil || act == nil:
		return fmt.Errorf("pid %d: fork record %v, activation record %v", child, fork != nil, act != nil)
	case act.Bound != fork.Time || act.Start == 0 || act.Start > act.Bound:
		return fmt.Errorf("pid %d: activation start %d, bound %d; the fork's time %d", child, act.Start, act.Bound, fork.Time)
	case types.Class(act.Class) != fork.Class():
		return fmt.Errorf("pid %d: activated as class %d, forked as %d", child, act.Class, fork.Class())
	}
	return nil
}

// TestActivationFirst: the children and grandchildren of a target and of a
// followed process are activated by their own first event, and the record
// of that comes before every record of theirs (decision #51).
func TestActivationFirst(t *testing.T) {
	for _, class := range []types.Class{types.ClassTarget, types.ClassFollowed} {
		t.Run(fmt.Sprint("class ", class), func(t *testing.T) {
			w := newClassWorker(t)
			tr := openTracerWith(t, ibpf.Config{Followed: 8})
			if err := addEntry(tr, w.pid, class); err != nil {
				t.Fatal(err)
			}
			child := w.must(t, "tree")
			last := w.must(t, "tree")
			recs, err := recordsUntil(tr, 5*time.Second, func(rec any) bool { return groupExitOf(rec, last) })
			if err != nil {
				t.Fatal(err)
			}
			grandchildren := 0
			for _, rec := range recs {
				if fork, ok := rec.(*types.TaskNewtaskEvent); ok && fork.Pid == fork.Tid {
					if err := activationOrder(recs, fork.Pid); err != nil {
						t.Error(err)
					}
					if fork.CreatorPid == child {
						grandchildren++
					}
				}
			}
			if grandchildren != 1 {
				t.Errorf("%d fork records by %d, want its one child's", grandchildren, child)
			}
		})
	}
}

// adopt takes a bound and writes pid's word of class with it.
func adopt(tr *ibpf.Tracer, pid uint32, class types.Class) (uint64, error) {
	bound, ok, err := tr.TakeBound()
	if err != nil || !ok {
		return 0, fmt.Errorf("take a bound: %v, %w", ok, err)
	}
	return bound, adoptWith(tr, pid, class, bound)
}

// adoptWith writes pid's word of class with bound.
func adoptWith(tr *ibpf.Tracer, pid uint32, class types.Class, bound uint64) error {
	if got, err := tr.Adopt(pid, class, bound); err != nil || got != ibpf.AdoptWritten {
		return fmt.Errorf("adopt %d: %d, %w", pid, got, err)
	}
	return nil
}

// TestActivationRefused: a process that started after the bound its entry
// was written with is a stranger. The activation pass finds it blocked,
// refuses it, counts it and reports it, and its entry is withdrawn. The
// worker, which started before its own bound, is activated by the same
// pass, as it makes no event while it waits for a command.
func TestActivationRefused(t *testing.T) {
	w := newClassWorker(t)
	tr := openTracerWith(t, ibpf.Config{Followed: 8})
	early, ok, err := tr.TakeBound()
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	stranger := w.must(t, "hold 0")
	defer w.must(t, fmt.Sprint("kill ", stranger))
	late, err := adopt(tr, w.pid, types.ClassTarget)
	if err := errors.Join(err, adoptWith(tr, stranger, types.ClassTarget, early)); err != nil {
		t.Fatal(err)
	}
	if err := tr.ActivationPass(); err != nil {
		t.Fatal(err)
	}
	var refusal, act *types.ActivationEvent
	_, err = recordsUntil(tr, 5*time.Second, func(rec any) bool {
		if a, ok := rec.(*types.ActivationEvent); ok && a.EventType == types.REFUSAL_EVENT && a.Pid == stranger {
			refusal = a
		} else if ok && a.Pid == w.pid {
			act = a
		}
		return refusal != nil && act != nil
	})
	if err != nil {
		t.Fatalf("refusal %v, activation %v: %v", refusal, act, err)
	}
	if refusal.Bound != early || refusal.Start <= early || act.Bound != late || act.Start > late {
		t.Errorf("refusal %+v with bound %d, activation %+v with bound %d", refusal, early, act, late)
	}
	wantWord(t, tr, stranger, rawNone)
	wantWord(t, tr, w.pid, rawTraced)
	if refused, unbound, err := tr.Activations(); refused != 1 || unbound != 0 || err != nil {
		t.Errorf("refused %d, unbound %d (%v); want 1 and 0", refused, unbound, err)
	}
}

// TestActivationBySignal (review K-NB3 of task kq4): a traced process that
// userspace takes on again, so that its word is UNANN, makes no event of
// its own while it waits for a command, and only the signal family and the
// control probes are attached. A signal the untraced test process sends it
// activates it: its activation record, with the new bound, comes before
// the signal record, which names it as a traced target. Taken on again,
// it renames one of its threads (a write to /proc/thread-self/comm, which
// no probe here sees), and the rename hook activates it before the rename
// record. Both hooks read only TRACED words before, and lost these records
// without a count.
//
// Both act on one thread of the worker, pinned to its OS thread ("pin"):
// the signal goes to it by tgkill, and it renames itself. The activation
// record names no thread, so which event activated the process is read
// from the records between it and the hook's own (review item 13 and
// review round 1 of task os4). Every other traced event that can activate
// the process makes its own record after the activation record. So in an
// attempt with no record of the process between the two, no traced event
// of it other than the hook's made a record there: the hook is the one
// that activated it, unless an event whose record was not made (lost,
// counted as a drop) did. One narrow case remains (os4's review round 2):
// another thread's event could make the activation and its exchange, and
// the hook could reserve its own record before that thread reserves its
// own, so no record lies between the two. Only a mutated hook with that
// exact timing could pass falsely. A record of the pinned thread there
// fails the test. One of another thread (the Go runtime's) makes the attempt
// inconclusive, as that thread may have activated the process: the
// trigger is repeated, up to activationTries times, each attempt logged,
// and the test fails if none is conclusive. The worker runs without
// asynchronous preemption (GODEBUG), so its runtime signals itself less.
func TestActivationBySignal(t *testing.T) {
	w := newClassWorker(t)
	tid := w.must(t, "pin")
	tr := openTracerWith(t, ibpf.Config{Followed: 8,
		Probes: ibpf.ProbesFor([]tracepoints.TraceFamily{tracepoints.FamilySignal})})
	if _, err := adopt(tr, w.pid, types.ClassTarget); err != nil {
		t.Fatal(err)
	}
	if err := tr.ActivationPass(); err != nil {
		t.Fatal(err)
	}
	wantWord(t, tr, w.pid, rawTraced)
	activatedBy(t, tr, w.pid, tid, "signal",
		func() error { return unix.Tgkill(int(w.pid), int(tid), unix.SIGWINCH) },
		func(rec any) bool {
			r, ok := rec.(*types.SignalEvent)
			return ok && r.TargetPid == w.pid && r.TargetTid == tid && r.Sig == int32(syscall.SIGWINCH) &&
				r.Scope&types.SIGNAL_SCOPE_TARGET != 0
		})
	activatedBy(t, tr, w.pid, tid, "rename", func() error { _, err := w.do("rename"); return err },
		func(rec any) bool {
			r, ok := rec.(*types.TaskRenameEvent)
			return ok && r.Pid == w.pid && r.Tid == tid
		})
}

// activationTries bounds TestActivationBySignal's attempts per hook.
const activationTries = 5

// activatedBy takes the traced pid on again and runs trigger, until an
// attempt is conclusive (TestActivationBySignal): a record that is wants
// comes after pid's first activation record with the new bound, with no
// record of the process between them. A record of the thread tid there
// fails t; one of another thread makes the attempt inconclusive, which is
// logged.
func activatedBy(t *testing.T, tr *ibpf.Tracer, pid, tid uint32, name string, trigger func() error,
	wants func(any) bool) {
	t.Helper()
	for try := 1; try <= activationTries; try++ {
		between := activationAttempt(t, tr, pid, name, trigger, wants)
		if len(between) == 0 {
			t.Logf("%s: attempt %d of %d conclusive", name, try, activationTries)
			return
		}
		for _, rec := range between {
			if aboutThread(rec, pid, tid) {
				t.Fatalf("%s: attempt %d: a record of thread %d between the activation record and the hook's: %+v",
					name, try, tid, between)
			}
		}
		t.Logf("%s: attempt %d of %d inconclusive: records of other threads of pid %d between: %+v",
			name, try, activationTries, pid, between)
	}
	t.Fatalf("%s: all %d attempts inconclusive", name, activationTries)
}

// activationAttempt is one of activatedBy's attempts: it returns the
// records of pid's process between its first activation record with the
// new bound and the record that is wants, and fails t if either is not
// there.
func activationAttempt(t *testing.T, tr *ibpf.Tracer, pid uint32, name string, trigger func() error,
	wants func(any) bool) []any {
	t.Helper()
	bound, ok, err := tr.TakeBound()
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	if a, err := tr.Adopt(pid, types.ClassTarget, bound); err != nil || a != ibpf.AdoptRearmed {
		t.Fatalf("%s: take %d on again: %d, %v; want re-armed", name, pid, a, err)
	}
	wantWord(t, tr, pid, rawUnann)
	if err := trigger(); err != nil {
		t.Fatal(name, err)
	}
	var act *types.ActivationEvent
	var between []any
	_, err = recordsUntil(tr, 5*time.Second, func(rec any) bool {
		if r, ok := rec.(*types.ActivationEvent); ok && act == nil && r.Pid == pid &&
			r.EventType == types.ACTIVATION_EVENT && r.Bound == bound {
			act = r
			return false
		}
		if wants(rec) {
			return true
		}
		if act != nil && aboutProcess(rec, pid) {
			between = append(between, rec)
		}
		return false
	})
	if err != nil || act == nil {
		t.Fatalf("%s record of the process taken on again: %v; activation record with bound %d before it: %v",
			name, err, bound, act != nil)
	}
	return between
}

// aboutProcess reports whether rec is pid's own record (ownRecord) or a
// signal record that names pid's process as its target.
func aboutProcess(rec any, pid uint32) bool {
	if s, ok := rec.(*types.SignalEvent); ok && s.TargetPid == pid {
		return true
	}
	return ownRecord(rec, pid)
}

// aboutThread reports whether rec is a record of pid's thread tid, or a
// signal record that names that thread as its target.
func aboutThread(rec any, pid, tid uint32) bool {
	if s, ok := rec.(*types.SignalEvent); ok && s.TargetPid == pid && s.TargetTid == tid {
		return true
	}
	r, ok := rec.(interface{ GetTid() uint32 })
	return ok && ownRecord(rec, pid) && r.GetTid() == tid
}

// wantWord fails t unless pid's target_map word has state.
func wantWord(t *testing.T, tr *ibpf.Tracer, pid uint32, state uint64) {
	t.Helper()
	v, ok, err := getTarget(tr, pid)
	if err != nil || !ok || v.Word>>62 != state {
		t.Errorf("pid %d: word %#x (entry %v, %v), want state %d", pid, v.Word, ok, err, state)
	}
}

// raceRounds is how many spinning processes TestActivationOrderRace takes
// on; raceRecords how many of a process's records it reads after its
// activation record.
const (
	raceRounds  = 20
	raceRecords = 200
)

// TestActivationOrderRace: a process whose two threads make syscalls on two
// CPUs is taken on. One activates it; the other's exchange loses or its
// first look already sees TRACED. With the window between the record's
// reserve and the exchange widened (Config.TestWiden), no record of the
// process comes before its activation record, in every round. Reserving
// after the exchange fails this (kr4: 150 of 200 rounds).
func TestActivationOrderRace(t *testing.T) {
	if runtime.NumCPU() < 2 {
		t.Skip("needs two CPUs")
	}
	tr := openTracerWith(t, ibpf.Config{TestWiden: true})
	bad := 0
	for round := range raceRounds {
		if err := raceRound(tr); err != nil {
			bad++
			t.Logf("round %d: %v", round, err)
		}
	}
	if bad != 0 {
		t.Errorf("%d of %d rounds have a record before the activation record", bad, raceRounds)
	}
}

// raceRound takes one spinning process on and checks its records.
func raceRound(tr *ibpf.Tracer) error {
	pid, stop, err := spinProcess()
	if err != nil {
		return err
	}
	defer stop()
	if _, err := adopt(tr, pid, types.ClassTarget); err != nil {
		return err
	}
	seen, after := false, 0
	recs, err := recordsUntil(tr, 5*time.Second, func(rec any) bool {
		if a, ok := rec.(*types.ActivationEvent); ok && a.Pid == pid {
			seen = true
		} else if seen && ownRecord(rec, pid) {
			after++
		}
		return after >= raceRecords
	})
	if err != nil {
		return err
	}
	for i, rec := range recs {
		if a, ok := rec.(*types.ActivationEvent); ok && a.Pid == pid {
			return nil
		}
		if ownRecord(rec, pid) {
			return fmt.Errorf("record %d (%T) of %d before its activation record", i, rec, pid)
		}
	}
	return fmt.Errorf("no activation record of %d", pid)
}

// classSpin is the role of TestActivationOrderRace's process: spinThreads
// threads that close fd -1 in a loop, each on its own thread, started
// before it says so with one byte on stdout.
const classSpin = "spin"

const spinThreads = 2

// runClassSpin is the role classSpin. It runs until it is killed.
func runClassSpin() error {
	started := make(chan struct{})
	for range spinThreads {
		go func() {
			runtime.LockOSThread()
			started <- struct{}{}
			for {
				_, _, _ = syscall.RawSyscall(unix.SYS_CLOSE, ^uintptr(0), 0, 0)
			}
		}()
	}
	for range spinThreads {
		<-started
	}
	if _, err := os.Stdout.Write([]byte{'s'}); err != nil {
		return err
	}
	select {}
}

// spinProcess starts a classSpin process and waits until its threads spin.
// stop kills it and waits for it.
func spinProcess() (pid uint32, stop func(), err error) {
	cmd := classCmd(classSpin)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return 0, nil, err
	}
	if err := cmd.Start(); err != nil {
		return 0, nil, err
	}
	stop = func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }
	pid = uint32(cmd.Process.Pid)
	if _, err := out.Read(make([]byte, 1)); err != nil {
		stop()
		return 0, nil, fmt.Errorf("spinner %d: %w", pid, err)
	}
	return pid, stop, nil
}

// fullRingDrops is how many lost records TestActivationFullRing waits for
// once the ring is full and only the process taken on runs.
const fullRingDrops = 1000

// kernelDropsReach waits, at most 5 seconds, until the kernel has counted
// at least n lost records, and returns the count. It polls: the counter
// has no event to wait for.
func kernelDropsReach(tr *ibpf.Tracer, n uint64) (uint64, error) {
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		l, err := tr.Losses()
		if err != nil || l.Kernel >= n {
			return l.Kernel, err
		}
		if time.Now().After(deadline) {
			return l.Kernel, fmt.Errorf("%d records lost, want at least %d", l.Kernel, n)
		}
	}
}

// TestActivationFullRing: with the ring full, the activation record of a
// process taken on has no room (decision #51). Then each of its events is
// lost and counted as a drop, and none of its records is let through; once
// the reader makes room, its activation record comes before every record
// of its own. The reader is held (Buffer 1, nothing read) while a first
// spinner fills the ring; that one is killed before the second is taken
// on, so the drops counted after that are the second's. The leftover room
// may still hold the 56-byte activation record, and then the records after
// it are the drops; the test logs which it was.
func TestActivationFullRing(t *testing.T) {
	requireRoot(t)
	tr := openTracerWith(t, ibpf.Config{Buffer: 1})
	flood, stopFlood, err := spinProcess()
	if err != nil {
		t.Fatal(err)
	}
	_, err = adopt(tr, flood, types.ClassTarget)
	if err == nil {
		_, err = kernelDropsReach(tr, 1)
	}
	stopFlood()
	if err != nil {
		t.Fatal(err)
	}
	before, err := tr.Losses()
	if err != nil {
		t.Fatal(err)
	}
	pid, stop, err := spinProcess()
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	bound, err := adopt(tr, pid, types.ClassTarget)
	if err == nil {
		_, err = kernelDropsReach(tr, before.Kernel+fullRingDrops)
	}
	if err != nil {
		t.Fatal(err)
	}
	v, _, err := getTarget(tr, pid)
	if state := v.Word >> 62; err != nil || (state != rawUnann && state != rawTraced) {
		t.Fatalf("pid %d: word %#x (%v) while the ring is full", pid, v.Word, err)
	}
	t.Logf("ring full: %d records lost after %d was taken on, its word in state %d", fullRingDrops, pid, v.Word>>62)
	checkAfterFullRing(t, tr, pid, bound)
}

// checkAfterFullRing reads the ring until raceRecords records of pid came
// after its activation record, or one before it, and checks the order, the
// record and that every loss is a counted drop.
func checkAfterFullRing(t *testing.T, tr *ibpf.Tracer, pid uint32, bound uint64) {
	t.Helper()
	var act *types.ActivationEvent
	after := 0
	recs, err := recordsUntil(tr, 20*time.Second, func(rec any) bool {
		if a, ok := rec.(*types.ActivationEvent); ok && a.Pid == pid && act == nil {
			act = a
		} else if ownRecord(rec, pid) {
			after++
		}
		return after >= raceRecords || (act == nil && after > 0)
	})
	if err != nil {
		t.Fatalf("activation record %v, %d records after it: %v", act != nil, after, err)
	}
	for i, rec := range recs {
		if a, ok := rec.(*types.ActivationEvent); ok && a == act {
			break
		}
		if ownRecord(rec, pid) {
			t.Fatalf("record %d (%T) of %d before its activation record", i, rec, pid)
		}
	}
	if act.EventType != types.ACTIVATION_EVENT || act.Bound != bound || act.Start == 0 || act.Start > bound {
		t.Errorf("activation record %+v, want bound %d and a start at or before it", act, bound)
	}
	l, err := tr.Losses()
	refused, unbound, err2 := tr.Activations()
	if err := errors.Join(err, err2); err != nil || l.Total() != l.Kernel || refused != 0 || unbound != 0 {
		t.Errorf("losses %+v, refused %d, unbound %d (%v); want only kernel drops", l, refused, unbound, err)
	}
}

// TestActivationSeedsBlocked: a process that is taken on while it blocks in
// accept makes no event of its own. The seeding still registers its
// accepted socket, and the socket's seed record comes after the process's
// activation record, with the same start (decision #51: the activation
// pass, and the seeding iterator before it reserves a seed record).
func TestActivationSeedsBlocked(t *testing.T) {
	requireRoot(t)
	tr := openTracerWith(t, ibpf.Config{})
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	w, err := startNSWorkload("env", startChildEnv+"="+startWork, self, "-test.run=^$")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = w.cmd.Process.Kill(); w.stop() }()
	r := &stampRun{tr: tr, w: w, pid: uint32(w.cmd.Process.Pid)}
	port, conn, err := blockAfterAccept(r)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	bound, err := adopt(tr, r.pid, types.ClassTarget)
	if err == nil {
		err = tr.SeedSockets()
	}
	if err != nil {
		t.Fatal(err)
	}
	recs, err := recordsUntil(tr, 5*time.Second, func(rec any) bool {
		ev, ok := rec.(*types.TcpStateEvent)
		return ok && ev.Pid == r.pid && ev.Sport == port && ev.Oldstate == types.TCP_STATE_INITIAL_SERVER
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := seededAfterActivation(recs, r.pid, bound); err != nil {
		t.Error(err)
	}
}

// blockAfterAccept has r's process listen and accept one connection, and
// then accept again, which blocks. It returns the listener's port and the
// connection's other end once the process waits in accept4.
func blockAfterAccept(r *stampRun) (uint32, *net.TCPConn, error) {
	answer, err := r.do("listen")
	if err != nil {
		return 0, nil, err
	}
	var port uint32
	if _, err := fmt.Sscan(answer, &port); err != nil {
		return 0, nil, err
	}
	conn, err := net.DialTCP("tcp4", nil, &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: int(port)})
	if err != nil {
		return 0, nil, err
	}
	_, err = r.do("accept")
	if err == nil {
		_, err = io.WriteString(r.w.stdin, "accept\n")
	}
	if err == nil {
		err = waitInSyscall(r.pid, unix.SYS_ACCEPT4)
	}
	if err != nil {
		_ = conn.Close()
		return 0, nil, err
	}
	return port, conn, nil
}

// waitInSyscall waits, at most 5 seconds, until a thread of pid blocks in
// system call nr (/proc/PID/task/TID/syscall). It polls: a blocked thread
// sends no signal.
func waitInSyscall(pid uint32, nr int) error {
	want := fmt.Sprint(nr) + " "
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		tasks, err := os.ReadDir(fmt.Sprintf("/proc/%d/task", pid))
		if err != nil {
			return err
		}
		for _, task := range tasks {
			raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/task/%s/syscall", pid, task.Name()))
			if err == nil && strings.HasPrefix(string(raw), want) {
				return nil
			}
		}
	}
	return fmt.Errorf("no thread of %d blocks in system call %d", pid, nr)
}

// classOutside is the role of TestActivationOutsideCreator's tracer, pid 1
// of a private PID namespace (runClassOutside).
const classOutside = "outside"

// outsidePid is the pid, in that namespace, of the child that a process
// outside it forks there.
const outsidePid = 21000

// TestActivationOutsideCreator (flaw D of decision #51, on the real object):
// a process outside the tracer's PID namespace forks a child into it, at a
// pid with a stale TRACED word. The fork hook makes no record for such a
// creator, but re-arms the word before it returns, so the child, which
// started after the word's start, is refused (N) and counted. The pid is
// asked for (clone3's set_tid) only in that private namespace.
func TestActivationOutsideCreator(t *testing.T) {
	requireRoot(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	w, err := startNSWorkload("unshare", "--pid", "--fork", "--kill-child", "--mount-proc",
		"env", classRoleEnv+"="+classOutside, self, "-test.run=^$")
	if err != nil {
		t.Fatal(err)
	}
	defer w.stop()
	if !w.acks.Scan() || w.acks.Text() != "ready" {
		t.Fatalf("namespace tracer: %q, %v", w.acks.Text(), w.acks.Err())
	}
	nsfd, err := privatePidNS(w.cmd.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = unix.Close(nsfd) }()
	release, err := forkInto(nsfd, outsidePid)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if _, err := io.WriteString(w.stdin, "forked\n"); err != nil {
		t.Fatal(err)
	}
	if !w.acks.Scan() {
		t.Fatalf("no answer: %v", w.acks.Err())
	}
	if got := w.acks.Text(); got != "N- 1" {
		t.Errorf("the child's entries and the refusals counted: %q, want \"N- 1\"", got)
	}
}

// privatePidNS opens the PID namespace of unshare's child, pid 1 there,
// and fails if it is the host's (PROC_PID_INIT_INO).
func privatePidNS(unshare int) (int, error) {
	first, err := childPid(unshare)
	if err != nil {
		return 0, err
	}
	fd, err := unix.Open(fmt.Sprintf("/proc/%d/ns/pid", first), unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		return 0, err
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil || st.Ino == 0xEFFFFFFC {
		_ = unix.Close(fd)
		return 0, fmt.Errorf("namespace of %d: inode %#x, %v; want a private one", first, st.Ino, err)
	}
	return fd, nil
}

// forkInto forks, from a thread whose children go to the PID namespace of
// nsfd, a child with pid there, which waits. release kills the child and
// waits for it; only then may the thread end, as the child's parent-death
// signal is bound to it. The thread stays locked, so it ends with its
// goroutine: it left the host's namespace for its children.
func forkInto(nsfd int, pid int32) (release func(), err error) {
	forked, done, ended := make(chan error), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(ended)
		runtime.LockOSThread()
		child, err := 0, unix.Setns(nsfd, unix.CLONE_NEWPID)
		if err == nil {
			child, err = classClone(pid, false)
		}
		forked <- err
		<-done
		if err == nil {
			_, _ = unix.Kill(child, unix.SIGKILL), classWait(child)
		}
	}()
	if err := <-forked; err != nil {
		close(done)
		<-ended
		return nil, err
	}
	return func() { close(done); <-ended }, nil
}

// runClassOutside is the role classOutside. It gives outsidePid a bare
// target word, TRACED with no start, as an earlier process's left by a
// skipped exit is, says "ready" and waits for "forked". Then it runs the
// activation pass and answers with the child's entries (rawEntries) and the
// refusals counted, and waits for the end of in.
func runClassOutside(in io.Reader, out io.Writer) error {
	if err := inPrivatePidNS(); err != nil || os.Getpid() != 1 {
		return fmt.Errorf("pid %d, want 1 in a private PID namespace (%v)", os.Getpid(), err)
	}
	tr, err := ibpf.Open(ibpf.Config{Followed: 8})
	if err != nil {
		return err
	}
	defer func() { _ = tr.Close() }()
	if err := tr.AddTarget(outsidePid); err != nil {
		return err
	}
	lines := bufio.NewScanner(in)
	if _, err := fmt.Fprintln(out, "ready"); err != nil {
		return err
	}
	if !lines.Scan() || lines.Text() != "forked" {
		return fmt.Errorf("no fork: %q, %v", lines.Text(), lines.Err())
	}
	if err := tr.ActivationPass(); err != nil {
		return err
	}
	entries, err1 := rawEntries(tr, outsidePid)
	refused, _, err2 := tr.Activations()
	if err := errors.Join(err1, err2); err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, entries, refused)
	_, err2 = io.Copy(io.Discard, in)
	return errors.Join(err, err2)
}

// seededAfterActivation checks that recs, which end with pid's seed record,
// have pid's activation record, with bound, before it and before any other
// record of pid, and that it has the seed record's start.
func seededAfterActivation(recs []any, pid uint32, bound uint64) error {
	var act *types.ActivationEvent
	for i, rec := range recs {
		if a, ok := rec.(*types.ActivationEvent); ok && a.Pid == pid && act == nil {
			act = a
			continue
		}
		if act == nil && ownRecord(rec, pid) {
			return fmt.Errorf("record %d (%T) of %d before its activation record", i, rec, pid)
		}
	}
	seed := recs[len(recs)-1].(*types.TcpStateEvent)
	if act == nil || act.Bound != bound || act.Start == 0 || act.Start > bound || act.Start != seed.OwnerStart {
		return fmt.Errorf("activation record %+v, seed record's start %d; want bound %d", act, seed.OwnerStart, bound)
	}
	return nil
}
