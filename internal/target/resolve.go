package target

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
)

// tcpListen is the st column of a LISTEN socket in /proc/net/tcp{,6}.
const tcpListen = "0A"

// Resolve returns the tgids a valid spec names right now, sorted:
//   - PIDs: the PIDs themselves, each required to be a live process;
//   - Pattern: every process whose command line or executable matches,
//     possibly none — later ones are matched on exec. self and its
//     ancestors are skipped (ProcFS.Ancestors);
//   - ListenPort: the owners of the sockets listening on the port, at
//     least one, never a service manager (ListenOwners).
func (s Spec) Resolve(p ProcFS, self uint32) ([]uint32, error) {
	switch s.Mode() {
	case ModePattern:
		return s.resolvePattern(p, self)
	case ModeListenPort:
		return p.ListenOwners(s.ListenPort)
	}
	for _, pid := range s.PIDs {
		if !p.Alive(pid, 0) {
			return nil, fmt.Errorf("%w: pid %d: no such process", ErrSpec, pid)
		}
	}
	return slices.Sorted(slices.Values(s.PIDs)), nil
}

// resolvePattern scans the tree for running matches. A process that
// vanishes during the scan is simply not a match. Skipped: self and its
// ancestors, and every process running self's executable — another
// iormesh session's command line names its pattern too (IsTracer) — or
// starting it (LaunchesTracer).
func (s Spec) resolvePattern(p ProcFS, self uint32) ([]uint32, error) {
	m, err := s.Matcher()
	if err != nil {
		return nil, err
	}
	pids, err := p.PIDs()
	if err != nil {
		return nil, err
	}
	skip, selfExe := p.Ancestors(self), p.Exe(self)
	var out []uint32
	for _, pid := range pids {
		if skip[pid] {
			continue
		}
		argv, err := p.Cmdline(pid)
		if err != nil {
			continue
		}
		exe := p.Exe(pid)
		if m.Match(exe, argv) && !IsTracer(exe, selfExe) && !LaunchesTracer(argv, selfExe) {
			out = append(out, pid)
		}
	}
	slices.Sort(out)
	return out, nil
}

// IsTracer reports whether exe, a process's executable, is the tracer's
// own (selfExe): an iormesh session is never a target, though its
// command line — "iormesh run -pattern X" — matches X. Both empty or
// unknown is no evidence.
func IsTracer(exe, selfExe string) bool {
	return exe != "" && exe == selfExe
}

// LaunchesTracer reports whether argv, a process's command line, names the
// tracer's executable selfExe: the sudo, the login shell's -c or the
// systemd-run of "iormesh start -pattern X", whose command line matches X
// as the tracer's own does. The unit's session is no descendant of theirs,
// and they wait for it to attach, so its start scan would find them. The
// path counts as a whole only, also inside an argument (a shell's command
// string): another file whose path merely contains it is no launcher.
func LaunchesTracer(argv []string, selfExe string) bool {
	if selfExe == "" {
		return false
	}
	for _, arg := range argv {
		for rest := arg; ; {
			before, after, found := strings.Cut(rest, selfExe)
			if !found {
				break
			}
			if !endsInPathByte(before) && !startsWithPathByte(after) {
				return true
			}
			rest = after
		}
	}
	return false
}

// startsWithPathByte and endsInPathByte report whether s goes on with a
// path name at its start or its end.
func startsWithPathByte(s string) bool { return s != "" && isPathByte(s[0]) }
func endsInPathByte(s string) bool     { return s != "" && isPathByte(s[len(s)-1]) }

// isPathByte reports whether c is a byte of an ordinary path name.
func isPathByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
		strings.IndexByte("._-/", c) >= 0
}

// ListenOwners returns the processes holding a TCP socket (IPv4 or IPv6)
// that listens on port, sorted. None is an error: the session would trace
// nothing. Sockets in other network namespaces are not seen.
//
// A service manager holding the listener (systemd socket activation:
// pid 1 or a user manager keeps the socket and hands it to the service)
// is never an owner (decision #23, task mh4): tracing it would follow
// every service it spawns. A port only a manager holds is an error of
// its own, ErrManagerOnly — the service is not running; a port session
// may wait for its activation instead (ManagerListener, task lk4).
func (p ProcFS) ListenOwners(port uint16) ([]uint32, error) {
	hs, err := p.ListenHolders(port)
	if err != nil {
		return nil, err
	}
	pids := make([]uint32, len(hs))
	for i, h := range hs {
		pids[i] = h.PID
	}
	return pids, nil
}

// Holder is a process holding a listening socket, as one listing saw it:
// its pid and the start time read before the last read of its fd table.
// A port session adopts the holder only while the pid still has that
// start time (decision #23, task qj4): a pid reused after the listing by
// a process that does not hold the port is not the holder.
type Holder struct {
	PID     uint32
	StartNS uint64
}

// ListenHolders is ListenOwners with each owner's start time (Holder),
// the same rules and errors.
func (p ProcFS) ListenHolders(port uint16) ([]Holder, error) {
	inodes, err := p.listenSockets(port)
	if err != nil {
		return nil, err
	}
	owners, err := p.socketOwners(inodes)
	if err != nil {
		return nil, err
	}
	if len(owners) == 0 {
		return nil, fmt.Errorf("%w: no visible process owns the listener on TCP port %d", ErrSpec, port)
	}
	var apps []Holder
	var managers []uint32
	for _, h := range owners {
		if IsServiceManager(p.Exe(h.PID)) {
			managers = append(managers, h.PID)
		} else {
			apps = append(apps, h)
		}
	}
	if len(apps) == 0 {
		return nil, fmt.Errorf("%w: %w (pid %v) on TCP port %d "+
			"(socket activation; the service is not running)", ErrSpec, ErrManagerOnly, managers, port)
	}
	return apps, nil
}

// ErrManagerOnly marks a ListenHolders error for a port whose listener
// only a service manager holds: an idle socket-activated service. A port
// session may wait for the service instead (ManagerListener, task lk4).
var ErrManagerOnly = errors.New("only the service manager holds the listener")

// listenSockets returns the inodes of the TCP sockets (IPv4 or IPv6)
// listening on port; none is an error.
func (p ProcFS) listenSockets(port uint16) (map[string]bool, error) {
	inodes := map[string]bool{}
	for _, f := range []string{"tcp", "tcp6"} {
		if err := listenInodes(filepath.Join(p.Root, "net", f), port, inodes); err != nil {
			return nil, err
		}
	}
	if len(inodes) == 0 {
		return nil, fmt.Errorf("%w: nothing listens on TCP port %d", ErrSpec, port)
	}
	return inodes, nil
}

// IsServiceManager reports whether exe, a process's executable, is a
// service manager that holds socket-activated listeners for its services:
// systemd, as pid 1 or as a user manager. Matched by name, since its path
// differs between distributions (/usr/lib/systemd/systemd on el9).
func IsServiceManager(exe string) bool {
	return exe != "" && filepath.Base(strings.TrimSuffix(exe, deletedSuffix)) == "systemd"
}

// listenInodes adds the inode of every LISTEN socket on port in one
// /proc/net/tcp-format table. A missing table (no IPv6) adds nothing.
func listenInodes(table string, port uint16, inodes map[string]bool) error {
	b, err := os.ReadFile(table)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	want := fmt.Sprintf(":%04X", port)
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Scan() // header
	for sc.Scan() {
		// sl local rem st tx:rx tr:when retr uid timeout inode
		f := strings.Fields(sc.Text())
		if len(f) >= 10 && strings.HasSuffix(f[1], want) && f[3] == tcpListen {
			inodes[f[9]] = true
		}
	}
	return sc.Err()
}

// socketOwners returns the processes with an fd on one of the socket
// inodes. Processes that vanish, hide their fds or have no readable start
// time are skipped. Only a pid whose fds hold the socket has its start
// time read (a resolve runs every second while a port session waits),
// and the fd table is read again after it: a holder confirmed after its
// start time was read is that incarnation, or — reused in between — a
// new process with the old start time, a mismatch adoption refuses
// (Holder) rather than a stranger passed off as the holder.
func (p ProcFS) socketOwners(inodes map[string]bool) ([]Holder, error) {
	pids, err := p.PIDs()
	if err != nil {
		return nil, err
	}
	var owners []Holder
	for _, pid := range pids {
		if !p.holdsSocket(pid, inodes) {
			continue
		}
		st, err := p.Stat(pid)
		if err != nil || st.StartNS == 0 || !p.holdsSocket(pid, inodes) {
			continue
		}
		owners = append(owners, Holder{PID: pid, StartNS: st.StartNS})
	}
	return owners, nil
}

// holdsSocket reports whether pid has an fd on one of the socket inodes.
func (p ProcFS) holdsSocket(pid uint32, inodes map[string]bool) bool {
	found := false
	p.eachSocket(pid, func(ino string) bool {
		found = inodes[ino]
		return !found
	})
	return found
}

// heldSockets returns those of the socket inodes that pid has an fd on.
func (p ProcFS) heldSockets(pid uint32, inodes map[string]bool) map[string]bool {
	held := map[string]bool{}
	p.eachSocket(pid, func(ino string) bool {
		if inodes[ino] {
			held[ino] = true
		}
		return len(held) < len(inodes)
	})
	return held
}

// eachSocket calls fn with the inode of each socket among pid's fds until
// it returns false. An fd table that cannot be read has none.
func (p ProcFS) eachSocket(pid uint32, fn func(ino string) bool) {
	dir := filepath.Join(p.Root, strconv.FormatUint(uint64(pid), 10), "fd")
	fds, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, fd := range fds {
		link, err := os.Readlink(filepath.Join(dir, fd.Name()))
		ino, ok := strings.CutPrefix(link, "socket:[")
		if err == nil && ok && !fn(strings.TrimSuffix(ino, "]")) {
			return
		}
	}
}
