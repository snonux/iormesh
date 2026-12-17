package internal_test

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"

	ibpf "git.buetow.org/iormesh/internal/bpf"
	"git.buetow.org/iormesh/internal/claims"
)

// The processes of claims_root_test.go (decision #55): the test binary
// re-run with claimsChildEnv set to a role (TestMain).

const (
	claimsChildEnv = "IORMESH_CLAIMS_CHILD"
	// claimsLockEnv is the lock file a tracer child opens and keeps;
	// claimsFlockEnv set makes it take the lock too.
	claimsLockEnv  = "IORMESH_CLAIMS_LOCK"
	claimsFlockEnv = "IORMESH_CLAIMS_FLOCK"
	// claimsFollowEnv is the tracer child's follow_map room, 0 if unset.
	claimsFollowEnv = "IORMESH_CLAIMS_FOLLOW"
	// claimsNestedEnv set makes the tracer child also start a sleep in a
	// PID namespace below its own and take it on as a target.
	claimsNestedEnv = "IORMESH_CLAIMS_NESTED"

	claimsTracer = "tracer"
)

// claimsChildMain runs role and turns its verdict into an exit status.
func claimsChildMain(role string) int {
	var err error
	switch role {
	case claimsTracer:
		err = claimsTracerMain()
	default:
		err = errors.New("unknown role")
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "claims child %s: %v\n", role, err)
		return 1
	}
	return 0
}

// claimsTracerMain opens the lock file, starts two sleeps, traces the
// first as a target and, with room, follows the second, says "ready" and
// waits for its stdin to close. The sleeps are its children: in a private
// PID namespace they are numbered there.
func claimsTracerMain() error {
	lock, err := claims.OpenLock(os.Getenv(claimsLockEnv), 0, nil)
	if err != nil {
		return err
	}
	if os.Getenv(claimsFlockEnv) != "" {
		if ok, err := lock.TryLock(); !ok || err != nil {
			return fmt.Errorf("lock: %v, %v", ok, err)
		}
	}
	room, _ := strconv.Atoi(os.Getenv(claimsFollowEnv))
	target, followed := exec.Command("sleep", "300"), exec.Command("sleep", "300")
	for _, c := range []*exec.Cmd{target, followed} {
		if err := c.Start(); err != nil {
			return err
		}
		defer func() { _ = c.Process.Kill(); _ = c.Wait() }()
	}
	tr, err := ibpf.Open(ibpf.Config{Pids: []uint32{uint32(target.Process.Pid)}, Followed: uint32(room)})
	if err != nil {
		return err
	}
	defer func() { _ = tr.Close() }()
	go func() {
		for b := range tr.Records() {
			tr.Release(b)
		}
	}()
	if room > 0 {
		if added, err := tr.AddFollowed(uint32(followed.Process.Pid)); !added || err != nil {
			return fmt.Errorf("follow: %v, %v", added, err)
		}
	}
	nested := uint32(0)
	if os.Getenv(claimsNestedEnv) != "" {
		var stop func()
		if nested, stop, err = nestedTarget(tr); err != nil {
			return err
		}
		defer stop()
	}
	fmt.Println("ready", target.Process.Pid, followed.Process.Pid, nested)
	_, err = io.Copy(io.Discard, os.Stdin)
	return err
}

// nestedTarget starts a sleep in a PID namespace below the child's own and
// makes it a target, by its number here.
func nestedTarget(tr *ibpf.Tracer) (uint32, func(), error) {
	c := exec.Command("unshare", "--pid", "--fork", "--kill-child", "sleep", "300")
	if err := c.Start(); err != nil {
		return 0, nil, err
	}
	stop := func() { _ = c.Process.Kill(); _ = c.Wait() }
	pid, err := childPid(c.Process.Pid)
	if err == nil {
		err = tr.AddTarget(pid)
	}
	if err != nil {
		stop()
		return 0, nil, err
	}
	return pid, stop, nil
}

// createHashMap makes a BPF hash map without BTF, the kind an
// unprivileged user could make where unprivileged BPF is allowed.
func createHashMap(name string, key, value, entries uint32) (int, error) {
	attr := struct {
		mapType, keySize, valueSize, maxEntries, flags, innerFD, numa uint32
		name                                                          [16]byte
		ifindex, btfFD, btfKey, btfValue, btfVmlinux                  uint32
	}{mapType: 1, keySize: key, valueSize: value, maxEntries: entries}
	copy(attr.name[:], name)
	r, _, errno := unix.Syscall(unix.SYS_BPF, unix.BPF_MAP_CREATE, uintptr(unsafe.Pointer(&attr)),
		unsafe.Sizeof(attr))
	if errno != 0 {
		return -1, errno
	}
	return int(r), nil
}

// claimsChild is a running child of a role. said is what followed its
// "ready": a tracer child's target, followed and nested sleeps, numbered
// in its own PID namespace.
type claimsChild struct {
	cmd   *exec.Cmd
	stdin io.WriteCloser
	said  []uint32
}

// startClaimsChild starts the test binary as role, through wrap (e.g.
// unshare) if given, with env added and files as its fds from 3 on, and
// waits for its "ready".
func startClaimsChild(role string, env []string, files []*os.File, wrap ...string) (*claimsChild, error) {
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	argv := append(append([]string(nil), wrap...), self, "-test.run=^$")
	c := exec.Command(argv[0], argv[1:]...)
	c.Env = append(append(os.Environ(), claimsChildEnv+"="+role), env...)
	c.Stderr = os.Stderr
	c.ExtraFiles = files
	in, err := c.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := c.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := c.Start(); err != nil {
		return nil, err
	}
	ch := &claimsChild{cmd: c, stdin: in}
	ready := make(chan error, 1)
	go func() {
		line, err := bufio.NewReader(out).ReadString('\n')
		f := strings.Fields(line)
		if err == nil && (len(f) == 0 || f[0] != "ready") {
			err = fmt.Errorf("child said %q", line)
		}
		for i := 1; err == nil && i < len(f); i++ {
			var n uint64
			n, err = strconv.ParseUint(f[i], 10, 32)
			ch.said = append(ch.said, uint32(n))
		}
		ready <- err
		_, _ = io.Copy(io.Discard, out)
	}()
	select {
	case err = <-ready:
	case <-time.After(60 * time.Second):
		err = errors.New("no ready from the child")
	}
	if err != nil {
		ch.stop()
		return nil, err
	}
	return ch, nil
}

// stop ends the child and waits for it.
func (c *claimsChild) stop() {
	_ = c.stdin.Close()
	done := make(chan struct{})
	go func() { _ = c.cmd.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		_ = c.cmd.Process.Kill()
		<-done
	}
}

// children lists pid's children, those of every thread: a Go process
// forks from whichever thread runs the goroutine.
func children(pid int) ([]uint32, error) {
	tasks, err := os.ReadDir(fmt.Sprintf("/proc/%d/task", pid))
	if err != nil {
		return nil, err
	}
	var out []uint32
	for _, task := range tasks {
		raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/task/%s/children", pid, task.Name()))
		if err != nil {
			continue // the thread has exited
		}
		for _, f := range strings.Fields(string(raw)) {
			n, err := strconv.ParseUint(f, 10, 32)
			if err != nil {
				return nil, err
			}
			out = append(out, uint32(n))
		}
	}
	return out, nil
}
