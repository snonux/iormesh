package target

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// zombieLeaderEnv makes the test binary a process whose main thread exits
// alone, while others go on until its stdin ends.
const zombieLeaderEnv = "IORMESH_ZOMBIE_LEADER"

// init runs on the main thread for certain. unix.Syscall, not RawSyscall,
// so the runtime knows the thread is in a call and goes on without it.
func init() {
	if os.Getenv(zombieLeaderEnv) == "" {
		return
	}
	runtime.LockOSThread()
	go func() {
		_, _ = io.Copy(io.Discard, os.Stdin)
		os.Exit(0)
	}()
	_, _, _ = unix.Syscall(unix.SYS_EXIT, 0, 0, 0)
}

// TestEnded: only a process that is gone or replaced, or a zombie leader
// that is its group's only thread, has ended: not an exiting one, nor a
// zombie leader with other threads, nor one released while its line was
// made (no thread), nor one whose line cannot be read.
func TestEnded(t *testing.T) {
	f := newFakeProc(t)
	stat := func(pid int, state byte, flags, threads int) {
		f.write(filepath.Join(f.root, strconv.Itoa(pid)), "stat", fmt.Sprintf(
			"%d (a (b) c) %c 1 1 1 0 -1 %d 0 0 0 0 0 0 0 0 20 0 %d 0 500 0 0", pid, state, flags, threads))
	}
	stat(10, 'S', 0, 1)
	stat(11, 'Z', pfExiting, 1)
	stat(12, 'X', pfExiting, 1)
	stat(13, 'R', pfExiting, 1)
	stat(14, 'Z', pfExiting, 2)
	stat(15, 'Z', pfExiting, 0)
	f.write(filepath.Join(f.root, "16"), "stat", "16 (x")
	const start = 500 * 10_000_000
	for _, c := range []struct {
		name  string
		pid   uint32
		start uint64
		want  bool
	}{
		{"running", 10, start, false},
		{"zombie", 11, start, true},
		{"dead", 12, start, true},
		{"exiting", 13, start, false},
		{"zombie leader with another thread", 14, start, false},
		{"released while read", 15, start, false},
		{"unreadable line", 16, start, false},
		{"gone", 17, start, true},
		{"pid reused", 10, start - 10_000_000, true},
	} {
		if got := f.fs().Ended(c.pid, c.start); got != c.want {
			t.Errorf("%s: Ended(%d, %d) = %v, want %v", c.name, c.pid, c.start, got, c.want)
		}
	}
}

// TestEndedZombieLeader: a real process whose main thread has exited
// counts as not alive, but has not ended while another of its threads
// runs. Once that one exits too it has ended, before its parent reaps it
// and after.
func TestEndedZombieLeader(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	cmd.Env = append(os.Environ(), zombieLeaderEnv+"=1")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = stdin.Close(); _ = cmd.Wait() })
	pid, fs := uint32(cmd.Process.Pid), HostProcFS()
	first, err := fs.Stat(pid)
	if err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the main thread's exit", func() bool { return !fs.Alive(pid, first.StartNS) })
	waitUntil(t, "its zombie state", func() bool {
		st, err := fs.Stat(pid)
		return err == nil && st.State == 'Z' && st.Threads > 1
	})
	if fs.Ended(pid, first.StartNS) {
		t.Fatal("a process with a running thread has ended")
	}
	_ = stdin.Close()
	waitUntil(t, "the process's end, unreaped", func() bool { return fs.Ended(pid, first.StartNS) })
	if _, err := fs.Stat(pid); err != nil {
		t.Fatalf("the process was reaped already: %v", err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	if !fs.Ended(pid, first.StartNS) {
		t.Fatal("a reaped process has not ended")
	}
}

// waitUntil waits for cond, at most 10 s.
func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !cond(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("waited in vain for %s", what)
		}
	}
}
