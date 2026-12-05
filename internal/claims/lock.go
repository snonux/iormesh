// Package claims keeps a session that follows local peers off the
// processes another live session on the host traces (decision #55): the
// other sessions' kernel maps are the claims, and one lock file only root
// can open orders the sessions' decisions.
package claims

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"

	"git.buetow.org/iormesh/internal/hostlayout"
)

// DefaultLockPath is the lock file of every following session of a mount
// namespace (decision #55). On a host iormeshctl bootstrap installed,
// systemd-tmpfiles makes it at boot (hostlayout.TmpfilesFile), so no user
// who fills /run can keep it from being made.
const DefaultLockPath = hostlayout.FollowLock

// TestLockEnv names another lock file, for the root tests, which must not
// touch the host's real one. Root alone runs a following session, so only
// root can set it.
const TestLockEnv = "IORMESH_TEST_FOLLOW_LOCK"

// TestOffEnv set turns the claims off in a following session: no lock, no
// look at other sessions. It exists for the control run of the
// integration test of two sessions, which must show that without claims
// both follow one peer. Root alone runs a following session, so only root
// can set it.
const TestOffEnv = "IORMESH_TEST_NO_CLAIMS"

// LockPath is the lock file this process uses: TestLockEnv's, or the
// default.
func LockPath() string {
	if p := os.Getenv(TestLockEnv); p != "" {
		return p
	}
	return DefaultLockPath
}

// FileID names a file by its device and inode, as two sessions' views of
// one lock file are compared (the lock's domain, decision #55).
type FileID struct{ Dev, Ino uint64 }

// Lock is the open lock file. It stays open, close-on-exec, for the
// session's whole life; TryLock and Unlock take and drop the lock on it.
type Lock struct {
	fd int
	id FileID
}

// ErrUnsafe: the lock file or a directory above it is not what decision
// #55 requires, so the session cannot trust what the lock orders.
var ErrUnsafe = errors.New("claims: unsafe lock file")

// OpenLock opens path, the lock file, and makes it if it is missing. owner
// is the uid that must own it and its directory: root, or the test's own
// user in the unit tests. The directory must be owner's and writable by
// no one else; each directory above it must be root's or owner's and,
// unless sticky, writable by no one else; none may be a symlink. The file
// is opened without following a symlink and must be a regular file of
// owner, with no group or other bits and one link. Any other state is
// ErrUnsafe, so a user can neither plant nor replace the file.
func OpenLock(path string, owner uint32) (*Lock, error) {
	path = filepath.Clean(path)
	if !filepath.IsAbs(path) {
		return nil, fmt.Errorf("%w: %s is not absolute", ErrUnsafe, path)
	}
	if err := checkDirs(filepath.Dir(path), owner); err != nil {
		return nil, err
	}
	fd, err := openOrMake(path)
	if err != nil {
		return nil, err
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		_ = unix.Close(fd)
		return nil, fmt.Errorf("claims: %s: %w", path, err)
	}
	if err := checkFile(path, &st, owner); err != nil {
		_ = unix.Close(fd)
		return nil, err
	}
	return &Lock{fd: fd, id: FileID{Dev: st.Dev, Ino: st.Ino}}, nil
}

// openOrMake opens path read-only without following a symlink, or makes it
// 0600 if it does not exist; one made by another process meanwhile is
// opened instead.
func openOrMake(path string) (int, error) {
	const flags = unix.O_RDONLY | unix.O_NOFOLLOW | unix.O_CLOEXEC
	for range 2 {
		fd, err := unix.Open(path, flags, 0)
		if !errors.Is(err, unix.ENOENT) {
			if err != nil {
				return -1, fmt.Errorf("%w: %s: %v", ErrUnsafe, path, err)
			}
			return fd, nil
		}
		fd, err = unix.Open(path, flags|unix.O_CREAT|unix.O_EXCL, 0o600)
		if !errors.Is(err, unix.EEXIST) {
			if err != nil {
				return -1, fmt.Errorf("claims: make %s: %w", path, err)
			}
			return fd, nil
		}
	}
	return -1, fmt.Errorf("claims: %s appears and disappears", path)
}

// checkFile is OpenLock's check of the open file.
func checkFile(path string, st *unix.Stat_t, owner uint32) error {
	switch {
	case st.Mode&unix.S_IFMT != unix.S_IFREG:
		return fmt.Errorf("%w: %s is not a regular file", ErrUnsafe, path)
	case st.Uid != owner:
		return fmt.Errorf("%w: %s belongs to uid %d, not %d", ErrUnsafe, path, st.Uid, owner)
	case st.Mode&0o077 != 0:
		return fmt.Errorf("%w: %s has mode %04o; only its owner may have bits", ErrUnsafe, path, st.Mode&0o7777)
	case st.Nlink != 1:
		return fmt.Errorf("%w: %s has %d links", ErrUnsafe, path, st.Nlink)
	}
	return nil
}

// checkDirs is OpenLock's check of dir, the lock file's directory, and
// every directory above it.
func checkDirs(dir string, owner uint32) error {
	for d := dir; ; d = filepath.Dir(d) {
		var st unix.Stat_t
		if err := unix.Lstat(d, &st); err != nil {
			return fmt.Errorf("%w: %s: %v", ErrUnsafe, d, err)
		}
		if st.Mode&unix.S_IFMT != unix.S_IFDIR {
			return fmt.Errorf("%w: %s is not a directory", ErrUnsafe, d)
		}
		writable := st.Mode&0o022 != 0
		switch {
		case d == dir && (st.Uid != owner || writable):
			return fmt.Errorf("%w: %s must be uid %d's and writable by it alone", ErrUnsafe, d, owner)
		case st.Uid != 0 && st.Uid != owner:
			return fmt.Errorf("%w: %s belongs to uid %d", ErrUnsafe, d, st.Uid)
		case writable && st.Mode&unix.S_ISVTX == 0:
			return fmt.Errorf("%w: %s is writable by others", ErrUnsafe, d)
		}
		if d == "/" {
			return nil
		}
	}
}

// ID is the lock file's device and inode.
func (l *Lock) ID() FileID { return l.id }

// TryLock takes the lock without waiting. false with no error: another
// session holds it.
func (l *Lock) TryLock() (bool, error) {
	for {
		err := unix.Flock(l.fd, unix.LOCK_EX|unix.LOCK_NB)
		switch {
		case err == nil:
			return true, nil
		case errors.Is(err, unix.EWOULDBLOCK):
			return false, nil
		case !errors.Is(err, unix.EINTR):
			return false, fmt.Errorf("claims: lock: %w", err)
		}
	}
}

// Unlock drops the lock.
func (l *Lock) Unlock() error {
	if err := unix.Flock(l.fd, unix.LOCK_UN); err != nil {
		return fmt.Errorf("claims: unlock: %w", err)
	}
	return nil
}

// Close closes the file, which drops the lock too.
func (l *Lock) Close() error { return unix.Close(l.fd) }
