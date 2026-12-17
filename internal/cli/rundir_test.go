package cli

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"git.buetow.org/iormesh/internal/hostlayout"
)

// TestMountSpoolLocked (decision #79): the mount is made on the home's
// spool/, with run/ made 0700 and held by a lock, which is dropped after.
func TestMountSpoolLocked(t *testing.T) {
	h := tracerHome{Home: hostlayout.Home(filepath.Join(t.TempDir(), "mesh")), user: -1}
	calls := 0
	err := h.mountSpoolWith(func(spool *os.File) error {
		calls++
		if spool.Name() != h.SpoolRoot() {
			t.Errorf("mount on %s, want %s", spool.Name(), h.SpoolRoot())
		}
		if err := tryLock(t, h.RunDir()); !errors.Is(err, unix.EWOULDBLOCK) {
			t.Errorf("run/ is not locked while mounting: %v", err)
		}
		return nil
	})
	if err != nil || calls != 1 {
		t.Fatalf("%d mounts, %v; want 1", calls, err)
	}
	if fi, err := os.Stat(h.RunDir()); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("run/: %v, %v; want 0700", fi, err)
	}
	if err := tryLock(t, h.RunDir()); err != nil {
		t.Errorf("run/ stays locked: %v", err)
	}
}

// tryLock takes and drops the lock on dir, without waiting.
func tryLock(t *testing.T, dir string) error {
	t.Helper()
	d, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	return unix.Flock(int(d.Fd()), unix.LOCK_EX|unix.LOCK_NB)
}

// TestMountSpoolRefuses: nothing is mounted under a run/ that others could
// open and lock, or on a spool/ that is a link or writable by others.
func TestMountSpoolRefuses(t *testing.T) {
	for name, c := range map[string]struct {
		prepare func(h tracerHome) error
		want    string
	}{
		"run open to others": {func(h tracerHome) error { return os.MkdirAll(h.RunDir(), 0o755) }, "want 0700"},
		"run a link":         {func(h tracerHome) error { return os.Symlink(t.TempDir(), h.RunDir()) }, "want a real directory"},
		"spool a link":       {func(h tracerHome) error { return os.Symlink(t.TempDir(), h.SpoolRoot()) }, "spool"},
		"spool writable": {func(h tracerHome) error {
			return errors.Join(os.Mkdir(h.SpoolRoot(), 0o700), os.Chmod(h.SpoolRoot(), 0o777))
		}, "group or other may write"},
	} {
		h := tracerHome{Home: hostlayout.Home(t.TempDir()), user: -1}
		if err := c.prepare(h); err != nil {
			t.Fatal(err)
		}
		err := h.mountSpoolWith(func(*os.File) error { t.Errorf("%s: mounted", name); return nil })
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
}
