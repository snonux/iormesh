package target

import (
	"fmt"
	"time"
)

const (
	// unheldFor is how long a socket found without a holder that may be
	// followed is not searched for again: long enough that a kernel
	// service's clients cost no scan per connect, short enough to find
	// a service that starts.
	unheldFor = time.Second
	// maxRecent and maxUnheld bound what a PeerResolver remembers; one
	// that is full is emptied, which only costs scans.
	maxRecent = 256
	maxUnheld = 1024
)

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
// namespace once and scans all processes' fd tables at most once. It
// scans only for sockets whose holder is not known yet, so repeated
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
	// unheld are sockets found without a holder to follow, and why.
	unheld map[string]unheld
	scans  int // full scans made, for tests
	now    func() time.Time
}

type unheld struct {
	until time.Time
	err   error
}

// NewPeerResolver returns a resolver that reads p.
func NewPeerResolver(p ProcFS) *PeerResolver {
	return &PeerResolver{p: p, listeners: map[string][]Holder{}, recent: map[uint32]Holder{},
		unheld: map[string]unheld{}, now: time.Now}
}

// lookup is one query of a round: its sockets, and their holders.
type lookup struct {
	inodes  map[string]bool
	holders []Holder
	err     error
}

// Resolve answers qs, in their order.
func (r *PeerResolver) Resolve(qs []PeerQuery) []PeerResult {
	looks := make([]lookup, len(qs))
	views := map[string]*NetView{}
	missing := map[string]bool{}
	for i, q := range qs {
		l := &looks[i]
		l.inodes, l.err = r.view(views, q).Sockets(q)
		if l.err == nil && !r.known(l, q.Inbound) {
			for ino := range l.inodes {
				missing[ino] = true
			}
		}
	}
	found, err := r.scan(missing)
	res := make([]PeerResult, len(qs))
	for i, q := range qs {
		l := &looks[i]
		if l.err == nil && l.holders == nil {
			if l.err = err; err == nil {
				r.settle(l, found, q.Inbound)
			}
		}
		res[i] = PeerResult{Query: q, Holders: l.holders, Err: l.err}
	}
	return res
}

// view returns the round's view of q's process's network namespace. One
// whose namespace cannot be read gets a view of its own, as does one that
// was reused: a view belongs to the incarnation it is read through.
func (r *PeerResolver) view(views map[string]*NetView, q PeerQuery) *NetView {
	ns := r.p.NetNS(q.PID)
	if ns == "" || !r.p.incarnation(q.PID, q.StartNS) {
		return r.p.NetView(q.PID, q.StartNS)
	}
	v := views[ns]
	// The process an earlier view was read through may be gone by now.
	if v == nil || !r.p.incarnation(v.pid, v.startNS) {
		v = r.p.NetView(q.PID, q.StartNS)
		views[ns] = v
	}
	return v
}

// known answers l without a scan, if it can: from what it knows of the
// sockets, or for a client's socket from a recent holder that has it.
func (r *PeerResolver) known(l *lookup, inbound bool) bool {
	for ino := range l.inodes {
		if u, ok := r.unheld[ino]; ok && r.now().Before(u.until) {
			l.err = u.err
			return true
		}
		holders := r.listeners[ino]
		if inbound {
			holders = r.recentHolder(l.inodes)
		}
		if len(holders) == 0 || !r.hold(holders, ino) {
			l.holders = nil
			return false
		}
		l.holders = addHolders(l.holders, holders)
	}
	return len(l.holders) > 0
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
func (r *PeerResolver) settle(l *lookup, found map[string][]Holder, inbound bool) {
	managed := false
	for ino := range l.inodes {
		var apps []Holder
		for _, h := range found[ino] {
			if IsServiceManager(r.p.Exe(h.PID)) {
				managed = true
				continue
			}
			apps = append(apps, h)
			bounded(r.recent, maxRecent)[h.PID] = h
		}
		if !inbound && len(apps) > 0 {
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
	for ino := range l.inodes {
		bounded(r.unheld, maxUnheld)[ino] = unheld{until: r.now().Add(unheldFor), err: l.err}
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

// bounded returns m, emptied if it holds limit entries.
func bounded[K comparable, V any](m map[K]V, limit int) map[K]V {
	if len(m) >= limit {
		clear(m)
	}
	return m
}
