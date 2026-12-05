package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"git.buetow.org/iormesh/internal/claims"
	"git.buetow.org/iormesh/internal/schema"
)

// testFollowLock points a root test's sessions at a lock file of its own
// (decision #55), never the host's /run/iormesh.
func testFollowLock(t *testing.T) {
	t.Helper()
	t.Setenv(claims.TestLockEnv, filepath.Join(t.TempDir(), "follow.lock"))
}

// fakeClaims is a claimer whose answers the test sets. It records whether
// anything was written to log while it was locked.
type fakeClaims struct {
	log      *strings.Builder
	busy     bool
	roundErr error
	verdicts map[uint32][]claims.Verdict
	errs     map[uint32]error
	locked   bool
	at       int
	locks    int
	asked    []uint32
	wrote    bool
	prunes   int
	// targeted says which pids another session targets (Targeted), and
	// targetErr fails every such ask.
	targeted  map[uint32]bool
	targetErr error
}

func (f *fakeClaims) Targeted(pid uint32, _ uint64) (bool, error) {
	return f.targeted[pid], f.targetErr
}

func (f *fakeClaims) TryLock() (bool, error) {
	if f.busy {
		return false, nil
	}
	f.locked, f.at = true, f.log.Len()
	f.locks++
	return true, nil
}

func (f *fakeClaims) Unlock() error {
	if f.log.Len() != f.at {
		f.wrote = true
	}
	f.locked = false
	return nil
}

func (f *fakeClaims) Round() error { return f.roundErr }
func (f *fakeClaims) Prune()       { f.prunes++ }

func (f *fakeClaims) Claimed(pid uint32) (claims.Verdict, error) {
	f.asked = append(f.asked, pid)
	if err := f.errs[pid]; err != nil {
		return claims.Free, err
	}
	v := f.verdicts[pid]
	if len(v) == 0 {
		return claims.Free, nil
	}
	f.verdicts[pid] = v[1:]
	return v[0], nil
}

// newClaimsTest is a followTest whose session asks fc.
func newClaimsTest(t *testing.T) (*followTest, *fakeClaims) {
	t.Helper()
	ft := newFollowTest(t, runConfig{})
	fc := &fakeClaims{log: &ft.log, verdicts: map[uint32][]claims.Verdict{}, errs: map[uint32]error{}}
	ft.s.local.claims = fc
	t.Cleanup(func() {
		if fc.wrote {
			t.Errorf("the session wrote to stderr while it held the lock:\n%s", ft.log.String())
		}
	})
	return ft, fc
}

func (ft *followTest) retry() {
	ft.t.Helper()
	if err := ft.s.retryPeers(); err != nil {
		ft.t.Fatal(err)
	}
	ft.s.flushSeeding()
}

// TestFollowRefusesClaimed: a peer another session traces is not followed,
// and named once; the others of the round are.
func TestFollowRefusesClaimed(t *testing.T) {
	ft, fc := newClaimsTest(t)
	ft.up(20, 21)
	fc.verdicts[20] = []claims.Verdict{claims.Claimed, claims.Claimed}
	ft.reveal(10, 20, 21)
	ft.reveal(10, 20)
	ft.wantAdded(21)
	ft.wantLog(1, "not following pid 20: another iormesh session traces it")
	if fc.locks != 2 || fc.locked {
		t.Errorf("locked %d times, still locked %v; want 2, false", fc.locks, fc.locked)
	}
}

// TestFollowNothingWhenScanFails: a round whose look at the other sessions
// fails takes nobody on, says so once, and leaves the target traced; once
// the look works, the peer waiting is taken on, and that is said once.
func TestFollowNothingWhenScanFails(t *testing.T) {
	ft, fc := newClaimsTest(t)
	ft.up(20, 21)
	fc.roundErr = errors.New("map 7 has no holder")
	ft.reveal(10, 20)
	ft.reveal(10, 21)
	ft.wantAdded()
	ft.wantLog(1, "following no new local peer for now: map 7 has no holder")
	if !ft.s.isTarget(10, ft.start(10)) {
		t.Error("the target is no longer one")
	}
	fc.roundErr = nil
	ft.retry()
	slices.Sort(ft.tr.added) // retryPeers takes the waiting peers in map order
	ft.wantAdded(20, 21)
	ft.wantLog(1, "following local peers again")
	ft.wantLog(1, "following no new local peer")
}

// TestClaimFailureStopsRound: an answer that fails holds back the rest of
// the round, which waits.
func TestClaimFailureStopsRound(t *testing.T) {
	ft, fc := newClaimsTest(t)
	ft.up(20, 21)
	fc.errs[20] = errors.New("no namespace")
	ft.reveal(10, 20, 21)
	ft.wantAdded()
	ft.wantWaiting(2)
	if len(fc.asked) != 1 {
		t.Errorf("asked about %v after a failure; want only the first", fc.asked)
	}
	delete(fc.errs, 20)
	ft.retry()
	// retryPeers takes the waiting peers in map order.
	slices.Sort(ft.tr.added)
	ft.wantAdded(20, 21)
}

// TestClaimPeerGone: a peer that exited before its answer is forgotten
// alone; the round goes on and nothing says that following stopped.
func TestClaimPeerGone(t *testing.T) {
	ft, fc := newClaimsTest(t)
	ft.up(20, 21)
	fc.errs[20] = claims.ErrGone
	ft.reveal(10, 20, 21)
	ft.wantAdded(21)
	ft.wantWaiting(0)
	ft.wantLog(0, "following no new local peer")
}

// TestPruneEveryTick: an idle session, with no peer to take on, still
// prunes its copies of dead sessions' maps on every tick, without the
// lock.
func TestPruneEveryTick(t *testing.T) {
	ft, fc := newClaimsTest(t)
	for range 3 {
		ft.retry()
	}
	if fc.prunes != 3 || fc.locks != 0 {
		t.Errorf("pruned %d times and locked %d times in 3 idle ticks; want 3 and 0", fc.prunes, fc.locks)
	}
}

// TestDrainQuietPrunes: the drain after the targets exited prunes, and
// looks at the hand-over, on its ticks as the loop does (decision #55,
// #58): it may last followedDrainMax, and copies of a dead session's maps
// held that long keep every other session from following.
func TestDrainQuietPrunes(t *testing.T) {
	shortDrain(t, 2*quietFor, quietFor)
	ft, fc := newClaimsTest(t)
	ft.up(20)
	ft.reveal(10, 20)
	ft.live[10] = false
	ft.tr.sendMarks = true
	before := fc.prunes
	if reason, err := drainQuiet(context.Background(), ft.s); reason != schema.EndTargetsExited || err != nil {
		t.Fatalf("drain ended as %q, %v; want %q", reason, err, schema.EndTargetsExited)
	}
	if fc.prunes == before {
		t.Errorf("the drain pruned %d times; want one a tick", fc.prunes-before)
	}
}

// TestDrainStoppedPrunes: the drain after a stop prunes on its ticks too.
// Batches every 100 ms keep its quiet away for about a second.
func TestDrainStoppedPrunes(t *testing.T) {
	ft, fc := newClaimsTest(t)
	go func() {
		for range 10 {
			ft.tr.records <- []any{}
			time.Sleep(100 * time.Millisecond)
		}
	}()
	if err := drainStopped(ft.s); err != nil {
		t.Fatal(err)
	}
	if fc.prunes < 2 {
		t.Errorf("the stop drain pruned %d times in about a second; want one a tick", fc.prunes)
	}
}

// TestClaimBusyWaits: a lock another session holds makes the peers wait,
// and they are taken on once it is free.
func TestClaimBusyWaits(t *testing.T) {
	ft, fc := newClaimsTest(t)
	ft.up(20)
	fc.busy = true
	ft.reveal(10, 20)
	ft.wantAdded()
	ft.wantWaiting(1)
	fc.busy = false
	ft.retry()
	ft.wantAdded(20)
}

// TestClaimParentWaits: a peer whose parent another session traces waits
// a round, then is taken on.
func TestClaimParentWaits(t *testing.T) {
	ft, fc := newClaimsTest(t)
	ft.up(20)
	fc.verdicts[20] = []claims.Verdict{claims.Wait}
	ft.reveal(10, 20)
	ft.wantAdded()
	ft.wantWaiting(1)
	ft.retry()
	ft.wantAdded(20)
}

// TestOpenLockIgnoresStops: a session that follows opens its lock file
// where the test says and ignores the terminal's stop signals from then on
// (decision #55); a lock file it may not trust is an error that the
// session's claimer keeps.
func TestOpenLockIgnoresStops(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(claims.TestLockEnv, filepath.Join(dir, "follow.lock"))
	l, err := openLock()
	if err != nil {
		t.Fatal(err)
	}
	_ = l.Close()
	for _, sig := range []syscall.Signal{syscall.SIGTSTP, syscall.SIGTTIN, syscall.SIGTTOU} {
		if !signal.Ignored(sig) {
			t.Errorf("%v is not ignored", sig)
		}
	}
	if err := os.Chmod(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	c, closeClaims := newClaimer(openLock())
	defer closeClaims()
	if err := c.Round(); !errors.Is(err, claims.ErrCannotLook) {
		t.Errorf("a lock file in a directory anyone can write: %v; want ErrCannotLook", err)
	}
}

// TestClaimsTestEnvGated: the claims' test variables and the confined
// sessions' test setting file are refused under sudo, as the test clock
// skew is, and accepted otherwise.
func TestClaimsTestEnvGated(t *testing.T) {
	for _, name := range []string{claims.TestLockEnv, claims.TestOffEnv, testConfinedFollowEnv} {
		env := func(k string) string {
			if k == name {
				return "1"
			}
			return ""
		}
		if err := refuseTestEnvUnderSudo(env, true); !errors.Is(err, errUsage) || !strings.Contains(err.Error(), name) {
			t.Errorf("%s under sudo: %v; want a usage error naming it", name, err)
		}
		if err := refuseTestEnvUnderSudo(env, false); err != nil {
			t.Errorf("%s without sudo: %v", name, err)
		}
	}
	if err := refuseTestEnvUnderSudo(func(string) string { return "" }, true); err != nil {
		t.Errorf("none set under sudo: %v", err)
	}
}

// TestClaimsTestEnvSaid: a run with a claims test variable says so on
// stderr, loudly, as with the test clock skew; one without says nothing.
func TestClaimsTestEnvSaid(t *testing.T) {
	env := map[string]string{claims.TestLockEnv: "/tmp/x.lock", claims.TestOffEnv: "1"}
	var b strings.Builder
	sayClaimsTestEnv(&b, func(k string) string { return env[k] })
	for _, want := range []string{
		"iormesh: TEST ONLY: the claims' lock file is /tmp/x.lock (" + claims.TestLockEnv + ")\n",
		"iormesh: TEST ONLY: the claims between sessions are off (" + claims.TestOffEnv + ")\n",
	} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("stderr %q; want %q", b.String(), want)
		}
	}
	b.Reset()
	sayClaimsTestEnv(&b, func(string) string { return "" })
	if b.Len() != 0 {
		t.Errorf("stderr %q with no test variable; want nothing", b.String())
	}
}

// TestRunRefusesClaimsTestEnv: runCommand itself refuses the claims' test
// variables when the run came through the sudoers rule, before it traces.
func TestRunRefusesClaimsTestEnv(t *testing.T) {
	old := runGated
	t.Cleanup(func() { runGated = old })
	runGated = func() bool { return true }
	t.Setenv(claims.TestOffEnv, "1")
	err := runCommand([]string{"-pid", strconv.Itoa(os.Getpid()), "-project", "p", "-out", t.TempDir()},
		&bytes.Buffer{})
	if !errors.Is(err, errUsage) || !strings.Contains(err.Error(), claims.TestOffEnv) {
		t.Errorf("runCommand under sudo with %s: %v; want its refusal", claims.TestOffEnv, err)
	}
}

// TestExplicitNeverLocks: a target's fork, which the session takes as a
// target, asks no claim and takes no lock.
func TestExplicitNeverLocks(t *testing.T) {
	ft, fc := newClaimsTest(t)
	ft.up(30)
	ft.handle(forkOf(10, 30))
	if fc.locks != 0 || len(fc.asked) != 0 {
		t.Errorf("locked %d times and asked %v for a target's child", fc.locks, fc.asked)
	}
}
