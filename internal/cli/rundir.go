package cli

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"golang.org/x/sys/unix"

	"git.buetow.org/iormesh/internal/release"
	"git.buetow.org/iormesh/internal/segment"
)

// The home's run/: root's, 0700, for what users must not be able to lock
// or plant, and the spool's tmpfs mounted under its lock (decision #79).

const (
	// spoolMountSource names the spool's tmpfs in the mount table, by which
	// uninstall knows it.
	spoolMountSource = "iormesh-spool"
	// spoolMountData are its options. 20% of the memory bounds it as /run's
	// own size did.
	spoolMountData = "mode=0755,size=20%"
)

// makeRunDir makes the home (0755, if missing) and its run/. A run/ that
// is there is left as it is: what opens something in it checks it.
func (h tracerHome) makeRunDir() error {
	if err := segment.MakeDirs(string(h.Home)); err != nil {
		return err
	}
	if err := os.Mkdir(h.RunDir(), 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	return nil
}

// openRunDir makes run/ if missing and returns it open: a real directory
// of this user (root's, in production) with no bits for anyone else, so
// nobody else can open it to hold its lock.
func (h tracerHome) openRunDir() (*os.File, error) {
	if err := h.makeRunDir(); err != nil {
		return nil, err
	}
	d, err := openOwnDir(h.RunDir())
	if err != nil {
		return nil, err
	}
	fi, err := d.Stat()
	if err == nil && fi.Mode().Perm()&0o077 != 0 {
		err = fmt.Errorf("%w: %s has mode %v, want 0700", release.ErrUnsafeFile, h.RunDir(), fi.Mode().Perm())
	}
	if err != nil {
		return nil, errors.Join(err, d.Close())
	}
	return d, nil
}

// openOwnDir opens path as a directory of this user that nobody else may
// write, without following a symlink at its last component.
func openOwnDir(path string) (*os.File, error) {
	d, err := os.OpenFile(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, fmt.Errorf("%s: want a real directory: %w", path, err)
	}
	fi, err := d.Stat()
	if err == nil {
		err = release.OwnedBy(os.Geteuid())(path, fi)
	}
	if err != nil {
		return nil, errors.Join(err, d.Close())
	}
	return d, nil
}

// mountSpool makes the home's spool/ a tmpfs of its own, unless it is one
// already. The agents' rings are mapped files: on disk every record would
// cause writeback, which could slow the traced JVMs, and up to 0.5.0 they
// lay in /run, a tmpfs. The check and the mount run under a lock on run/,
// so two starts never stack two mounts. Nothing records the mount: it is
// gone after a boot and the next start with a spool makes it again;
// uninstall unmounts it.
func (h tracerHome) mountSpool() error { return h.mountSpoolWith(mountTmpfs) }

// mountSpoolWith is mountSpool with the mount call, which needs root,
// replaceable by tests.
func (h tracerHome) mountSpoolWith(mount func(spool *os.File) error) error {
	run, err := h.openRunDir()
	if err != nil {
		return err
	}
	defer func() { _ = run.Close() }() // drops the lock
	if err := flockDir(run); err != nil {
		return err
	}
	if err := segment.MakeDirs(h.SpoolRoot()); err != nil {
		return err
	}
	spool, err := openOwnDir(h.SpoolRoot())
	if err != nil {
		return err
	}
	defer func() { _ = spool.Close() }()
	mounted, err := isTmpfsMount(spool, string(h.Home))
	if err != nil || mounted {
		return err
	}
	return mount(spool)
}

// mountTmpfs mounts the spool's tmpfs on the open directory, through the
// descriptor, so what was checked is what is mounted on.
func mountTmpfs(spool *os.File) error {
	target := fmt.Sprintf("/proc/self/fd/%d", spool.Fd())
	if err := unix.Mount(spoolMountSource, target, "tmpfs", unix.MS_NOSUID|unix.MS_NODEV|unix.MS_NOEXEC,
		spoolMountData); err != nil {
		return fmt.Errorf("mount a tmpfs at %s: %w", spool.Name(), err)
	}
	return nil
}

// flockDir takes the exclusive lock on d, waiting for it: its holders only
// check and mount.
func flockDir(d *os.File) error {
	for {
		err := unix.Flock(int(d.Fd()), unix.LOCK_EX)
		if !errors.Is(err, unix.EINTR) {
			if err != nil {
				return fmt.Errorf("lock %s: %w", d.Name(), err)
			}
			return nil
		}
	}
}

// isTmpfsMount reports whether d is the root of a tmpfs mounted on the
// home: a tmpfs, and another file system than the home's own (a home on a
// tmpfs, as a container's may be, does not count).
func isTmpfsMount(d *os.File, homeDir string) (bool, error) {
	var fs unix.Statfs_t
	var st, above unix.Stat_t
	err := errors.Join(unix.Fstatfs(int(d.Fd()), &fs), unix.Fstat(int(d.Fd()), &st), unix.Stat(homeDir, &above))
	if err != nil {
		return false, fmt.Errorf("%s: %w", d.Name(), err)
	}
	return fs.Type == unix.TMPFS_MAGIC && st.Dev != above.Dev, nil
}

// unmountSpool unmounts the tmpfs mountSpool mounted, every layer of it,
// and nothing else that may be mounted there. A mount still in use (a JVM
// keeps its ring mapped after its session) is detached: it goes when the
// last user does.
func (h tracerHome) unmountSpool() error {
	path := h.real().SpoolRoot()
	for range 16 { // more layers than anything stacks
		mounts, err := os.ReadFile("/proc/thread-self/mountinfo")
		if err != nil {
			return err
		}
		if !spoolMounted(string(mounts), path) {
			return nil
		}
		err = unix.Unmount(path, unix.UMOUNT_NOFOLLOW)
		if errors.Is(err, unix.EBUSY) {
			err = unix.Unmount(path, unix.UMOUNT_NOFOLLOW|unix.MNT_DETACH)
		}
		if err != nil {
			return fmt.Errorf("unmount %s: %w", path, err)
		}
	}
	return fmt.Errorf("unmount %s: still mounted", path)
}

// spoolMounted reports whether the last mount at path in mountinfo
// (proc(5)) is mountSpool's, by its type and source. path holds no
// character mountinfo escapes (hostlayout.Parse).
func spoolMounted(mountinfo, path string) bool {
	ours := false
	for line := range strings.Lines(mountinfo) {
		f := strings.Fields(line)
		if sep := slices.Index(f, "-"); sep >= 6 && len(f) > sep+2 && f[4] == path {
			ours = f[sep+1] == "tmpfs" && f[sep+2] == spoolMountSource
		}
	}
	return ours
}
