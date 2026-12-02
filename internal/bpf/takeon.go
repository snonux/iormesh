package bpf

import (
	"errors"
	"fmt"
	"syscall"

	"golang.org/x/sys/unix"

	"iormesh/internal/types"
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
	fd, err := unix.PidfdOpen(int(pid), 0)
	if errors.Is(err, unix.ESRCH) {
		return 0, AdoptGone, nil
	}
	if err != nil {
		return 0, AdoptFailed, fmt.Errorf("pidfd of %d: %w", pid, err)
	}
	defer func() { _ = unix.Close(fd) }()
	if !same() {
		return 0, AdoptGone, nil
	}
	bound, ok, err := t.TakeBound()
	if err != nil || !ok {
		return 0, AdoptUnbound, err
	}
	switch ended, err := pidfdExited(fd); {
	case err != nil:
		return 0, AdoptFailed, fmt.Errorf("pidfd of %d: %w", pid, err)
	case ended:
		return 0, AdoptGone, nil
	}
	if a, err = t.Adopt(pid, class, bound); err != nil {
		return 0, AdoptFailed, err
	}
	return bound, a, adoptErr(pid, class, a)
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
