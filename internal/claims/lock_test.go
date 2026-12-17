package claims

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

// me is the test's own uid, the owner its lock files must have.
func me() uint32 { return uint32(os.Geteuid()) }

// TestOpenLockMakesAndReopens: a missing lock file is made 0600; opened
// again, it is the same file.
func TestOpenLockMakesAndReopens(t *testing.T) {
	path := filepath.Join(t.TempDir(), "follow.lock")
	a, err := OpenLock(path, me(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = a.Close() }()
	st, err := os.Stat(path)
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("made %v, %v; want mode 0600", st.Mode(), err)
	}
	b, err := OpenLock(path, me(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = b.Close() }()
	if a.ID() != b.ID() {
		t.Errorf("reopened %v, made %v", b.ID(), a.ID())
	}
	flags, err := unix.FcntlInt(uintptr(a.fd), unix.F_GETFD, 0)
	if err != nil || flags&unix.FD_CLOEXEC == 0 {
		t.Errorf("descriptor flags %#x, %v; want close-on-exec", flags, err)
	}
}

// unsafeLocks are TestOpenLockRefuses' cases: each sets dir and path up
// and returns the owner to ask for.
func unsafeLocks() map[string]func(t *testing.T, dir, path string) uint32 {
	return map[string]func(t *testing.T, dir, path string) uint32{
		"symlink": func(t *testing.T, dir, path string) uint32 {
			target := filepath.Join(dir, "target")
			mustWrite(t, target, 0o600)
			mustDo(t, os.Symlink(target, path))
			return me()
		},
		"group bits": func(t *testing.T, _, path string) uint32 {
			mustWrite(t, path, 0o600)
			mustDo(t, os.Chmod(path, 0o640))
			return me()
		},
		"two links": func(t *testing.T, dir, path string) uint32 {
			mustWrite(t, path, 0o600)
			mustDo(t, os.Link(path, filepath.Join(dir, "other")))
			return me()
		},
		"not a file": func(t *testing.T, _, path string) uint32 {
			mustDo(t, os.Mkdir(path, 0o700))
			return me()
		},
		"other owner": func(t *testing.T, _, path string) uint32 {
			mustWrite(t, path, 0o600)
			return me() + 1
		},
		"writable directory": func(t *testing.T, dir, _ string) uint32 {
			mustDo(t, os.Chmod(dir, 0o770))
			return me()
		},
		"symlinked directory": func(t *testing.T, dir, _ string) uint32 {
			real := filepath.Join(dir, "real")
			mustDo(t, os.Mkdir(real, 0o700))
			mustDo(t, os.Symlink(real, filepath.Join(dir, "link")))
			return me()
		},
	}
}

// TestOpenLockRefuses: anything a user other than the owner could have
// planted or could change is ErrUnsafe, and nothing is made.
func TestOpenLockRefuses(t *testing.T) {
	for name, setup := range unsafeLocks() {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "follow.lock")
			owner := setup(t, dir, path)
			if name == "symlinked directory" {
				path = filepath.Join(dir, "link", "follow.lock")
			}
			l, err := OpenLock(path, owner, nil)
			if !errors.Is(err, ErrUnsafe) {
				if l != nil {
					_ = l.Close()
				}
				t.Fatalf("OpenLock: %v; want ErrUnsafe", err)
			}
			if name == "writable directory" || name == "symlinked directory" {
				if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("a lock file was made: %v", err)
				}
			}
		})
	}
	if _, err := OpenLock("relative/follow.lock", me(), nil); !errors.Is(err, ErrUnsafe) {
		t.Errorf("relative path: %v; want ErrUnsafe", err)
	}
}

func mustWrite(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	mustDo(t, os.WriteFile(path, nil, mode))
}

func mustDo(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// TestTryLockBusy: one holder at a time, without waiting; the lock goes
// with the holder's descriptor.
func TestTryLockBusy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "follow.lock")
	a, err := OpenLock(path, me(), nil)
	mustDo(t, err)
	b, err := OpenLock(path, me(), nil)
	mustDo(t, err)
	defer func() { _ = b.Close() }()
	if ok, err := a.TryLock(); !ok || err != nil {
		t.Fatalf("first: %v, %v", ok, err)
	}
	if ok, err := b.TryLock(); ok || err != nil {
		t.Fatalf("second while the first holds it: %v, %v", ok, err)
	}
	mustDo(t, a.Unlock())
	if ok, err := b.TryLock(); !ok || err != nil {
		t.Fatalf("second after the unlock: %v, %v", ok, err)
	}
	mustDo(t, b.Unlock())
	if ok, err := a.TryLock(); !ok || err != nil {
		t.Fatalf("first again: %v, %v", ok, err)
	}
	mustDo(t, a.Close())
	if ok, err := b.TryLock(); !ok || err != nil {
		t.Fatalf("second after the holder closed: %v, %v", ok, err)
	}
}
