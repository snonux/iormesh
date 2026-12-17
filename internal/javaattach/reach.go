package javaattach

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"slices"

	"golang.org/x/sys/unix"
)

// ErrUnreachable: the JVM's user cannot read the agent jar or write into
// the spool, so a load would fail or the agent would write no ring
// (decision #79: a home below a 0700 home directory).
var ErrUnreachable = errors.New("the JVM's user cannot reach the agent's files")

// Access bits of one permission class.
const (
	mayExec  = 1
	mayWrite = 2
	mayRead  = 4
)

// Reachable checks, from the file modes and pid's user and groups, that the
// JVM pid can read jar and make files in the directory spool, both paths of
// the host's that pid sees as the tracer does. It returns ErrUnreachable
// naming what is in the way, and nil for a process that is no JVM or is
// gone: the load says that. What modes do not tell (an ACL, a security
// module) it does not judge; the missing ring still shows in the load's
// line.
func (a Attacher) Reachable(pid uint32, jar, spool string) error {
	if jvm, err := mapsJVM(a.ProcRoot, pid); err != nil || !jvm {
		return nil
	}
	info, err := readProcInfo(a.ProcRoot, pid)
	if err != nil || info.euid == 0 {
		return nil
	}
	if blocked := cmp.Or(info.blocked(jar, mayRead), info.blocked(spool, mayWrite|mayExec)); blocked != "" {
		return fmt.Errorf("%w: uid %d is shut out by %s", ErrUnreachable, info.euid, blocked)
	}
	return nil
}

// ReachableByAll checks that a user with no rights of its own may enter the
// directory dir: the JVMs of a session whose targets are not known yet.
func ReachableByAll(dir string) error {
	other := procInfo{euid: math.MaxUint32 - 1} // owns nothing, in no group
	if blocked := other.blocked(dir, mayExec); blocked != "" {
		return fmt.Errorf("%w: other users are shut out by %s", ErrUnreachable, blocked)
	}
	return nil
}

// blocked names what keeps the process from want on path, with its mode:
// the first directory from / down it may not search, or path itself. ""
// is nothing.
func (p procInfo) blocked(path string, want uint32) string {
	if dir := filepath.Dir(path); dir != path {
		if up := p.blocked(dir, mayExec); up != "" {
			return up
		}
	}
	var st unix.Stat_t
	if err := unix.Stat(path, &st); err != nil || p.allowed(&st, want) || hasACL(path) {
		return "" // not there: not for the modes to judge
	}
	return fmt.Sprintf("%s (mode %04o)", path, st.Mode&0o7777)
}

// allowed applies the kernel's rule: the first class the process is in,
// owner, group or others, decides alone.
func (p procInfo) allowed(st *unix.Stat_t, want uint32) bool {
	bits := st.Mode & 7
	switch {
	case st.Uid == p.euid:
		bits = st.Mode >> 6 & 7
	case slices.Contains(p.gids, st.Gid):
		bits = st.Mode >> 3 & 7
	}
	return bits&want == want
}

// hasACL reports whether path has a POSIX ACL, which may allow what the
// mode does not.
func hasACL(path string) bool {
	n, err := unix.Getxattr(path, "system.posix_acl_access", nil)
	return err == nil && n > 0
}
