package bpf

import (
	"errors"
	"fmt"
	"syscall"

	"golang.org/x/sys/unix"

	"git.buetow.org/iormesh/internal/types"
)

// TakeOn takes pid's running process on as class, a target or a followed
// process (decision #51). The order is what makes it safe:
//
//  1. a pidfd pins the process that has pid now;
//  2. same checks that it is the process the caller means (its /proc
//     identity); the pidfd, opened before, then names that one;
//  3. the kernel takes a bound (TakeBound);
//  4. the pidfd says the process still runs: it was alive at the bound,
//     so it started before it, and any later process of pid after it;
//  5. only then is the word written (Adopt).
//
// Writing before step 4 could trace a stranger: the process exits and is
// reaped after step 2, another one gets pid, the bound is taken after that
// one's start, the word is written, the check fails, and the word, which
// the newcomer passes, stays. Nothing is ever undone: a removal by pid
// could take the entry of the pid's next process. A word that is written
// while the process passes its exit hook, and so is never removed, is
// withdrawn by the sweep.
//
// The answer is the bound and the kernel's Adoption, or AdoptGone (the
// process ended, or same said no) or AdoptUnbound (no bound, counted; ask
// again later); Adoption.Taken says whether the process will activate the
// word. A full map is an error: ErrFollowedFull for a followed process,
// E2BIG for a target.
func (t *Tracer) TakeOn(pid uint32, class types.Class, same func() bool) (bound uint64, a Adoption, err error) {
	fd, a, err := pin(pid, same)
	if fd < 0 {
		return 0, a, err
	}
	defer func() { _ = unix.Close(fd) }()
	bound, ok, err := t.TakeBound()
	if err != nil || !ok {
		return 0, AdoptUnbound, err
	}
	if a, err = t.adoptRunning(pid, fd, class, bound); a == AdoptGone || a == AdoptFailed {
		return 0, a, err
	}
	return bound, a, err
}

// Promote moves pid's followed process to the targets (decision #52) with
// bound, the process's own identity: its exact start (its activation
// record's, or its matching exec's leader_start) or, if it has not run
// yet, its fork bound, the time of its fork record. It is TakeOn without a
// new bound: a new bound is after the start of a process that got pid
// within the same clock tick as the one meant, which same cannot tell
// apart, and would let it pass. No process that started after bound
// passes it, so an old record never moves pid's next process: that one
// refuses the word at its next event, counted (Activations). The pidfd
// only keeps a word from being written for a process that has gone. The
// process activates the word at its next event, with one more activation
// record of the same start, and frees its followed room (userop.c,
// activate.c). The answers are TakeOn's; a full target_map is E2BIG.
func (t *Tracer) Promote(pid uint32, bound uint64, same func() bool) (Adoption, error) {
	fd, a, err := pin(pid, same)
	if fd < 0 {
		return a, err
	}
	defer func() { _ = unix.Close(fd) }()
	return t.adoptRunning(pid, fd, types.ClassTarget, bound)
}

// pin is TakeOn's steps 1 and 2: a pidfd of pid's process, which same
// confirms. fd is -1 if there is none, with AdoptGone (no process, or same
// said no) or AdoptFailed and the error.
func pin(pid uint32, same func() bool) (fd int, a Adoption, err error) {
	fd, err = unix.PidfdOpen(int(pid), 0)
	switch {
	case errors.Is(err, unix.ESRCH):
		return -1, AdoptGone, nil
	case err != nil:
		return -1, AdoptFailed, fmt.Errorf("pidfd of %d: %w", pid, err)
	case !same():
		_ = unix.Close(fd)
		return -1, AdoptGone, nil
	}
	return fd, AdoptWritten, nil
}

// adoptRunning is TakeOn's steps 4 and 5: if the process of pidfd fd still
// runs, pid's word of class becomes UNANN(bound) (Adopt). A refusal for
// want of room or by lost exchanges is an error too (adoptErr).
func (t *Tracer) adoptRunning(pid uint32, fd int, class types.Class, bound uint64) (Adoption, error) {
	switch ended, err := pidfdExited(fd); {
	case err != nil:
		return AdoptFailed, fmt.Errorf("pidfd of %d: %w", pid, err)
	case ended:
		return AdoptGone, nil
	}
	a, err := t.Adopt(pid, class, bound)
	if err != nil {
		return AdoptFailed, err
	}
	return a, adoptErr(pid, class, a)
}

// adoptErr is the error of an adoption the kernel refused for want of room
// or by losing every exchange, nil otherwise.
func adoptErr(pid uint32, class types.Class, a Adoption) error {
	switch {
	case a == AdoptFull && class == types.ClassFollowed:
		return fmt.Errorf("follow %d: %w", pid, ErrFollowedFull)
	case a == AdoptFull:
		return fmt.Errorf("add target %d: %w", pid, syscall.E2BIG)
	case a == AdoptFailed:
		return fmt.Errorf("adopt %d: every exchange of its word lost", pid)
	}
	return nil
}

// pidfdExited says whether the process of pidfd fd has ended: the kernel
// makes it readable once the whole thread group has exited (a zombie
// included), not when only its leader thread has.
func pidfdExited(fd int) (bool, error) {
	for {
		p := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
		n, err := unix.Poll(p, 0)
		if !errors.Is(err, unix.EINTR) {
			return n > 0, err
		}
	}
}

// StartsKnown says whether the kernel reads exact process starts (#47's
// fields are in its BTF). Without them the activation checks no bound, so
// a session takes no running peer or port owner on (decision #51).
func (t *Tracer) StartsKnown() bool { return t.startsKnown }

// StartTarget says whether pid, one of Config.Pids, was taken on at load.
// One that had exited by then, or whose pidfd check failed, was not: it
// left no entry that a later process of its pid could pass.
func (t *Tracer) StartTarget(pid uint32) bool { return t.started[pid] }

// addStartTarget takes the start target pid on before the probes attach,
// so it activates at its first event (decision #51). The pid names the
// process the user means, whatever has it now, so same is always true.
// On a kernel without exact starts it is a bare TRACED word, as before.
func (t *Tracer) addStartTarget(pid uint32) error {
	if !t.startsKnown {
		t.started[pid] = true
		return t.AddTarget(pid)
	}
	_, a, err := t.TakeOn(pid, types.ClassTarget, func() bool { return true })
	if err != nil {
		return err
	}
	if a == AdoptUnbound {
		return fmt.Errorf("take start target %d on: no bound", pid)
	}
	t.started[pid] = a.Taken()
	return nil
}
