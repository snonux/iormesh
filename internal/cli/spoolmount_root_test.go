package cli

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"golang.org/x/sys/unix"

	"git.buetow.org/iormesh/internal/hostlayout"
)

// inMountNS runs the test in a mount namespace of its own, whose mounts the
// host never sees and which are gone with the test's thread.
func inMountNS(t *testing.T) {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("needs root")
	}
	runtime.LockOSThread() // never unlocked: the thread ends with the test
	if err := unix.Unshare(unix.CLONE_FS | unix.CLONE_NEWNS); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mount("", "/", "", unix.MS_REC|unix.MS_PRIVATE, ""); err != nil {
		t.Fatal(err)
	}
}

// spoolMounts counts the mounts at the home's spool/.
func spoolMounts(t *testing.T, h tracerHome) int {
	t.Helper()
	data, err := os.ReadFile("/proc/thread-self/mountinfo")
	if err != nil {
		t.Fatal(err)
	}
	return strings.Count(string(data), " "+h.SpoolRoot()+" ")
}

// TestSpoolMountRoot (decision #79): the first start with a spool mounts one
// tmpfs on the home's spool/, the next ones find it, and uninstall takes it
// away, also while a JVM has a ring open, and never what is mounted there
// by someone else.
func TestSpoolMountRoot(t *testing.T) {
	inMountNS(t)
	h := tracerHome{Home: hostlayout.Home(filepath.Join(t.TempDir(), "mesh")), user: -1}
	for range 3 {
		if err := h.mountSpool(); err != nil {
			t.Fatal(err)
		}
	}
	if n := spoolMounts(t, h); n != 1 {
		t.Fatalf("%d mounts at the spool, want 1", n)
	}
	var fs unix.Statfs_t
	if err := unix.Statfs(h.SpoolRoot(), &fs); err != nil || fs.Type != unix.TMPFS_MAGIC {
		t.Fatalf("spool is on %#x, %v; want a tmpfs", fs.Type, err)
	}
	if want := int64(unix.ST_NOSUID | unix.ST_NODEV | unix.ST_NOEXEC); int64(fs.Flags)&want != want {
		t.Errorf("mount flags %#x, want nosuid,nodev,noexec", fs.Flags)
	}
	if fi, err := os.Stat(h.RunDir()); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("run/: %v, %v; want 0700", fi, err)
	}
	ring, err := os.Create(filepath.Join(h.SpoolRoot(), "ring")) // keeps the mount busy
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ring.Close() }()
	if err := h.unmountSpool(); err != nil || spoolMounts(t, h) != 0 {
		t.Errorf("busy spool: %v, %d mounts left", err, spoolMounts(t, h))
	}
	if err := unix.Mount("someone", h.SpoolRoot(), "tmpfs", 0, ""); err != nil {
		t.Fatal(err)
	}
	if err := h.unmountSpool(); err != nil || spoolMounts(t, h) != 1 {
		t.Errorf("another's mount: %v, %d mounts, want it left", err, spoolMounts(t, h))
	}
	_ = unix.Unmount(h.SpoolRoot(), 0)
}

// TestSpoolMountRaceRoot: two starts at once mount one tmpfs. The second
// runs in threads that share the test's mount namespace.
func TestSpoolMountRaceRoot(t *testing.T) {
	inMountNS(t)
	h := tracerHome{Home: hostlayout.Home(filepath.Join(t.TempDir(), "mesh")), user: -1}
	ns, err := os.Open("/proc/thread-self/ns/mnt")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ns.Close() }()
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			runtime.LockOSThread() // ends with its namespace
			if err := unix.Unshare(unix.CLONE_FS); err != nil {
				t.Error(err)
				return
			}
			if err := unix.Setns(int(ns.Fd()), unix.CLONE_NEWNS); err != nil {
				t.Error(err)
				return
			}
			if err := h.mountSpool(); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if n := spoolMounts(t, h); n != 1 {
		t.Errorf("%d mounts at the spool, want 1", n)
	}
	if err := h.unmountSpool(); err != nil {
		t.Error(err)
	}
}
