package internal_test

// Root test of decision #57 (task pq4): a target's child whose fork record a
// full ring lost is traced by the kernel, unknown to userspace, until the
// activation pass puts its activation record before a mark asked after the
// pass. It traces only processes it starts. Listed in
// gatecmd.RootBPFTests; `mage bpfRootTest` runs them.

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	ibpf "git.buetow.org/iormesh/internal/bpf"
	"git.buetow.org/iormesh/internal/types"
)

// inSyscall waits, at most 5 seconds, until pid's only running thread is in
// system call nr (/proc/<pid>/syscall, readable by root).
func inSyscall(pid uint32, nr int) error {
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/syscall", pid))
		if err != nil {
			return err
		}
		if f := strings.Fields(string(raw)); len(f) > 0 && f[0] == strconv.Itoa(nr) {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("pid %d is in %q, want system call %d", pid, strings.TrimSpace(string(raw)), nr)
		}
	}
}

// untilMark asks for a mark and hands each record before it to seen, which
// must copy what it keeps: each batch is released after it.
func untilMark(tr *ibpf.Tracer, seen func(rec any)) error {
	if err := tr.MarkDrain(); err != nil {
		return err
	}
	for deadline := time.After(20 * time.Second); ; {
		select {
		case batch, ok := <-tr.Records():
			if !ok {
				return errors.New("the records ended")
			}
			marked := false
			for _, rec := range batch {
				if _, ok := rec.(ibpf.DrainMark); ok {
					marked = true
				} else if !marked {
					seen(rec)
				}
			}
			tr.Release(batch)
			if marked {
				return nil
			}
		case <-deadline:
			return errors.New("no mark within 20 s")
		}
	}
}

// wordOf is pid's word of class in tr's maps (Tracer.Words), if it has a
// live one.
func wordOf(t *testing.T, tr *ibpf.Tracer, pid uint32, class types.Class) (ibpf.Word, bool) {
	t.Helper()
	words, err := tr.Words()
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range words {
		if w.Pid == pid && w.Class == class {
			return w, true
		}
	}
	return ibpf.Word{}, false
}

// TestLostForkFound (decision #57): the reader is held while a flooding
// target fills the ring. The worker, a target activated before, forks a
// child that waits in ppoll: its fork record, and its activation at its
// first calls, are lost and counted, and its target word stays UNANN, which
// Tracer.Words shows. Nothing of the child comes before a mark asked once the
// flood has ended. The activation pass then activates it: its activation
// record, of the target class, with its exact start at or before the word's
// bound, comes before a mark asked after the pass, and its word is TRACED
// with that start.
func TestLostForkFound(t *testing.T) {
	w := newClassWorker(t)
	tr := openTracerWith(t, ibpf.Config{Buffer: 1})
	if _, err := adopt(tr, w.pid, types.ClassTarget); err != nil {
		t.Fatal(err)
	}
	if err := tr.ActivationPass(); err != nil {
		t.Fatal(err)
	}
	flood, stopFlood, err := spinProcess()
	if err != nil {
		t.Fatal(err)
	}
	defer stopFlood()
	if _, err = adopt(tr, flood, types.ClassTarget); err == nil {
		_, err = kernelDropsReach(tr, 1)
	}
	if err != nil {
		t.Fatal(err)
	}
	before, err := tr.Losses()
	if err != nil {
		t.Fatal(err)
	}
	child := w.must(t, "hold 0")
	defer w.must(t, fmt.Sprint("kill ", child))
	if err := inSyscall(child, unix.SYS_PPOLL); err != nil {
		t.Fatal(err)
	}
	stopFlood()
	checkLostFork(t, tr, child, before)
	checkFoundByPass(t, tr, child)
}

// checkLostFork checks that nothing of child came, that records were lost
// since before, and that child's target word waits UNANN.
func checkLostFork(t *testing.T, tr *ibpf.Tracer, child uint32, before ibpf.Losses) {
	t.Helper()
	var got []string
	err := untilMark(tr, func(rec any) {
		if p, ok := rec.(pidOf); ok && p.GetPid() == child {
			got = append(got, fmt.Sprintf("%T", rec))
		}
	})
	if err != nil || len(got) != 0 {
		t.Fatalf("records of %d before the pass: %v (%v); want none, its fork record lost", child, got, err)
	}
	after, err := tr.Losses()
	if err != nil || after.Kernel <= before.Kernel {
		t.Fatalf("lost records %d, then %d (%v); want more", before.Kernel, after.Kernel, err)
	}
	if word, ok := wordOf(t, tr, child, types.ClassTarget); !ok || !word.Unann() {
		t.Fatalf("pid %d: target word %+v (%v); want UNANN", child, word, ok)
	}
}

// checkFoundByPass runs the activation pass and checks child's activation
// record before the mark after it, and its word then.
func checkFoundByPass(t *testing.T, tr *ibpf.Tracer, child uint32) {
	t.Helper()
	word, _ := wordOf(t, tr, child, types.ClassTarget)
	if err := tr.ActivationPass(); err != nil {
		t.Fatal(err)
	}
	var act *types.ActivationEvent
	err := untilMark(tr, func(rec any) {
		if a, ok := rec.(*types.ActivationEvent); ok && a.Pid == child && act == nil {
			c := *a
			act = &c
		}
	})
	if err != nil || act == nil {
		t.Fatalf("no activation record of %d before the mark (%v)", child, err)
	}
	if act.EventType != types.ACTIVATION_EVENT || types.Class(act.Class) != types.ClassTarget ||
		act.Bound != word.Time || act.Start == 0 || act.Start > act.Bound {
		t.Fatalf("activation record %+v; want the target class, bound %d and a start at or before it", act, word.Time)
	}
	if now, ok := wordOf(t, tr, child, types.ClassTarget); !ok || !now.Traced() || now.Time != act.Start {
		t.Fatalf("pid %d: target word %+v (%v); want TRACED(%d)", child, now, ok, act.Start)
	}
}
