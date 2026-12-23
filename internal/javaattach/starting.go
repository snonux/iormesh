package javaattach

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"golang.org/x/sys/unix"

	"git.buetow.org/iormesh/internal/target"
)

// A HotSpot JVM installs its SIGQUIT handler long before it can load an
// agent. A SIGQUIT sent in between may be lost: the JVM makes its attach
// socket and then, as the next step of its start, removes it as a stale
// one. It gets no second signal, so Load waits for the threads a JVM starts
// after that step. A JVM that has them may still refuse the load for a
// moment (errTooEarly); then its listener runs, and Load only asks again.

// startedThreads are the comms (cut to the kernel's 15 bytes) of the
// threads a JVM must have before it is signalled: "VM Periodic Task
// Thread" and "Notification Thread". Which one it starts last depends on
// the release: JDK 25 starts the first one early. Every JDK the agent
// supports (17 to 25) has both, whatever the collector, with -Xrs and
// -XX:-UsePerfData too.
var startedThreads = []string{"VM Periodic Tas", "Notification Th"}

// startedAge is how old a JVM's first thread must be for the JVM to count
// as started without its startedThreads: a JVM built differently must not
// be refused for the lack of a name.
const startedAge = 20 * time.Second

// ErrStarting: the JVM is still starting and would not load an agent yet.
// No signal was sent, so it can be tried again.
var ErrStarting = errors.New("the JVM is still starting")

// NotYet reports whether err is a load refused before any SIGQUIT because
// the JVM may still be starting: it can be tried again.
func NotYet(err error) bool {
	return errors.Is(err, ErrNoQuitHandler) || errors.Is(err, ErrStarting)
}

// waitStarted waits until pid's JVM has started, or ctx ends (ErrStarting).
func (a Attacher) waitStarted(ctx context.Context, pid uint32) error {
	tick := time.NewTicker(socketPoll)
	defer tick.Stop()
	for !jvmStarted(a.ProcRoot, pid) {
		select {
		case <-ctx.Done():
			return fmt.Errorf("%w: %w", ErrStarting, ctx.Err())
		case <-tick.C:
		}
	}
	return nil
}

// jvmStarted reports whether pid's JVM has its startedThreads, or is older
// than startedAge by its oldest thread besides the leader. The leader
// itself says nothing: it is as old as the script that exec'd java, while
// an exec ends every other thread. A process whose threads cannot be read
// counts as started, for the checks after this one to judge.
func jvmStarted(root string, pid uint32) bool {
	dir := procPath(root, pid, "task")
	tasks, err := os.ReadDir(dir)
	if err != nil {
		return true
	}
	leader := strconv.FormatUint(uint64(pid), 10)
	now, seen := bootClock(), map[string]bool{}
	for _, t := range tasks {
		if t.Name() == leader {
			continue
		}
		line, err := os.ReadFile(filepath.Join(dir, t.Name(), "stat"))
		if err != nil {
			continue // the thread is gone
		}
		st, err := target.ParseStat(line)
		if err != nil {
			continue
		}
		if now > st.StartNS+uint64(startedAge) {
			return true
		}
		if slices.Contains(startedThreads, st.Comm) {
			seen[st.Comm] = true
		}
	}
	return len(seen) == len(startedThreads)
}

// bootClock reads CLOCK_BOOTTIME in the reader's time namespace, the clock
// a stat line's start time is shown in, 0 when it cannot be read.
func bootClock() uint64 {
	var ts unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_BOOTTIME, &ts); err != nil {
		return 0
	}
	return uint64(ts.Nano())
}
