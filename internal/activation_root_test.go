package internal_test

// Root tests of the activation (decision #51, task kq4): a process taken on
// is traced only after its activation record, which carries its exact
// start and the bound it passed, and a process that started after its
// entry's bound is refused, counted and reported. They trace only processes
// they start. Listed in gatecmd.RootBPFTests; `mage bpfRootTest` runs them.

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	ibpf "iormesh/internal/bpf"
	"iormesh/internal/types"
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
	cmd := classCmd(classSpin)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	pid := uint32(cmd.Process.Pid)
	if _, err := out.Read(make([]byte, 1)); err != nil {
		return fmt.Errorf("spinner %d: %w", pid, err)
	}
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
