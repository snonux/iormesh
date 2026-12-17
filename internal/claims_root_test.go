package internal_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"

	"git.buetow.org/iormesh/internal/claims"
)

// Claims between sessions (decision #55), against the real kernel. Every
// tracer here is a child of the test (claims_child_test.go) that traces
// sleeps of its own; the lock file is in a test directory, never the
// host's /opt/iormesh/run.

// claimsLockDir makes a directory for a test's lock file that every user
// may enter, as /run is, so an unprivileged user's attempts fail
// on the file and the directory's own modes.
func claimsLockDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, d := range []string{filepath.Dir(dir), dir} {
		if err := os.Chmod(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// openTestLock opens the lock file in dir.
func openTestLock(t *testing.T, dir string) (*claims.Lock, string) {
	t.Helper()
	path := filepath.Join(dir, "follow.lock")
	l, err := claims.OpenLock(path, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	return l, path
}

// tracerChild starts a tracer child with lock and follow room, through
// wrap if given; it is stopped at cleanup.
func tracerChild(t *testing.T, lock string, room int, env []string, files []*os.File, wrap ...string) *claimsChild {
	t.Helper()
	env = append(env, claimsLockEnv+"="+lock, claimsFollowEnv+"="+strconv.Itoa(room))
	c, err := startClaimsChild(claimsTracer, env, files, wrap...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.stop)
	return c
}

// newScanner is a Scanner for lock, closed at cleanup.
func newScanner(t *testing.T, lock *claims.Lock) *claims.Scanner {
	t.Helper()
	s, err := claims.NewScanner(lock.ID())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

// verdict is Claimed's answer for pid, failing the test on an error.
func verdict(t *testing.T, s *claims.Scanner, pid uint32) claims.Verdict {
	t.Helper()
	v, err := s.Claimed(pid)
	if err != nil {
		t.Fatalf("Claimed(%d): %v", pid, err)
	}
	return v
}

// ownSleep starts a sleep of the test's own, killed at cleanup.
func ownSleep(t *testing.T) uint32 {
	t.Helper()
	c := exec.Command("sleep", "300")
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Process.Kill(); _ = c.Wait() })
	return uint32(c.Process.Pid)
}

// updateU32 writes value under key in map fd (BPF_MAP_UPDATE_ELEM).
func updateU32(fd int, key uint32, value []byte) error {
	k := make([]byte, 4)
	*(*uint32)(unsafe.Pointer(&k[0])) = key
	attr := struct {
		fd, _      uint32
		key, value uint64
		flags      uint64
	}{fd: uint32(fd), key: uint64(uintptr(unsafe.Pointer(&k[0]))), value: uint64(uintptr(unsafe.Pointer(&value[0])))}
	_, _, errno := unix.Syscall(unix.SYS_BPF, unix.BPF_MAP_UPDATE_ELEM, uintptr(unsafe.Pointer(&attr)),
		unsafe.Sizeof(attr))
	if errno != 0 {
		return errno
	}
	return nil
}

// fdCount is how many descriptors pid has.
func fdCount(t *testing.T, pid int) int {
	t.Helper()
	ents, err := os.ReadDir(fmt.Sprintf("/proc/%d/fd", pid))
	if err != nil {
		t.Fatal(err)
	}
	return len(ents)
}

// TestClaimsSeen: the scanner finds two tracers' maps by id and their
// holders by fdinfo, and answers for their target, a followed process and
// processes they do not trace. A map without BTF named target_map, which
// a tracer holds as an inherited descriptor and which holds a free
// process's pid, claims nothing. It logs what each step costs (spike 1,
// 2 and 4b).
func TestClaimsSeen(t *testing.T) {
	requireRoot(t)
	lock, path := openTestLock(t, claimsLockDir(t))
	free := ownSleep(t)
	forged, err := createHashMap("target_map", 4, 16, 16)
	if err != nil {
		t.Fatal(err)
	}
	if err := updateU32(forged, free, make([]byte, 16)); err != nil {
		t.Fatal(err)
	}
	forgedFile := os.NewFile(uintptr(forged), "forged")
	defer func() { _ = forgedFile.Close() }()
	a := tracerChild(t, path, 16, nil, []*os.File{forgedFile})
	b := tracerChild(t, path, 0, nil, nil)
	s := newScanner(t, lock)
	start := time.Now()
	if err := s.Round(); err != nil {
		t.Fatal(err)
	}
	cold := time.Since(start)
	start = time.Now()
	if err := s.Round(); err != nil {
		t.Fatal(err)
	}
	warm := time.Since(start)
	for _, c := range []struct {
		pid  uint32
		want claims.Verdict
	}{{a.said[0], claims.Claimed}, {a.said[1], claims.Claimed}, {b.said[0], claims.Claimed},
		{b.said[1], claims.Free}, {free, claims.Free}} {
		if got := verdict(t, s, c.pid); got != c.want {
			t.Errorf("pid %d: %v, want %v; %v", c.pid, got, c.want, s)
		}
	}
	logClaimCosts(t, s, a, cold, warm)
}

// logClaimCosts logs what TestClaimsSeen's scanner found and what one
// answer costs.
func logClaimCosts(t *testing.T, s *claims.Scanner, a *claimsChild, cold, warm time.Duration) {
	t.Helper()
	start := time.Now()
	const asks = 100
	for range asks {
		verdict(t, s, a.said[0])
	}
	answer := time.Since(start) / asks
	ids, err := claims.MapIDs()
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		if info, err := claims.ReadInfo(id); err == nil && claims.Signature(info) {
			t.Logf("signature map %d %q, value %d, room %d, BTF %d", id, info.MapName(), info.ValueSize,
				info.MaxEntries, info.BTFID)
		}
	}
	t.Logf("%v", s)
	t.Logf("maps on the host %d; fds of a tracer %d; first round %v, next %v, one answer %v",
		len(ids), fdCount(t, a.cmd.Process.Pid), cold, warm, answer)
}

// TestClaimsKill9: a tracer killed with SIGKILL while it holds the lock
// frees it once it is gone, and its claims go: its map ids leave the host
// once the scanner drops it, and its target is free (spike 3, which ran
// it 20 times; the gate runs it 10 times).
func TestClaimsKill9(t *testing.T) {
	requireRoot(t)
	lock, path := openTestLock(t, claimsLockDir(t))
	s := newScanner(t, lock)
	for i := range 10 {
		a := tracerChild(t, path, 16, []string{claimsFlockEnv + "=1"}, nil)
		if err := s.Round(); err != nil {
			t.Fatal(err)
		}
		if got := verdict(t, s, a.said[0]); got != claims.Claimed {
			t.Fatalf("run %d: target %v before the kill", i, got)
		}
		if ok, err := lock.TryLock(); ok || err != nil {
			t.Fatalf("run %d: TryLock while the child holds it: %v, %v", i, ok, err)
		}
		before, err := claims.MapIDs()
		if err != nil {
			t.Fatal(err)
		}
		killed := time.Now()
		if err := a.cmd.Process.Kill(); err != nil {
			t.Fatal(err)
		}
		_ = a.cmd.Wait()
		reaped := time.Since(killed)
		if ok, err := lock.TryLock(); !ok || err != nil {
			t.Fatalf("run %d: TryLock after the reap: %v, %v", i, ok, err)
		}
		if err := lock.Unlock(); err != nil {
			t.Fatal(err)
		}
		if err := s.Round(); err != nil {
			t.Fatalf("run %d: round after the kill: %v", i, err)
		}
		gone := waitIDsGone(t, before)
		if got := verdict(t, s, a.said[0]); got != claims.Free {
			t.Errorf("run %d: target %v after the kill", i, got)
		}
		for _, pid := range a.said[:2] {
			_ = syscall.Kill(int(pid), syscall.SIGKILL)
		}
		t.Logf("run %d: reaped after %v; %d map ids gone %v after the reap and the round", i, reaped,
			gone.n, gone.after)
	}
}

// idsGone is how many of a dead tracer's map ids left, and when.
type idsGone struct {
	n     int
	after time.Duration
}

// waitIDsGone waits until the ids of before that leave the host, a dead
// tracer's, have stopped leaving for 200 ms, and says how many left and
// when the last did. None leaving within 5 s fails the test.
func waitIDsGone(t *testing.T, before []uint32) idsGone {
	t.Helper()
	start := time.Now()
	var g idsGone
	for {
		now, err := claims.MapIDs()
		if err != nil {
			t.Fatal(err)
		}
		left := 0
		for _, id := range before {
			if !slices.Contains(now, id) {
				left++
			}
		}
		if left > g.n {
			g = idsGone{n: left, after: time.Since(start)}
		}
		switch {
		case g.n > 0 && time.Since(start)-g.after > 200*time.Millisecond:
			return g
		case time.Since(start) > 5*time.Second:
			t.Fatalf("no map id left within 5 s")
		}
		time.Sleep(time.Millisecond)
	}
}

// descendant finds the descendant of pid whose number at depth 1 is n.
func descendant(t *testing.T, pid uint32, n uint32) uint32 {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		queue := []uint32{pid}
		for len(queue) > 0 {
			p := queue[0]
			queue = queue[1:]
			if tg := nsTgids(p); len(tg) > 1 && tg[1] == n {
				return p
			}
			kids, _ := children(int(p))
			queue = append(queue, kids...)
		}
	}
	t.Fatalf("no descendant of %d is %d below", pid, n)
	return 0
}

// nsTgids is pid's NStgid line.
func nsTgids(pid uint32) []uint32 {
	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
	if err != nil {
		return nil
	}
	for line := range strings.SplitSeq(string(raw), "\n") {
		if v, ok := strings.CutPrefix(line, "NStgid:"); ok {
			var out []uint32
			for _, f := range strings.Fields(v) {
				n, _ := strconv.ParseUint(f, 10, 32)
				out = append(out, uint32(n))
			}
			return out
		}
	}
	return nil
}

// TestClaimsPidNS: a tracer in a private PID namespace claims its target,
// its followed process and a target in a namespace below its own, each
// found from the host by its number at the tracer's level. Processes of a
// sibling namespace that have the same numbers there are free (spike 5).
func TestClaimsPidNS(t *testing.T) {
	requireRoot(t)
	lock, path := openTestLock(t, claimsLockDir(t))
	a := tracerChild(t, path, 16, []string{claimsNestedEnv + "=1"}, nil,
		"unshare", "--pid", "--fork", "--mount-proc", "--kill-child")
	sib := exec.Command("unshare", "--pid", "--fork", "--mount-proc", "--kill-child", "sh", "-c",
		"for i in $(seq 60); do sleep 300 & done; wait")
	if err := sib.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sib.Process.Kill(); _ = sib.Wait() })
	s := newScanner(t, lock)
	if err := s.Round(); err != nil {
		t.Fatal(err)
	}
	root := uint32(a.cmd.Process.Pid)
	for i, n := range a.said {
		host := descendant(t, root, n)
		if got := verdict(t, s, host); got != claims.Claimed {
			t.Errorf("%d (pid %d there, host %d): %v, want claimed", i, n, host, got)
		}
	}
	sh := uint32(sib.Process.Pid)
	for _, n := range a.said[:2] {
		host := descendant(t, sh, n)
		if got := verdict(t, s, host); got != claims.Free {
			t.Errorf("sibling's pid %d (host %d): %v, want free", n, host, got)
		}
	}
}

// TestClaimsDomain: a tracer that follows under another lock file, here
// in its own mount namespace with its own tmpfs at the lock's directory,
// makes the round fail; one that follows under the same file, or does not
// follow, does not (spike 6).
func TestClaimsDomain(t *testing.T) {
	requireRoot(t)
	dir := claimsLockDir(t)
	lock, path := openTestLock(t, dir)
	s := newScanner(t, lock)
	tracerChild(t, path, 16, nil, nil)
	tracerChild(t, path, 0, nil, nil)
	if err := s.Round(); err != nil {
		t.Fatalf("same lock: %v", err)
	}
	tracerChild(t, path, 16, nil, nil, "unshare", "--mount", "--propagation", "private", "sh", "-c",
		`mount -t tmpfs -o mode=0755 tmpfs "$0" && exec "$@"`, dir)
	err := s.Round()
	if err == nil || !strings.Contains(err.Error(), "follows without") {
		t.Fatalf("another mount namespace's lock: %v", err)
	}
	t.Log(err)
}

// TestClaimsUnprivileged: an unprivileged user can neither open nor lock
// the lock file, nor make a file beside it (spike 4c). It also logs
// whether this kernel lets such a user make a BPF map at all.
func TestClaimsUnprivileged(t *testing.T) {
	requireRoot(t)
	dir := claimsLockDir(t)
	_, path := openTestLock(t, dir)
	nobody := []string{"setpriv", "--reuid=65534", "--regid=65534", "--clear-groups", "--"}
	for _, argv := range [][]string{
		{"flock", "-n", path, "true"},
		{"touch", filepath.Join(dir, "planted")},
		{"ln", "-s", "/etc/passwd", filepath.Join(dir, "follow.lock.new")},
	} {
		out, err := exec.Command(nobody[0], append(nobody[1:], argv...)...).CombinedOutput()
		if err == nil {
			t.Errorf("nobody could %v:\n%s", argv, out)
		}
		t.Logf("%v: %v: %s", argv, err, strings.TrimSpace(string(out)))
	}
	sysctl, _ := os.ReadFile("/proc/sys/kernel/unprivileged_bpf_disabled")
	t.Logf("kernel.unprivileged_bpf_disabled = %s", strings.TrimSpace(string(sysctl)))
}
