package internal_test

// Root tests of the tracer's own time namespace (decision #68, task su4),
// on the real kernel and without a BPF object: which boottime offset
// internal/boottime learns, and what the readers of a boot-clock value
// outside target.ProcFS make of it. The namespace sides are this test
// binary again (timeNSEnv), started from init below. Listed in
// gatecmd.RootBPFTests; `mage bpfRootTest` runs them.

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"testing"

	"golang.org/x/sys/unix"

	"git.buetow.org/iormesh/internal/agentspool"
	"git.buetow.org/iormesh/internal/boottime"
	"git.buetow.org/iormesh/internal/correlate"
	tspec "git.buetow.org/iormesh/internal/target"
)

// timeNSEnv makes the test binary a namespace side: its value is the
// role. timeNSMonoEnv carries the test's own boot − mono offset to it.
const (
	timeNSEnv     = "IORMESH_TIMENS_ROLE"
	timeNSMonoEnv = "IORMESH_TIMENS_MONO_OFFSET"
)

const timeNSHour = 3600_000_000_000

// init runs a namespace side. In init, not TestMain: unshare(2) changes
// the calling thread's namespaces, /proc/self is the thread group's
// leader, and only during init is the code sure to run on that thread.
func init() {
	role := os.Getenv(timeNSEnv)
	if role == "" {
		return
	}
	if err := timeNSSide(role); err != nil {
		fmt.Fprintln(os.Stderr, "time namespace side "+role+":", err)
		os.Exit(1)
	}
	fmt.Printf("ok: %s, offset %d ns\n", role, boottime.Offset())
	os.Exit(0)
}

// TestTimeNSOwnOffset: the offset is the one of the namespace the
// tracer's clocks are in, also where its timens_offsets file describes
// another, the namespace for its children. That state is what an exec
// after an unshare without a fork leaves on kernels before 6.2 (el9's
// 5.14, by the upstream source); on any kernel it is the state between
// the unshare and an exec, which the sides make themselves.
func TestTimeNSOwnOffset(t *testing.T) {
	requireRoot(t)
	if _, err := os.Stat("/proc/self/ns/time_for_children"); err != nil {
		t.Skip("no time namespaces: ", err)
	}
	t.Run("init clock, children's namespace an hour ahead", func(t *testing.T) {
		timeNSRun(t, "unshared")
	})
	t.Run("forked into a namespace an hour ahead", func(t *testing.T) {
		timeNSRun(t, "forked", "unshare", "--time", "--boottime=3600", "--fork", "--kill-child")
	})
	t.Run("in that namespace, children's two hours ahead", func(t *testing.T) {
		timeNSRun(t, "nested", "unshare", "--time", "--boottime=3600", "--fork", "--kill-child")
	})
}

// timeNSRun runs this binary as the side role, behind the launcher argv.
func timeNSRun(t *testing.T, role string, launcher ...string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	off, err := correlate.MonoOffset()
	if err != nil {
		t.Fatal(err)
	}
	argv := append(launcher, self)
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Env = append(os.Environ(), timeNSEnv+"="+role, timeNSMonoEnv+"="+strconv.FormatInt(off, 10))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v\n%s", role, err, out)
	}
	t.Logf("%s", out)
}

// timeNSSide is one side. unshared: in the init namespace, it unshares
// and gives the children's namespace an hour, which its timens_offsets
// file then shows; its own offset stays 0. forked: unshare(1) forked it
// into a namespace an hour ahead. nested: the same, and it unshares
// again, two hours for its children; its own offset stays the hour,
// which only another process's file shows (unshare(1)'s, its parent).
func timeNSSide(role string) error {
	want := int64(timeNSHour)
	switch role {
	case "unshared":
		want = 0
		if err := unshareTime("boottime 3600 0"); err != nil {
			return err
		}
	case "nested":
		if err := unshareTime("boottime 7200 0"); err != nil {
			return err
		}
	case "forked":
	default:
		return errors.New("unknown role")
	}
	if got, note := boottime.Offset(), boottime.Note(); got != want || note != "" {
		return fmt.Errorf("offset %d ns, note %q; want %d and none", got, note, want)
	}
	return timeNSReaders()
}

// unshareTime gives the calling thread, the process's first, a new time
// namespace for its children with the offsets line.
func unshareTime(line string) error {
	if err := unix.Unshare(unix.CLONE_NEWTIME); err != nil {
		return fmt.Errorf("unshare: %w", err)
	}
	return os.WriteFile("/proc/self/timens_offsets", []byte(line), 0)
}

// timeNSReaders checks the readers of a boot-clock value against each
// other, in whatever namespace the side is: this process's start (raw,
// target.ProcFS.Stat) is before now (raw) and by less than a minute; a
// ring lookup by mapping passes its "is it that process" check for the
// raw start (blocking 1: it ended in ErrGone) and finds no ring, this
// process mapping none; and boot − mono is the offset the test took in
// the init namespace (blocking 3: it was an hour more), within the time
// a suspend during the test is not expected to add.
func timeNSReaders() error {
	pid := uint32(os.Getpid())
	st, err := tspec.HostProcFS().Stat(pid)
	if err != nil {
		return err
	}
	now, err := boottime.Now()
	if err != nil {
		return err
	}
	if st.StartNS == 0 || st.StartNS > now || now-st.StartNS > 60_000_000_000 {
		return fmt.Errorf("own start %d ns, now %d ns: not one clock", st.StartNS, now)
	}
	if _, err := agentspool.FindMapped("/proc", pid, st.StartNS); !errors.Is(err, agentspool.ErrNoMappedRing) {
		return fmt.Errorf("ring lookup: %v, want %v", err, agentspool.ErrNoMappedRing)
	}
	outside, err := strconv.ParseInt(os.Getenv(timeNSMonoEnv), 10, 64)
	if err != nil {
		return err
	}
	here, err := correlate.MonoOffset()
	if err != nil {
		return err
	}
	if d := here - outside; d > 100_000_000 || d < -100_000_000 {
		return fmt.Errorf("boot − mono %d ns here, %d ns in the init namespace", here, outside)
	}
	return nil
}
