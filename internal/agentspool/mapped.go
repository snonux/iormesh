package agentspool

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"

	"git.buetow.org/iormesh/internal/boottime"
)

// A JVM's ring outside the session's spools (decision #58, task rq4). The
// agent keeps the spool of its first load, so a JVM that got it from
// another session — one that followed it, an ended or killed one, another
// project's — or from a -javaagent with another spool= writes its ring
// where this session never scans. The agent closes the ring's file after
// mapping it, so the JVM holds the ring only as a shared mapping, which
// /proc/<pid>/maps lists and /proc/<pid>/map_files opens as the very file
// mapped: no path is resolved, in the tracer's mount namespace or the
// JVM's, and a JVM cannot make another process map a file. That is the
// proof the ring is the JVM's; the spool's own checks follow.

var (
	// ErrNoMappedRing: the process maps no file named as its ring (no
	// agent yet, or one that gave up). Retry later, or never.
	ErrNoMappedRing = errors.New("agentspool: the process maps no ring")
	// ErrGone: the process is gone, or its pid is another process's now.
	ErrGone = errors.New("agentspool: the process is gone")
	// ErrOtherPIDNamespace: the process sees another pid than the
	// tracer's for it. The join keys rings by the tracer's pid and the
	// ring's header holds the JVM's own, so such a process is not looked
	// up (decision #58), as staging refuses it; never retried.
	ErrOtherPIDNamespace = errors.New("agentspool: the process is in another PID namespace")
)

// monoToBoot is boot − mono now, ns: the header's creation stamp is on
// CLOCK_MONOTONIC, a process's start on the boot clock. A variable so
// tests choose it.
var monoToBoot = bootMinusMono

// bootMinusMono reads the two clocks, 0 if one fails: the boot clock raw
// (boottime.Now), as the start it is compared with is (FindMapped), and
// the tracer's own CLOCK_MONOTONIC, which is the JVM's (the header's
// stamp) only while the two have one monotonic offset: the same time
// namespace, or none (decision #68's limit).
func bootMinusMono() int64 {
	var m unix.Timespec
	b, err := boottime.Now()
	if err != nil || unix.ClockGettime(unix.CLOCK_MONOTONIC, &m) != nil {
		return 0
	}
	return int64(b) - m.Nano()
}

// procDirUID is the owner of an open /proc/<pid> directory: the process's
// effective uid (procOwner reads the same by path). A variable so tests
// need no other user's process.
var procDirUID = func(dfd int) (uint32, error) {
	var st unix.Stat_t
	err := unix.Fstat(dfd, &st)
	return st.Uid, err
}

// FindMapped opens the ring process pid maps, under procRoot ("/proc", or
// a fake tree in tests), and checks it as Dir checks a spool's ring,
// without taking it (Take). start is the process's start as the session
// knows it: field 22 in ns on the kernel's raw boot clock, as
// target.ProcFS.Stat returns it (the pid's incarnation; in a time
// namespace with a boottime offset /proc shows it shifted, and statStart
// converts it back, task su4): the process must be that
// one before the mappings are read and after the ring is opened, through
// one descriptor of its /proc directory, which keeps naming that process
// even if the pid is reused. Candidates are shared read-write mappings at
// offset 0 named <pid>.ring or <pid>.<hex>.ring (deleted or not) with the
// pid the JVM sees, which must be the tracer's own number for it (the
// join keys rings by pid; another PID namespace is refused with
// ErrOtherPIDNamespace, as staging refuses it). A ring whose header is
// not written yet is ErrNotReady, as in a spool. Exactly one may pass:
// two make an error (ErrNotRing). The
// ring is never removed by this session (Remove does nothing): its spool
// is another's, whose scan removes it once its JVM is gone.
func FindMapped(procRoot string, pid uint32, start uint64) (*Ring, error) {
	dir := filepath.Join(procRoot, strconv.FormatUint(uint64(pid), 10))
	dfd, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("pid %d: %w", pid, ErrGone)
	}
	defer func() { _ = unix.Close(dfd) }()
	p, err := readMappedProc(dfd, pid, start)
	if err != nil {
		return nil, err
	}
	maps, err := readAt(dfd, "maps")
	if err != nil {
		return nil, fmt.Errorf("pid %d: maps: %w", pid, ErrGone)
	}
	cands := ringMappings(maps, p.nsPID)
	if len(cands) == 0 {
		return nil, fmt.Errorf("pid %d: %w", pid, ErrNoMappedRing)
	}
	r, err := openOneMapped(dfd, p, cands)
	if err != nil {
		return nil, err
	}
	if _, err := readMappedProc(dfd, pid, start); err != nil {
		return nil, errors.Join(err, r.Close())
	}
	return r, nil
}

// mappedProc is what FindMapped checks a ring against.
type mappedProc struct {
	pid, nsPID uint32 // the tracer's number for it, and its own
	uid        uint32 // effective uid: the owner of /proc/<pid>
	start      uint64 // /proc's start, ns on the raw boot clock
}

// readMappedProc reads the process behind dfd and checks it is the
// incarnation start in the tracer's PID namespace.
func readMappedProc(dfd int, pid uint32, start uint64) (mappedProc, error) {
	p := mappedProc{pid: pid, start: start}
	stat, err := readAt(dfd, "stat")
	if err != nil {
		return p, fmt.Errorf("pid %d: %w", pid, ErrGone)
	}
	if got, ok := statStart(stat); !ok || got != start || start == 0 {
		return p, fmt.Errorf("pid %d: not the process traced: %w", pid, ErrGone)
	}
	if p.uid, err = procDirUID(dfd); err != nil {
		return p, fmt.Errorf("pid %d: %w", pid, ErrGone)
	}
	status, err := readAt(dfd, "status")
	if err != nil {
		return p, fmt.Errorf("pid %d: %w", pid, ErrGone)
	}
	ns, ok := innermostPID(status)
	if !ok || ns != pid {
		return p, fmt.Errorf("pid %d: in another PID namespace (pid %d there): %w", pid, ns, ErrOtherPIDNamespace)
	}
	p.nsPID = ns
	return p, nil
}

// readAt reads the file name of the directory dfd.
func readAt(dfd int, name string) ([]byte, error) {
	fd, err := unix.Openat(dfd, name, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), name)
	defer func() { _ = f.Close() }()
	var b bytes.Buffer
	_, err = b.ReadFrom(f)
	return b.Bytes(), err
}

// statStart is field 22 of a stat line, starttime, in ns (USER_HZ 100)
// on the kernel's raw boot clock, as target.ProcFS.Stat returns it: the
// reader's time namespace offset is taken out (boottime.Raw). Fields are
// counted after the last ')'.
func statStart(line []byte) (uint64, bool) {
	i := bytes.LastIndexByte(line, ')')
	if i < 0 {
		return 0, false
	}
	f := strings.Fields(string(line[i+1:]))
	if len(f) < 20 {
		return 0, false
	}
	ticks, err := strconv.ParseUint(f[19], 10, 64)
	return boottime.Raw(ticks * 10_000_000), err == nil
}

// innermostPID is the last number of a status file's NSpid line: the pid
// as the process itself sees it.
func innermostPID(status []byte) (uint32, bool) {
	sc := bufio.NewScanner(bytes.NewReader(status))
	for sc.Scan() {
		rest, ok := strings.CutPrefix(sc.Text(), "NSpid:")
		if !ok {
			continue
		}
		f := strings.Fields(rest)
		if len(f) == 0 {
			return 0, false
		}
		n, err := strconv.ParseUint(f[len(f)-1], 10, 32)
		return uint32(n), err == nil
	}
	return 0, false
}

// ringMappings returns the map_files names (start-end, hex) of the
// mappings in a maps listing that may be pid's ring: shared, read-write,
// at offset 0, named as a ring of pid ("(deleted)" allowed: the agent
// unlinks its ring as the JVM exits). A path may hold spaces, so it is
// everything after the fifth field.
func ringMappings(maps []byte, pid uint32) []string {
	var out []string
	sc := bufio.NewScanner(bytes.NewReader(maps))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 6 || f[1] != "rw-s" || strings.TrimLeft(f[2], "0") != "" {
			continue
		}
		path := strings.TrimSuffix(strings.Join(f[5:], " "), " (deleted)")
		if p, ok := ringPID(filepath.Base(path)); !ok || p != uint64(pid) {
			continue
		}
		if !slices.Contains(out, f[0]) {
			out = append(out, f[0])
		}
	}
	return out
}

// openOneMapped opens and checks each candidate; exactly one must pass.
func openOneMapped(dfd int, p mappedProc, cands []string) (*Ring, error) {
	var found *Ring
	var errs []error
	for _, c := range cands {
		r, err := openMapped(dfd, p, c)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if found != nil && found.ID() != r.ID() {
			err := fmt.Errorf("pid %d: maps two rings: %w", p.pid, ErrNotRing)
			return nil, errors.Join(err, found.Close(), r.Close())
		}
		if found != nil {
			errs = append(errs, r.Close()) // one file mapped twice
			continue
		}
		found = r
	}
	if found == nil {
		return nil, errors.Join(errs...)
	}
	return found, nil
}

// openMapped opens one mapping through map_files and checks it: a regular
// file with at most one link (none: the JVM unlinked it as it exits), the
// process's own user's, a ring header naming the process's pid, created
// no earlier than the process started.
func openMapped(dfd int, p mappedProc, name string) (*Ring, error) {
	label := fmt.Sprintf("pid %d's mapped ring %s", p.pid, name)
	fd, err := unix.Openat(dfd, "map_files/"+name, unix.O_RDWR|unix.O_NONBLOCK|unix.O_CLOEXEC|unix.O_NOCTTY, 0)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", label, err)
	}
	f := os.NewFile(uintptr(fd), label)
	var st syscall.Stat_t
	if err := syscall.Fstat(fd, &st); err != nil {
		return nil, errors.Join(fmt.Errorf("%s: %w", label, err), f.Close())
	}
	if st.Mode&syscall.S_IFMT != syscall.S_IFREG || st.Nlink > 1 {
		return nil, errors.Join(fmt.Errorf("%s: not a regular file with one link: %w", label, ErrNotRing), f.Close())
	}
	r, err := mapRing(f, st, label, func(uid uint32) error {
		if uid != p.uid {
			return fmt.Errorf("%s: owned by uid %d, process by %d: %w", label, uid, p.uid, ErrNotRing)
		}
		return nil
	})
	if err != nil {
		return nil, errors.Join(err, f.Close())
	}
	r.mapped = true
	if err := checkMappedHeader(r, p, label); err != nil {
		return nil, errors.Join(err, r.Close())
	}
	return r, nil
}

// checkMappedHeader checks the header's pid and creation time.
func checkMappedHeader(r *Ring, p mappedProc, label string) error {
	h := r.Header()
	if h.PID != uint64(p.nsPID) {
		return fmt.Errorf("%s: header says pid %d: %w", label, h.PID, ErrNotRing)
	}
	// The offset now is at least the one at the ring's creation (a
	// suspend only adds to it), so this errs towards accepting; /proc's
	// start is rounded down to a tick.
	if created := int64(h.CreatedMono) + monoToBoot(); created < int64(p.start) {
		return fmt.Errorf("%s: created before its process started: %w", label, ErrNotRing)
	}
	return nil
}
