package claims

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// What a claim check reads of /proc (decision #55). All of it is in v5.14:
// /proc/<pid>/status has Uid, PPid and NStgid (fs/proc/array.c), and
// fdinfo needs PTRACE_MODE_READ_FSCREDS (fs/proc/fd.c), which root has
// under Yama, whose scopes limit only attaching.

// procFS reads one /proc tree: the real one, or a fake one in the tests.
type procFS string

func (p procFS) path(pid uint32, rest ...string) string {
	return filepath.Join(append([]string{string(p), strconv.FormatUint(uint64(pid), 10)}, rest...)...)
}

// status is what a claim check needs of /proc/<pid>/status.
type status struct {
	// uids are the real, effective, saved and filesystem uids.
	uids [4]uint32
	ppid uint32
	// nstgid is the thread group's id in each PID namespace, from the
	// reader's down to the process's own.
	nstgid []uint32
}

// readStatus reads pid's status.
func (p procFS) readStatus(pid uint32) (status, error) {
	data, err := os.ReadFile(p.path(pid, "status"))
	if err != nil {
		return status{}, err
	}
	var s status
	var seen int
	for line := range strings.SplitSeq(string(data), "\n") {
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		f := strings.Fields(val)
		switch key {
		case "Uid":
			if len(f) != 4 {
				return status{}, fmt.Errorf("claims: %d: Uid line %q", pid, line)
			}
			for i := range f {
				if s.uids[i], err = parseU32(f[i]); err != nil {
					return status{}, err
				}
			}
			seen |= 1
		case "PPid":
			if len(f) != 1 {
				return status{}, fmt.Errorf("claims: %d: PPid line %q", pid, line)
			}
			if s.ppid, err = parseU32(f[0]); err != nil {
				return status{}, err
			}
			seen |= 2
		case "NStgid":
			for _, v := range f {
				n, err := parseU32(v)
				if err != nil {
					return status{}, err
				}
				s.nstgid = append(s.nstgid, n)
			}
			seen |= 4
		}
	}
	if seen != 7 || len(s.nstgid) == 0 {
		return status{}, fmt.Errorf("claims: %d: status lacks Uid, PPid or NStgid", pid)
	}
	return s, nil
}

func parseU32(s string) (uint32, error) {
	n, err := strconv.ParseUint(s, 10, 32)
	return uint32(n), err
}

// startTicks is field 22 of pid's stat, its start in clock ticks: with
// the pid, a process's identity as /proc shows it. It is the reader's
// value, not converted to the kernel's raw clock (internal/boottime): in
// a time namespace with a boottime offset it is shifted by it. That is
// enough here: a Scanner compares it only with its own earlier read of
// the same /proc (Prune, Claimed's waited), a namespace's offsets are
// frozen, and no tick goes from one tracer to another (decision #68).
func (p procFS) startTicks(pid uint32) (uint64, error) {
	data, err := os.ReadFile(p.path(pid, "stat"))
	if err != nil {
		return 0, err
	}
	// The comm in parentheses may hold spaces and parentheses itself.
	i := bytes.LastIndexByte(data, ')')
	if i < 0 {
		return 0, fmt.Errorf("claims: %d: stat without a comm", pid)
	}
	f := strings.Fields(string(data[i+1:]))
	if len(f) < 20 {
		return 0, fmt.Errorf("claims: %d: short stat", pid)
	}
	return strconv.ParseUint(f[19], 10, 64)
}

// pidsOf lists the processes whose /proc directory belongs to uid: root's,
// for every process whose effective uid is 0 (or that is not dumpable).
func (p procFS) pidsOf(uid uint32) ([]uint32, error) {
	ents, err := os.ReadDir(string(p))
	if err != nil {
		return nil, fmt.Errorf("claims: read %s: %w", p, err)
	}
	var pids []uint32
	for _, e := range ents {
		pid, err := parseU32(e.Name())
		if err != nil || pid == 0 {
			continue
		}
		var st unix.Stat_t
		if unix.Stat(p.path(pid), &st) == nil && st.Uid == uid {
			pids = append(pids, pid)
		}
	}
	return pids, nil
}

// mapFDs returns the ids of the maps pid holds: of each descriptor whose
// link names anon_inode:bpf-map and which is open for writing, by its
// fdinfo map_id and flags lines. A read-only descriptor holds nothing:
// every session's scanner keeps read-only copies of the other sessions'
// maps (BPF_F_RDONLY gives O_RDONLY, v5.14 bpf_get_file_flag), so counting
// them would make one session look like another's holder, while the
// creator's descriptor is read-write (BPF_MAP_CREATE gives O_RDWR). A
// descriptor closed meanwhile is skipped; any other failure is an error.
func (p procFS) mapFDs(pid uint32) (map[uint32]bool, error) {
	ents, err := os.ReadDir(p.path(pid, "fd"))
	if err != nil {
		return nil, err
	}
	ids := map[uint32]bool{}
	for _, e := range ents {
		link, err := os.Readlink(p.path(pid, "fd", e.Name()))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if link != "anon_inode:bpf-map" {
			continue
		}
		id, writable, err := p.fdinfoMap(pid, e.Name())
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if writable {
			ids[id] = true
		}
	}
	return ids, nil
}

// fdinfoMap reads pid's fdinfo for fd: the map_id line, and whether the
// flags line's access mode is anything but O_RDONLY.
func (p procFS) fdinfoMap(pid uint32, fd string) (id uint32, writable bool, err error) {
	data, err := os.ReadFile(p.path(pid, "fdinfo", fd))
	if err != nil {
		return 0, false, err
	}
	var seen int
	for line := range strings.SplitSeq(string(data), "\n") {
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		switch key {
		case "map_id":
			if id, err = parseU32(strings.TrimSpace(val)); err != nil {
				return 0, false, err
			}
			seen |= 1
		case "flags":
			flags, err := strconv.ParseUint(strings.TrimSpace(val), 8, 32)
			if err != nil {
				return 0, false, fmt.Errorf("claims: fdinfo %d/%s: flags %q", pid, fd, val)
			}
			writable = flags&unix.O_ACCMODE != unix.O_RDONLY
			seen |= 2
		}
	}
	if seen != 3 {
		return 0, false, fmt.Errorf("claims: fdinfo %d/%s lacks map_id or flags", pid, fd)
	}
	return id, writable, nil
}

// holds says whether one of pid's descriptors is the file id.
func (p procFS) holds(pid uint32, id FileID) (bool, error) {
	ents, err := os.ReadDir(p.path(pid, "fd"))
	if err != nil {
		return false, err
	}
	for _, e := range ents {
		var st unix.Stat_t
		if unix.Stat(p.path(pid, "fd", e.Name()), &st) == nil && st.Dev == id.Dev && st.Ino == id.Ino {
			return true, nil
		}
	}
	return false, nil
}

// exe returns the file pid runs and its name, without " (deleted)".
func (p procFS) exe(pid uint32) (FileID, string, error) {
	var st unix.Stat_t
	if err := unix.Stat(p.path(pid, "exe"), &st); err != nil {
		return FileID{}, "", err
	}
	link, err := os.Readlink(p.path(pid, "exe"))
	if err != nil {
		return FileID{}, "", err
	}
	return FileID{Dev: st.Dev, Ino: st.Ino}, filepath.Base(strings.TrimSuffix(link, " (deleted)")), nil
}

// pidNS names pid's PID namespace.
func (p procFS) pidNS(pid uint32) (FileID, error) {
	var st unix.Stat_t
	if err := unix.Stat(p.path(pid, "ns", "pid"), &st); err != nil {
		return FileID{}, err
	}
	return FileID{Dev: st.Dev, Ino: st.Ino}, nil
}

// nsGetParent is NS_GET_PARENT, _IO(0xb7, 0x2) (include/uapi/linux/nsfs.h),
// which x/sys does not name. In v5.14 (fs/nsfs.c, pidns_get_parent) it
// answers EPERM above the caller's own PID namespace.
const nsGetParent = 0xb702

// pidNSUp names the PID namespace up levels above pid's own.
func (p procFS) pidNSUp(pid uint32, up int) (FileID, error) {
	fd, err := unix.Open(p.path(pid, "ns", "pid"), unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		return FileID{}, err
	}
	for range up {
		parent, err := unix.IoctlRetInt(fd, nsGetParent)
		_ = unix.Close(fd)
		if err != nil {
			return FileID{}, fmt.Errorf("claims: parent PID namespace of %d: %w", pid, err)
		}
		fd = parent
	}
	defer func() { _ = unix.Close(fd) }()
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return FileID{}, err
	}
	return FileID{Dev: st.Dev, Ino: st.Ino}, nil
}
