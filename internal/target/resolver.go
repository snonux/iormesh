package target

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"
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

// PeerResult is Round's answer to one query: the processes at the
// connection's other end, or why none is named (the ErrPeer errors,
// ErrManagerOnly).
type PeerResult struct {
	Query   PeerQuery
	Holders []Holder
	Err     error
}

// PeerResolver answers rounds of PeerQuery. A pass of a round reads each
// network namespace once and scans all processes' fd tables at most once.
// A pass that scanned, or took a known listener's holders, reads the
// sockets again, to check that they are still the connections', and the
// round repeats the pass once for those that changed, and for those whose
// read contradicted itself (readAgain): no lookup names a process on one
// read, which can leave out a row (decision #49). A pass reads a namespace
// at most twice through each process it is read through; a view is read
// anew only when that process exited or left the namespace (view), and a
// round has resolveTries passes; a read whose process went during it is
// made once more through the next process that is in the namespace, at
// most once per process (sockets), so a pass reads at most twice through
// each process it reads through. Repeated connections to a known listener that are
// closed, or not accepted yet, cost no scan, only the second read. The end
// of a live connection is always searched for:
// other processes than a known one may hold it too, a forked child say,
// and only a scan shows that there are none. One goroutine uses it.
type PeerResolver struct {
	p ProcFS
	// listeners are the holders of the listeners found lately. They are
	// checked again at each use: a process that exited, or no longer
	// holds the socket, is searched for anew.
	listeners map[string]listener
	// remote are addresses found remote, and until when they count so;
	// failed are lookups that failed (peercache.go).
	remote map[remoteKey]time.Time
	failed *failures
	// step is the current round's (Round), and stopped what it said.
	step    func() bool
	stopped bool
	// scans and fdReads are the full scans and the fd tables they read,
	// for tests; onScan runs after each scan, in them.
	scans, fdReads int
	onScan         func()
	now            func() time.Time
	// bootNow is the clock of PeerQuery.BootNS, 0 if it cannot be read.
	bootNow func() uint64
}

// NewPeerResolver returns a resolver that reads p. bootNow reads the boot
// clock, the clock of the kernel's records, and returns 0 if it cannot.
// It is passed in because iormeshctl builds this package for macOS, which
// has no such clock.
func NewPeerResolver(p ProcFS, bootNow func() uint64) *PeerResolver {
	r := &PeerResolver{p: p, listeners: map[string]listener{},
		remote: map[remoteKey]time.Time{}, onScan: func() {}, now: time.Now, bootNow: bootNow}
	r.failed = &failures{why: map[failKey]failure{}, now: func() time.Time { return r.now() }}
	return r
}

// lookup is one query of a round: its sockets, and their holders.
type lookup struct {
	q       PeerQuery
	socks   PeerSockets
	holders []Holder
	err     error
	// through: a read of this round went through a process, so a later
	// one that finds none to read through lost what was read to an exit.
	// lost: the latest read was such a one, or one whose every process
	// went during it (read; task iu4).
	through, lost bool
}

// Round answers qs, in their order. A query's holders are sorted by pid.
// It calls step before each query and each process it searches, where
// the caller can rest. Once step returns false the round ends, with no
// answers. What lies between two steps is not bounded, only small: one
// fd table, or one query with the tables of its namespace.
func (r *PeerResolver) Round(qs []PeerQuery, step func() bool) []PeerResult {
	r.step, r.stopped = step, false
	looks := make([]*lookup, len(qs))
	for i, q := range qs {
		looks[i] = &lookup{q: q}
	}
	left := looks
	for try := 0; try < resolveTries && len(left) > 0; try++ {
		left = r.pass(left, try == resolveTries-1)
	}
	if r.stopped {
		return nil
	}
	// What still changed in the last pass names nobody. One whose last
	// read found every process gone keeps that reason, so it is counted.
	for _, l := range left {
		l.holders, l.err = nil, ErrPeerGone
		if l.lost {
			l.err = ErrPeerViewLost
		}
	}
	res := make([]PeerResult, len(qs))
	for i, l := range looks {
		slices.SortFunc(l.holders, func(a, b Holder) int { return cmp.Compare(a.PID, b.PID) })
		res[i] = PeerResult{Query: l.q, Holders: l.holders, Err: l.err}
	}
	return res
}

// pass looks up looks and returns those to look up again: whose sockets
// were no longer the connection's after the search for their holders (a
// holder found by a socket's inode may hold another socket by then, whose
// inode it is now), or after a known listener's holders were taken (the
// first read may have left out the connection's rows, or the listener's),
// and, unless the pass is the last, those whose read contradicted itself.
func (r *PeerResolver) pass(looks []*lookup, last bool) []*lookup {
	searched, checked, changed := r.firstRead(looks, last)
	if r.stopped {
		return nil
	}
	missing := map[string]bool{}
	for _, l := range searched {
		for ino := range l.socks.Inodes {
			missing[ino] = true
		}
	}
	found, err := r.scan(missing)
	if r.stopped {
		return nil
	}
	after := map[string]*netView{}
	for _, l := range searched {
		if !r.goOn() {
			return nil
		}
		switch {
		case err != nil:
			l.err = err
		case !r.unchanged(after, l):
			changed = append(changed, l)
		default:
			r.settle(l, found)
		}
	}
	for _, l := range checked {
		if !r.goOn() {
			return nil
		}
		if !r.unchanged(after, l) {
			changed = append(changed, l)
		}
	}
	return changed
}

// firstRead reads the sockets of looks, through views of its own. It
// returns those to search for, those answered with a known listener's
// holders, which a second read must confirm, and those whose read
// contradicted itself (readAgain), to read again unless the pass is the
// last. Those keep the reason, as all other failed ones do.
func (r *PeerResolver) firstRead(looks []*lookup, last bool) (searched, checked, again []*lookup) {
	views := map[string]*netView{}
	for _, l := range looks {
		if !r.goOn() {
			return nil, nil, nil
		}
		l.holders = nil
		l.socks, l.err = r.read(views, l)
		var ra readAgain
		switch {
		case errors.As(l.err, &ra):
			l.err = ra.error
			if !last {
				again = append(again, l)
			}
		case l.err != nil:
		case r.known(l):
			if len(l.holders) > 0 {
				checked = append(checked, l)
			}
		default:
			searched = append(searched, l)
		}
	}
	return searched, checked, again
}

// unchanged reports whether a read through after gives l the sockets the
// first read gave it. A read that failed says no, and the lookup is read
// again; why it failed is kept only for a read that found every process
// gone (read), which the next pass, or Round after the last, answers with.
func (r *PeerResolver) unchanged(after map[string]*netView, l *lookup) bool {
	socks, err := r.read(after, l)
	return err == nil && socks.Listener == l.socks.Listener && maps.Equal(socks.Inodes, l.socks.Inodes)
}

// read is sockets for l, and tells a loss from a process that was never
// there. The first read of a round that finds no process to read through
// is a plain ErrPeerGone: the process had exited before the lookup began,
// and nothing that was read is lost. Once a read of the round went through
// a process, one that finds none is ErrPeerViewLost, as is one whose every
// process went during it: the client exited between the first read and
// the read that confirms it, with the scan of all fd tables in between,
// and the peer the first read found is thrown away (task iu4; before it
// that answered a plain ErrPeerGone, silent and uncounted).
func (r *PeerResolver) read(views map[string]*netView, l *lookup) (PeerSockets, error) {
	socks, err := r.sockets(views, l.q)
	switch {
	case errors.Is(err, errNoView) && l.through:
		err = ErrPeerViewLost
	case errors.Is(err, errNoView):
		err = ErrPeerGone
	default:
		l.through = true
	}
	l.lost = errors.Is(err, ErrPeerViewLost)
	return socks, err
}

// goOn takes the round's next step and reports whether it may go on.
func (r *PeerResolver) goOn() bool {
	r.stopped = r.stopped || !r.step()
	return !r.stopped
}

// sockets returns the sockets at the other end of q's connection, read in
// the namespace it is in, through views. A read whose process went
// meanwhile (errViewGone) is made again through the next process view
// offers, which no longer is that one: q's own process, then its traced
// ancestors, at most once each (task st4). When every process offered went
// that way, the answer is ErrPeerViewLost, so the session can count the
// loss (task 2u4). When none is offered at all, it is errNoView, which
// read turns into a loss or a plain ErrPeerGone by what the round read
// before.
func (r *PeerResolver) sockets(views map[string]*netView, q PeerQuery) (PeerSockets, error) {
	lost := false
	for range 1 + maxKin {
		v := r.view(views, q)
		if v == nil {
			break
		}
		socks, err := r.readView(v, q)
		if !errors.Is(err, errViewGone) {
			return socks, err
		}
		lost = true
	}
	if lost {
		return PeerSockets{}, ErrPeerViewLost
	}
	return PeerSockets{}, errNoView
}

// readView is sockets' read through v, with the remote addresses
// remembered.
func (r *PeerResolver) readView(v *netView, q PeerQuery) (PeerSockets, error) {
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

// known answers l without a scan, if it can, as a scan would: that
// nobody held any of the sockets a moment ago, or with the holders of
// all of them, listeners found lately. It changes l only if it can. An
// answer with holders rests on one read of the tables, so pass takes it
// only if a second read leads to the same listeners (decision #49).
func (r *PeerResolver) known(l *lookup) bool {
	var holders []Holder
	var failed error
	for ino := range l.socks.Inodes {
		if err := r.failed.get(l.failKey(ino)); err != nil {
			failed = err
			continue
		}
		known, ok := r.listeners[ino]
		if !l.socks.Listener || !ok || !r.now().Before(known.until) || !r.hold(known.holders, ino) {
			return false
		}
		holders = addHolders(holders, known.holders)
	}
	if failed != nil && len(holders) > 0 {
		return false // one of them may have a holder by now
	}
	l.holders, l.err = holders, failed
	return true
}

// failKey is l's failure to find who holds the socket ino.
func (l *lookup) failKey(ino string) failKey {
	return failKey{l.q.PID, l.q.StartNS, "socket " + ino}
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
// from one pass over all processes' fd tables, each read once. Each
// holder is confirmed after its start time was read, as in socketOwners,
// with one more read for all its sockets.
func (r *PeerResolver) scan(inodes map[string]bool) (map[string][]Holder, error) {
	if len(inodes) == 0 {
		return nil, nil
	}
	r.scans++
	defer r.onScan()
	pids, err := r.p.PIDs()
	if err != nil {
		return nil, err
	}
	found := map[string][]Holder{}
	for _, pid := range pids {
		if !r.goOn() {
			return nil, nil
		}
		held := r.held(pid, inodes)
		if len(held) == 0 {
			continue
		}
		st, err := r.p.Stat(pid)
		if err != nil || st.StartNS == 0 {
			continue
		}
		for ino := range r.held(pid, held) {
			found[ino] = append(found[ino], Holder{PID: pid, StartNS: st.StartNS})
		}
	}
	return found, nil
}

// held is heldSockets, counting the read.
func (r *PeerResolver) held(pid uint32, inodes map[string]bool) map[string]bool {
	r.fdReads++
	return r.p.heldSockets(pid, inodes)
}

// settle answers l from a scan's holders and remembers them. A UDP peer's
// sockets are one peer only if the same processes hold each (SameHolders,
// decision #56); else which of them gets a datagram is not shown.
func (r *PeerResolver) settle(l *lookup, found map[string][]Holder) {
	managed := false
	var each [][]Holder
	for ino := range l.socks.Inodes {
		var apps []Holder
		for _, h := range found[ino] {
			if IsServiceManager(r.p.Exe(h.PID)) {
				managed = true
				continue
			}
			apps = append(apps, h)
		}
		if l.socks.Listener && len(apps) > 0 {
			bounded(r.listeners, maxListeners)[ino] = listener{apps, r.now().Add(listenerFor)}
		}
		each = append(each, apps)
		l.holders = addHolders(l.holders, apps)
	}
	if l.socks.SameHolders && !alike(each) {
		l.holders, l.err = nil, ErrPeerAmbiguous
		return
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

// alike reports whether every one of sets holds the same holders as the
// first.
func alike(sets [][]Holder) bool {
	for _, s := range sets[min(1, len(sets)):] {
		if len(s) != len(sets[0]) || len(addHolders(slices.Clone(sets[0]), s)) != len(sets[0]) {
			return false
		}
	}
	return true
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
