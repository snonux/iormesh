package main

// The lost-fork roles (decision #57's end-to-end test, task pq4): a traced
// process forks a child and exits at once. The session runs with the
// test-only IORMESH_TEST_LOSE_FORKS, so the child's fork record is lost, as
// a full ring would lose it. lost-fork's child then makes no syscall a
// default family traces: it waits in ppoll (the poll family is not on by
// default) until the test kills it, so only the session's end check can
// find it. lost-fork-brief's child exits at once.

import (
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// lostFork forks the child (quietChild), says "forked pid=N" and returns,
// which ends the process.
func lostFork(brief bool) error {
	child, err := quietChild(brief)
	if err != nil {
		return err
	}
	return fact("forked", "pid", child)
}

// quietChild forks a child with clone3 that waits in ppoll for good, or
// exits at once if brief. Like spawnAt's child, it makes nothing but
// RawSyscalls: only the calling thread survives the fork. No parent-death
// signal: the child outlives its parent, as the test needs. CLONE_CLEAR_SIGHAND
// keeps Go's handlers out of it, so the test's SIGKILL, or any other
// signal, takes the default action. The waiting child first closes every
// fd with close_range, which no default family traces either: it must not
// hold its parent's stdout, which the harness reads until it closes.
func quietChild(brief bool) (int, error) {
	syscall.ForkLock.Lock()
	args := cloneArgs{flags: unix.CLONE_CLEAR_SIGHAND, exitSignal: uint64(syscall.SIGCHLD)}
	r1, _, errno := syscall.RawSyscall(unix.SYS_CLONE3, uintptr(unsafe.Pointer(&args)), unsafe.Sizeof(args), 0)
	if errno == 0 && r1 == 0 {
		if brief {
			_, _, _ = syscall.RawSyscall(syscall.SYS_EXIT_GROUP, 0, 0, 0)
		}
		_, _, _ = syscall.RawSyscall(unix.SYS_CLOSE_RANGE, 0, ^uintptr(0)>>32, 0)
		for {
			_, _, _ = syscall.RawSyscall6(unix.SYS_PPOLL, 0, 0, 0, 0, 0, 0)
		}
	}
	syscall.ForkLock.Unlock()
	runtime.KeepAlive(&args)
	if errno != 0 {
		return 0, errno
	}
	return int(r1), nil
}
