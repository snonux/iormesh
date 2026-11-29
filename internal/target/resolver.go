package target

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"time"

	"golang.org/x/sys/unix"
)

// resolveTries is how often a connection is looked up in one round while
// its sockets change under the search for their holders.
const resolveTries = 2

// SSHPort and IsTransport are the controller's own transport (SSH, with
// rsync riding on it), which neither mesh expansion proposes (M6) nor a
// session follows (decision #45): tracing sshd would trace every login.
const SSHPort = 22

var transportComms = map[string]bool{"ssh": true, "sshd": true, "sshd-session": true,
	"rsync": true, "scp": true, "sftp-server": true}

// IsTransport reports whether comm, as the kernel names the process, is
// one of the transport's tools (sshd's per-session children included).
func IsTransport(comm string) bool { return transportComms[comm] }

// PeerResult is Resolve's answer to one query: the processes at the
// connection's other end, or why none is named (the ErrPeer errors,
// ErrManagerOnly).
type PeerResult struct {
	Query   PeerQuery
	Holders []Holder
	Err     error
}

// PeerResolver answers rounds of PeerQuery. A round reads each network
// namespace once and scans all processes' fd tables at most once. A round
// that scanned reads the sockets again, to check that they are still the
// connections', and repeats both once for those that changed. It scans
// only for sockets whose holder is not known yet, so repeated
// connections to or from a known process cost no scan. One goroutine
// uses it.
type PeerResolver struct {
	p ProcFS
	// listeners are the holders of the listeners found so far, and
	// recent all holders found so far, where a new socket is looked for
	// first. Both are checked again at each use: a process that exited,
	// or no longer holds the socket, is searched for anew.
	listeners map[string][]Holder
	recent    map[uint32]Holder
	// remote are addresses found remote, and until when they count so;
	// failed are lookups that failed (peercache.go).
	remote map[remoteKey]time.Time
	failed *failures
	scans  int // full scans made, for tests
	onScan func()
	now    func() time.Time
	// bootNow is the clock of PeerQuery.BootNS, 0 if it cannot be read.
	bootNow func() uint64
}

// bootClock reads the boot clock, the clock of the kernel's records.
func bootClock() uint64 {
	var ts unix.Timespec
	if unix.ClockGettime(unix.CLOCK_BOOTTIME, &ts) != nil {
		return 0
	}
	return uint64(ts.Nano())
}

// NewPeerResolver returns a resolver that reads p.
func NewPeerResolver(p ProcFS) *PeerResolver {
	r := &PeerResolver{p: p, listeners: map[string][]Holder{}, recent: map[uint32]Holder{},
		remote: map[remoteKey]time.Time{}, onScan: func() {}, now: time.Now, bootNow: bootClock}
	r.failed = &failures{why: map[failKey]failure{}, now: func() time.Time { return r.now() }}
	return r
}

// lookup is one query of a round: its sockets, and their holders.
type lookup struct {
	q       PeerQuery
	socks   PeerSockets
	holders []Holder
	err     error
}

// Resolve answers qs, in their order. A query's holders are sorted by pid.
func (r *PeerResolver) Resolve(qs []PeerQuery) []PeerResult {
	looks := make([]*lookup, len(qs))
	for i, q := range qs {
		looks[i] = &lookup{q: q}
	}
	left := looks
	for try := 0; try < resolveTries && len(left) > 0; try++ {
		left = r.pass(left)
	}
	for _, l := range left {
		l.holders, l.err = nil, ErrPeerGone
	}
	res := make([]PeerResult, len(qs))
	for i, l := range looks {
		slices.SortFunc(l.holders, func(a, b Holder) int { return cmp.Compare(a.PID, b.PID) })
		res[i] = PeerResult{Query: l.q, Holders: l.holders, Err: l.err}
	}
	return res
}

// pass looks up looks and returns those whose sockets were no longer the
// connection's after the search for their holders: a holder found by a
// socket's inode may hold another socket by then, whose inode it is now.
func (r *PeerResolver) pass(looks []*lookup) []*lookup {
	views := map[string]*netView{}
	missing := map[string]bool{}
	var searched []*lookup
	for _, l := range looks {
		l.holders = nil
		if l.socks, l.err = r.sockets(views, l.q); l.err != nil || r.known(l) {
			continue
		}
		searched = append(searched, l)
		for ino := range l.socks.Inodes {
			missing[ino] = true
		}
	}
	found, err := r.scan(missing)
	after := map[string]*netView{}
	var changed []*lookup
	for _, l := range searched {
		socks, serr := r.sockets(after, l.q)
		switch {
		case err != nil:
			l.err = err
		case serr != nil || socks.Listener != l.socks.Listener || !maps.Equal(socks.Inodes, l.socks.Inodes):
			changed = append(changed, l)
		default:
			r.settle(l, found)
		}
	}
	return changed
}

// sockets returns the sockets at the other end of q's connection, read in
// the namespace it is in, through views.
func (r *PeerResolver) sockets(views map[string]*netView, q PeerQuery) (PeerSockets, error) {
	v := r.view(views, q)
	if v == nil {
		return PeerSockets{}, ErrPeerGone
	}
	key := remoteKey{v.ns, q.Remote.Addr().Unmap()}
	if until, ok := r.remote[key]; ok && r.now().Before(until) {
		return PeerSockets{}, ErrPeerRemote
	}
	socks, err := v.sockets(q)
	// A link-local address's verdict depends on the local one too.
	if err == ErrPeerRemote && !isLinkLocal(key.addr) {
		r.remote = bounded(r.remote, maxFailed)
		r.remote[key] = r.now().Add(remoteFor)
	}
	return socks, err
}

// view returns views' view of the namespace q's connection is in, nil if
// no process proves which that is. It is read through q's process or, if
// its record names the namespace, the first of its ancestors that is in
// it. Without a name only q's own process counts (holdsOwnEnd).
func (r *PeerResolver) view(views map[string]*netView, q PeerQuery) *netView {
	through := []Holder{{PID: q.PID, StartNS: q.StartNS}}
	if q.NetNS != 0 {
		through = append(through, q.Kin[:]...)
	}
	for _, h := range through {
		ns := r.p.netNS(h.PID)
		if ns == "" || (q.NetNS != 0 && ns != fmt.Sprintf("net:[%d]", q.NetNS)) ||
			!r.p.incarnation(h.PID, h.StartNS) {
			continue
		}
		v := views[ns]
		// The process an earlier view was read through may be gone by now.
		if v == nil || !v.valid() {
			v = &netView{p: r.p, pid: h.PID, startNS: h.StartNS, ns: ns, failed: r.failed, bootNow: r.bootNow}
			views[ns] = v
		}
		return v
	}
	return nil
}

// known answers l without a scan, if it can: from what it knows of the
// sockets, or for a connection's own end from a recent holder of it.
func (r *PeerResolver) known(l *lookup) bool {
	for ino := range l.socks.Inodes {
		if err := r.failed.get(l.failKey(ino)); err != nil {
			l.holders, l.err = nil, err
			return true
		}
		holders := r.listeners[ino]
		if !l.socks.Listener {
			holders = r.recentHolder(l.socks.Inodes)
		}
		if len(holders) == 0 || !r.hold(holders, ino) {
			l.holders = nil
			return false
		}
		l.holders = addHolders(l.holders, holders)
	}
	return len(l.holders) > 0
}

// failKey is l's failure to find who holds the socket ino.
func (l *lookup) failKey(ino string) failKey {
	return failKey{l.q.PID, l.q.StartNS, "socket " + ino}
}

// recentHolder returns the recent holder that holds one of inodes.
func (r *PeerResolver) recentHolder(inodes map[string]bool) []Holder {
	for pid, h := range r.recent {
		if r.p.holdsSocket(pid, inodes) {
			return []Holder{h}
		}
	}
	return nil
}

// hold reports whether all of holders still are the processes found, and
// hold the socket ino.
func (r *PeerResolver) hold(holders []Holder, ino string) bool {
	for _, h := range holders {
		if !r.p.holdsSocket(h.PID, map[string]bool{ino: true}) || !r.p.incarnation(h.PID, h.StartNS) {
			return false
		}
	}
	return true
}

// scan returns the holders, service managers included, of each of inodes,
// from one pass over all processes' fd tables. Each holder is confirmed
// after its start time was read, as in socketOwners.
func (r *PeerResolver) scan(inodes map[string]bool) (map[string][]Holder, error) {
	if len(inodes) == 0 {
		return nil, nil
	}
	r.scans++
	defer r.onScan()
	owners, err := r.p.socketOwners(inodes)
	if err != nil {
		return nil, err
	}
	found := map[string][]Holder{}
	for _, h := range owners {
		for ino := range inodes {
			if r.p.holdsSocket(h.PID, map[string]bool{ino: true}) {
				found[ino] = append(found[ino], h)
			}
		}
	}
	return found, nil
}

// settle answers l from a scan's holders and remembers them.
func (r *PeerResolver) settle(l *lookup, found map[string][]Holder) {
	managed := false
	for ino := range l.socks.Inodes {
		var apps []Holder
		for _, h := range found[ino] {
			if IsServiceManager(r.p.Exe(h.PID)) {
				managed = true
				continue
			}
			apps = append(apps, h)
			bounded(r.recent, maxRecent)[h.PID] = h
		}
		if l.socks.Listener && len(apps) > 0 {
			bounded(r.listeners, maxRecent)[ino] = apps
		}
		l.holders = addHolders(l.holders, apps)
	}
	if len(l.holders) > 0 {
		return
	}
	l.err = ErrPeerGone
	if managed {
		l.err = fmt.Errorf("%w (its service is not running)", ErrManagerOnly)
	}
	for ino := range l.socks.Inodes {
		r.failed.put(l.failKey(ino), l.err)
	}
}

// addHolders appends those of more that hs does not have.
func addHolders(hs, more []Holder) []Holder {
	seen := map[Holder]bool{}
	for _, h := range hs {
		seen[h] = true
	}
	for _, h := range more {
		if !seen[h] {
			seen[h] = true
			hs = append(hs, h)
		}
	}
	return hs
}
