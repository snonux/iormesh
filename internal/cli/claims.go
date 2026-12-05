package cli

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"git.buetow.org/iormesh/internal/claims"
)

// The claims between sessions (decision #55): a session that follows
// takes no peer on that another live session on the host traces. Each
// round's followed take-ons run under a lock only root can open; the other
// sessions' kernel maps say what they trace.

// claimer is what following needs of the claims: the lock, a round's look
// at the other sessions, and the answer for one process.
type claimer interface {
	TryLock() (bool, error)
	Unlock() error
	Round() error
	Claimed(pid uint32) (claims.Verdict, error)
	// Prune closes the copies of dead sessions' maps, without the lock, on
	// every tick (retryPeers): held, they keep those maps alive and every
	// other session from following (decision #55).
	Prune()
	// Targeted says whether another session traces the process pid,
	// started at start (/proc's), as a target: the hand-over request of
	// decision #58 (claims.Scanner.Targeted).
	Targeted(pid uint32, start uint64) (bool, error)
}

// hostClaims is the claimer of a real session: the lock file it opened
// before its tracer, and the scanner.
type hostClaims struct {
	lock *claims.Lock
	scan *claims.Scanner
}

func (h *hostClaims) TryLock() (bool, error) { return h.lock.TryLock() }
func (h *hostClaims) Unlock() error          { return h.lock.Unlock() }
func (h *hostClaims) Round() error           { return h.scan.Round() }
func (h *hostClaims) Prune()                 { h.scan.Prune() }

func (h *hostClaims) Claimed(pid uint32) (claims.Verdict, error) { return h.scan.Claimed(pid) }

func (h *hostClaims) Targeted(pid uint32, start uint64) (bool, error) {
	return h.scan.Targeted(pid, start)
}

// close closes the scanner's maps and the lock file.
func (h *hostClaims) close() error {
	h.scan.Close()
	return h.lock.Close()
}

// failedClaims is the claimer of a session that could not open its lock
// or scanner: every round fails with err, so it follows nothing.
type failedClaims struct{ err error }

func (f failedClaims) TryLock() (bool, error) { return false, f.err }
func (f failedClaims) Unlock() error          { return nil }
func (f failedClaims) Round() error           { return f.err }
func (f failedClaims) Prune()                 {}

func (f failedClaims) Claimed(uint32) (claims.Verdict, error) { return claims.Free, f.err }

func (f failedClaims) Targeted(uint32, uint64) (bool, error) { return false, f.err }

// openLock opens the lock file of a session that follows, before its
// tracer loads (decision #55), and from then on ignores the terminal's
// stop signals, so no terminal stops it while it may hold the lock. The
// default file's directory, /run/iormesh, is made if missing, as a
// confined start makes it (confine.go). An error is kept for the
// scanner's place: the session then follows nothing.
func openLock() (*claims.Lock, error) {
	// SIG_IGN survives exec: every child this process starts from now on
	// inherits the ignored stops. The children it starts today are not
	// interactive, so that is harmless; any future child launch that should
	// stop with the terminal must reset them in the child.
	signal.Ignore(syscall.SIGTSTP, syscall.SIGTTIN, syscall.SIGTTOU)
	path := claims.LockPath()
	if path == claims.DefaultLockPath {
		if err := os.Mkdir(filepath.Dir(path), 0o755); err != nil && !errors.Is(err, os.ErrExist) {
			return nil, fmt.Errorf("%w: %v", claims.ErrCannotLook, err)
		}
	}
	// The owner is root in every session that can load the tracer; the
	// unit tests run as their user.
	l, err := claims.OpenLock(path, uint32(os.Geteuid()))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", claims.ErrCannotLook, err)
	}
	return l, nil
}

// newClaimer makes the claimer of a session with lock, which openLock
// opened, or with its error; close releases what it holds.
func newClaimer(lock *claims.Lock, err error) (c claimer, close func()) {
	if err != nil {
		return failedClaims{err}, func() {}
	}
	scan, err := claims.NewScanner(lock.ID())
	if err != nil {
		_ = lock.Close()
		return failedClaims{err}, func() {}
	}
	h := &hostClaims{lock: lock, scan: scan}
	return h, func() { _ = h.close() }
}

// refuseTestEnvUnderSudo refuses the claims' test variables (another
// lock file, claims off) and the confined sessions' test setting file
// (testConfinedFollowEnv) in a run that came through the sudoers rule
// (gated), as the test clock skew is refused (clockskew.go): a sudoer must
// not choose the lock a root session trusts, turn its claims off, or point
// it at another setting file. A confined session follows only where root's
// setting allows it (decision #59), and then it uses the real lock file.
// Every error wraps errUsage.
func refuseTestEnvUnderSudo(env func(string) string, gated bool) error {
	if !gated {
		return nil
	}
	for _, name := range []string{claims.TestLockEnv, claims.TestOffEnv, testConfinedFollowEnv} {
		if env(name) != "" {
			return fmt.Errorf("%w: %s is test-only and not allowed under sudo", errUsage, name)
		}
	}
	return nil
}

// sayClaimsTestEnv says on w, loudly as for the test clock skew
// (runCommand), which claims test variables are set: a session whose
// claims are off or use another lock file must never pass for a real one.
func sayClaimsTestEnv(w io.Writer, env func(string) string) {
	if p := env(claims.TestLockEnv); p != "" {
		_, _ = fmt.Fprintf(w, "iormesh: TEST ONLY: the claims' lock file is %s (%s)\n", p, claims.TestLockEnv)
	}
	if env(claims.TestOffEnv) != "" {
		_, _ = fmt.Fprintf(w, "iormesh: TEST ONLY: the claims between sessions are off (%s)\n",
			claims.TestOffEnv)
	}
}

// claimRound takes the lock for a round of take-ons of ready and looks at
// the other sessions. ok false: none of ready may be taken on now, and
// each waits for the next try (retryPeers). The lines of the round are
// held back until unlock, so nothing written under the lock can block it.
func (s *session) claimRound(ready []incarnation) (unlock func(), ok bool) {
	l := s.local
	if l.claims == nil {
		return func() {}, true // a unit test's session without claims
	}
	got, err := l.claims.TryLock()
	if err == nil && got {
		if err = l.claims.Round(); err != nil {
			_ = l.claims.Unlock()
		}
	}
	if err != nil || !got {
		for _, p := range ready {
			l.waiting[p]++
		}
		if err != nil {
			s.claimFailed(err)
		}
		return nil, false
	}
	held, log := &bytes.Buffer{}, s.log
	s.log = held
	l.roundFailed = false
	s.claimWorks()
	return func() {
		s.log = log
		if err := l.claims.Unlock(); err != nil {
			s.claimFailed(err)
		}
		_, _ = log.Write(held.Bytes())
	}, true
}

// claimFailed says once that following stopped because the session cannot
// see what the other sessions trace; claimWorks says once that it works
// again.
func (s *session) claimFailed(err error) {
	if s.local.claimsDown {
		return
	}
	s.local.claimsDown = true
	_, _ = fmt.Fprintf(s.log, "iormesh: following no new local peer for now: %v (decision #55)\n", err)
}

func (s *session) claimWorks() {
	if !s.local.claimsDown {
		return
	}
	s.local.claimsDown = false
	_, _ = fmt.Fprintf(s.log, "iormesh: following local peers again: other sessions' claims are readable\n")
}

// heldBack says whether p must not be taken on as followed now (decision
// #55). A process another session traces is held back and forgotten: a
// later connection asks again. One whose parent alone is waits a round.
// One that has exited is forgotten alone: short-lived peers are normal. Any
// other failure holds back the rest of the round too: each waits.
func (s *session) heldBack(p incarnation) bool {
	l := s.local
	if l.claims == nil {
		return false
	}
	if l.roundFailed {
		l.waiting[p]++
		return true
	}
	v, err := l.claims.Claimed(p.pid)
	switch {
	case errors.Is(err, claims.ErrGone):
		l.forget(p) // a short-lived peer: it alone is dropped
	case err != nil:
		l.roundFailed = true
		s.claimFailed(err)
		l.waiting[p]++
	case v == claims.Wait:
		l.waiting[p]++
	case v == claims.Claimed:
		l.name(s, fmt.Sprint("claimed ", p), "not following pid %d: another iormesh session traces it (decision #55)",
			p.pid)
		l.forget(p)
	default:
		return false
	}
	return true
}
