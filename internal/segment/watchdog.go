package segment

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// Watchdog defaults (decision #17: both a percentage and a free-bytes
// floor). MaxUsedPercentCeiling is the hard stop no flag lifts (decision
// #85): no iormesh process writes trace data to a partition this full, and
// a Watchdog without a limit of its own, or with a higher one, has it. The
// floor is four
// segments at the size cap (decision #16's 64 MB): on a large partition
// 5% is plenty, but on a small one 5% may be less than the last
// segment, the end event and the collector's next run need.
const (
	MaxUsedPercentCeiling = 95
	DefaultMaxUsedPercent = MaxUsedPercentCeiling
	DefaultMinFreeBytes   = 4 * DefaultMaxBytes
)

// ErrDiskLimit is what Check (and so Writer.Tick and New) returns, wrapped
// with the numbers, when the trace directory's partition is over a limit.
// The tracer ends the trace with end reason disk_limit on it.
var ErrDiskLimit = errors.New("disk limit reached")

// Usage is a partition's space as an unprivileged writer sees it, the
// view df prints: root's reserved blocks count as neither used nor
// available, so the tracer (root) stops before eating them.
type Usage struct {
	Used  uint64 // bytes in use
	Avail uint64 // bytes available to unprivileged users
}

// Watchdog bounds tracing by disk (docs/milestones.md M4 "Disk watchdog"): it
// reports ErrDiskLimit when the partition holding Dir is MaxUsedPercent
// used or more, or has less than MinFreeBytes available. MaxUsedPercent
// can only lower the ceiling (MaxUsedPercentCeiling): 0, or anything above
// it, is the ceiling itself. MinFreeBytes 0 is off.
type Watchdog struct {
	Dir            string
	MaxUsedPercent float64
	MinFreeBytes   uint64
	// MaxDirBytes caps the bytes under Dir itself, 0 for off. A pod's
	// emptyDir lives on the node's partition, so statfs sees the node's
	// space and not the volume's sizeLimit, past which the kubelet evicts
	// the whole pod — the app with it. Set below that limit, the tracer
	// ends its trace first (M7, task vb4).
	MaxDirBytes uint64
	// Statfs reads the partition; nil is the real statfs(2). Tests fake it
	// to trip the limit without filling a disk.
	Statfs func(dir string) (Usage, error)
	// DirSize sums Dir's regular files; nil is DirBytes. Tests fake it
	// like Statfs.
	DirSize func(dir string) (uint64, error)
}

// Check statfs's the trace directory and compares it with the limits.
func (w Watchdog) Check() error {
	statfs := w.Statfs
	if statfs == nil {
		statfs = Statfs
	}
	u, err := statfs(w.Dir)
	if err != nil {
		return fmt.Errorf("disk watchdog: %w", err)
	}
	if pct, limit := u.UsedPercent(), w.percentLimit(); pct >= limit {
		return fmt.Errorf("%w: the drive of %s is %.1f%% used (limit %g%%)", ErrDiskLimit, w.Dir, pct, limit)
	}
	if w.MinFreeBytes > 0 && u.Avail < w.MinFreeBytes {
		return fmt.Errorf("%w: %s has %d bytes free (floor %d)", ErrDiskLimit, w.Dir, u.Avail,
			w.MinFreeBytes)
	}
	return w.checkDirBytes()
}

// percentLimit is MaxUsedPercent held to the ceiling. Written as the
// accepted range, so a NaN is the ceiling too, never "no limit".
func (w Watchdog) percentLimit() float64 {
	if w.MaxUsedPercent > 0 && w.MaxUsedPercent < MaxUsedPercentCeiling {
		return w.MaxUsedPercent
	}
	return MaxUsedPercentCeiling
}

// checkDirBytes applies MaxDirBytes. The sum is a walk of the trace dir,
// a few hundred files at most between collections, at the watchdog's
// pace (every few seconds and before each rotation).
func (w Watchdog) checkDirBytes() error {
	if w.MaxDirBytes == 0 {
		return nil
	}
	size := w.DirSize
	if size == nil {
		size = DirBytes
	}
	n, err := size(w.Dir)
	if err != nil {
		return fmt.Errorf("disk watchdog: %w", err)
	}
	if n >= w.MaxDirBytes {
		return fmt.Errorf("%w: %s holds %d bytes (cap %d)", ErrDiskLimit, w.Dir, n, w.MaxDirBytes)
	}
	return nil
}

// DirBytes is the real Watchdog.DirSize: the sizes of the regular files
// under dir, symlinks not followed. A file removed during the walk (a
// collector deleting what it fetched) is skipped, not an error.
func DirBytes(dir string) (uint64, error) {
	var n uint64
	err := filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		fi, err := d.Info()
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		n += uint64(fi.Size())
		return nil
	})
	return n, err
}

// UsedPercent is used / (used + available), df's "Use%"; an empty or
// zero-sized filesystem is 0% used.
func (u Usage) UsedPercent() float64 {
	total := u.Used + u.Avail
	if total == 0 {
		return 0
	}
	return float64(u.Used) * 100 / float64(total)
}

// Statfs is the real partition reader for Watchdog.Statfs.
func Statfs(dir string) (Usage, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(dir, &st); err != nil {
		return Usage{}, fmt.Errorf("statfs %s: %w", dir, err)
	}
	bs := uint64(st.Bsize)
	return Usage{Used: (st.Blocks - st.Bfree) * bs, Avail: st.Bavail * bs}, nil
}

// ExistingDir is dir, or its nearest parent that exists: where a Watchdog
// looks for a directory yet to be created, which will be on that drive.
func ExistingDir(dir string) (string, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	for {
		_, err := os.Stat(dir)
		parent := filepath.Dir(dir)
		if err == nil || !errors.Is(err, fs.ErrNotExist) || parent == dir {
			return dir, err
		}
		dir = parent
	}
}
