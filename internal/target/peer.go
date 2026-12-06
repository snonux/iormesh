package target

import (
	"errors"
	"fmt"
	"net/netip"
	"os"
)

// Why a PeerResult names no process. None is a failure of the session: the
// connection only stays unresolved (decision #45, never guess).
var (
	// ErrPeerRemote: the other end's address is not one the traced
	// process's network namespace provably owns.
	ErrPeerRemote = errors.New("target: the peer's address is not local")
	// ErrPeerUnproven: the address is local, but the connection may go
	// through NAT, a proxy or another namespace.
	ErrPeerUnproven = errors.New("target: not proven to end in this network namespace")
	// ErrPeerAmbiguous: equally good listeners of different users, or rows
	// with the peer's ends that are not shown to be one socket's
	// (sameSocket).
	ErrPeerAmbiguous = errors.New("target: more than one listener may own the connection")
	// ErrPeerGone: the traced process, the peer's socket or its holder is
	// not there (any more), or no process holds it (a kernel socket).
	ErrPeerGone = errors.New("target: no process holds the peer's socket")
	// errViewGone: the process a netView reads through exited, or left
	// the namespace, before or during the read, so the read proves
	// nothing. The resolver then reads through the next process that is
	// in the namespace (PeerResolver.sockets): a client that connects and
	// exits within milliseconds, curl forked for one HTTP call, often goes
	// while the lookup of its connection reads its tables (task st4).
	errViewGone = fmt.Errorf("%w: the process read through has gone", ErrPeerGone)
	// errNoView: no process is there to read the connection's namespace
	// through. It never leaves the resolver: PeerResolver.read answers a
	// plain ErrPeerGone if the round had read nothing through a process
	// yet (the process exited before the lookup began), else
	// ErrPeerViewLost.
	errNoView = fmt.Errorf("%w: no process to read through", ErrPeerGone)
	// ErrPeerViewLost: every process the connection's tables could be read
	// through exited while the lookup ran, during a read (task 2u4) or
	// between its reads (task iu4), so its peer was not looked up, or was
	// found and not confirmed (decision #45). It is an ErrPeerGone, but
	// the session counts and names it instead of staying silent: the
	// connection may well have had a local peer to follow. A process that
	// had exited before the lookup began is not one: plain ErrPeerGone.
	ErrPeerViewLost = fmt.Errorf("%w: every process that could read its connection exited", ErrPeerGone)
)

// maxKin is how many ancestors a PeerQuery names.
const maxKin = 3

// PeerQuery is one TCP connection of a traced process, as its state
// records name it, whose local peer is wanted.
type PeerQuery struct {
	// PID and StartNS are the traced process.
	PID     uint32
	StartNS uint64
	// NetNS is the inode of the network namespace the socket is in, as its
	// record names it (types.TcpStateEvent.Netns); 0 is unknown, for a
	// connection open before the session. Only that namespace decides.
	NetNS uint32
	// Kin are traced ancestors of the process, nearest first; the unused
	// ones are zero. When the process is gone, the namespace is read
	// through one of them that is in it. An array keeps PeerQuery a map
	// key.
	Kin [maxKin]Holder
	// Local is the traced process's end, Remote the peer's.
	Local, Remote netip.AddrPort
	// Inbound: the peer connected to the traced process.
	Inbound bool
	// BootNS is the boot-clock time of the record that showed the
	// connection established, 0 if unknown (conntrackFresh). For UDP it
	// is the datagram record's.
	BootNS uint64
	// UDP: the query is a UDP socket's, X's, whose datagram record names
	// Remote (decision #56, udppeer.go). Inbound means nothing for it:
	// which end connected is read from the tables.
	UDP bool
	// Connect: the UDP record was a connect, so no datagram may have moved
	// yet, and conntrack may have no entry for the flow (notTranslated). The
	// finder looks such a flow up again while it is not proven.
	Connect bool
}

// netView is one read of a network namespace's addresses and TCP sockets,
// through the /proc/<pid>/net of a process in it. That shows the
// namespace of the thread group's leader, as /proc/<pid>/ns/net does; a
// process is only read through while both name ns. Many connections of
// that namespace are answered from the view (sockets) at the cost of one
// read. It lasts for one pass of a round and is never kept: an address
// that moved away must count as it does now (decision #45).
type netView struct {
	p       ProcFS
	pid     uint32
	startNS uint64
	ns      string
	// failed remembers that NAT was not ruled out (closedHere).
	failed *failures
	// bootNow is the boot clock (notTranslated).
	bootNow func() uint64
	// addrs are the addresses the namespace owns, besides loopback ones;
	// nil until the first lookup of one. ends indexes socks by both
	// ends, and twice are those whose rows may be several sockets'
	// (sameSocket); nil until the sockets are first needed, which a
	// remote peer's lookup never does.
	addrs *ownedAddrs
	socks []tcpSocket
	ends  map[[2]netip.AddrPort]tcpSocket
	twice map[[2]netip.AddrPort]bool
	// udp are the namespace's UDP sockets, nil until a UDP query needs
	// them (udppeer.go).
	udp []tcpSocket
}

// valid reports whether the process v reads through still is the one it
// was, and in the namespace v is of.
func (v *netView) valid() bool {
	return v.p.incarnation(v.pid, v.startNS) && v.p.netNS(v.pid) == v.ns
}

// netNS names the network namespace of pid's thread group leader
// ("net:[inode]"), "" if unreadable.
func (p ProcFS) netNS(pid uint32) string {
	ns, err := os.Readlink(p.path(pid, "ns/net"))
	if err != nil {
		return ""
	}
	return ns
}

// PeerSockets are the sockets at the other end of a connection.
type PeerSockets struct {
	Inodes map[string]bool
	// Listener says they listen for the connection, which is closed or
	// not accepted yet; else there is one, the connection's live end, or
	// for UDP the sockets SameHolders names.
	Listener bool
	// SameHolders: the sockets are a UDP peer's, and several are one peer
	// only if the same processes hold each (decision #56).
	SameHolders bool
}

// sockets returns the sockets at the other end of q's connection, which
// must be one of v's namespace, when that end is proven to be there
// (decision #45). While the connection lives, its other end is the only
// proof of who serves it: a child forked for it, or an old instance
// beside a new one that listens, holds it and not the listener. An
// outbound connection that is closed, or not accepted yet, leads to its
// listener; a closed inbound one to nobody. A read can leave out a row of
// a socket that exists throughout, so the resolver names no process on
// one read alone (decision #49): it reads again after the search for the
// holders, or before it takes a listener's remembered ones, and once more
// for a read that contradicts itself (readAgain).
func (v *netView) sockets(q PeerQuery) (PeerSockets, error) {
	q.Local, q.Remote = unmapped(q.Local), unmapped(q.Remote)
	if !q.Local.IsValid() || !q.Remote.IsValid() || q.Local == q.Remote {
		return PeerSockets{}, ErrPeerGone // unknown, or a socket connected to itself
	}
	if !v.valid() {
		return PeerSockets{}, errViewGone
	}
	socks, err := v.find(q)
	// What was read through v.pid may be another namespace's if the pid
	// was reused, or its process moved or exited, meanwhile.
	if !v.valid() {
		return PeerSockets{}, errViewGone
	}
	return socks, err
}

// find is sockets without the checks of v. A UDP query has rules of its
// own (udpFind).
func (v *netView) find(q PeerQuery) (PeerSockets, error) {
	if q.UDP {
		return v.udpFind(q)
	}
	// First: most peers are remote, and this is the cheapest answer.
	local, err := v.owns(q)
	if err != nil {
		return PeerSockets{}, err
	}
	if !local {
		return PeerSockets{}, ErrPeerRemote
	}
	if err := v.loadSockets(); err != nil {
		return PeerSockets{}, err
	}
	if q.NetNS == 0 && !v.holdsOwnEnd(q) {
		return PeerSockets{}, ErrPeerGone
	}
	key := [2]netip.AddrPort{q.Remote, q.Local}
	mirror, found := v.ends[key]
	switch {
	case v.twice[key]:
		return PeerSockets{}, ErrPeerAmbiguous
	case found && mirror.inode != "0":
		return PeerSockets{Inodes: map[string]bool{mirror.inode: true}}, nil
	case !found && v.liveHere(q):
		return PeerSockets{}, missedRow(q)
	case q.Inbound: // closed: at most a TIME_WAIT entry nobody holds
		return PeerSockets{}, ErrPeerGone
	case isLinkLocal(q.Remote.Addr()): // which link a listener is on is not shown
		return PeerSockets{}, ErrPeerUnproven
	case !found:
		if err := v.closedHere(q); err != nil {
			return PeerSockets{}, err
		}
	}
	inodes, err := pickListener(v.socks, q.Remote, found, mirror.v6)
	return PeerSockets{Inodes: inodes, Listener: true}, err
}

// readAgain is the error of a read that contradicts itself (liveHere): it
// wraps the lookup's reason, and the resolver reads the tables once more
// before it gives that reason (decision #49, amended by task xr4).
type readAgain struct{ error }

func (e readAgain) Unwrap() error { return e.error }

// missedRow is why q has no peer when its read listed q's own end as
// established but left out the other: the client is gone inbound, the
// peer not proven outbound, unless another read shows the other end.
func missedRow(q PeerQuery) error {
	if q.Inbound {
		return readAgain{ErrPeerGone}
	}
	return readAgain{ErrPeerUnproven}
}

// liveHere reports whether v lists q's own end as established and q's
// connection did not leave the host: its remote address is loopback, or
// both ends have one address (closedHere). Its other end is then a socket
// of the namespace while it lives, unless NAT put it elsewhere, so a read
// that leaves it out has most likely left out a row: the kernel resumes
// each read call within a hash bucket and skips a row there if a socket
// before it closed meanwhile. Under NAT the one read more finds nothing,
// and the reason stays.
func (v *netView) liveHere(q PeerQuery) bool {
	own, ok := v.ends[[2]netip.AddrPort{q.Local, q.Remote}]
	return ok && own.state == tcpEstablishedState &&
		(q.Remote.Addr().IsLoopback() || q.Local.Addr() == q.Remote.Addr())
}

// holdsOwnEnd reports whether v's process, q's own, holds the socket that
// v lists as q's end of its connection. Socket inodes are the whole
// kernel's, so the connection then is one of v's namespace.
func (v *netView) holdsOwnEnd(q PeerQuery) bool {
	own := v.ends[[2]netip.AddrPort{q.Local, q.Remote}]
	return own.inode != "" && own.inode != "0" && v.p.holdsSocket(q.PID, map[string]bool{own.inode: true})
}

// owns reports whether the namespace owns q's remote address: a loopback
// address, or one its kernel lists as its own (ownedAddrs.owns). That is
// needed, but no proof that q's connection ended here.
func (v *netView) owns(q PeerQuery) (bool, error) {
	if q.Remote.Addr().IsLoopback() {
		return true, nil
	}
	if v.addrs == nil {
		addrs, err := v.p.ownAddrs(v.pid)
		if err != nil {
			return false, err
		}
		v.addrs = addrs
	}
	return v.addrs.owns(q.Local.Addr(), q.Remote.Addr()), nil
}

func (v *netView) loadSockets() error {
	if v.ends != nil {
		return nil
	}
	socks, err := v.p.tcpSockets(v.pid)
	if err != nil {
		return err
	}
	v.socks, v.ends = socks, make(map[[2]netip.AddrPort]tcpSocket, len(socks))
	v.twice = map[[2]netip.AddrPort]bool{}
	for _, s := range socks {
		key := [2]netip.AddrPort{s.local, s.remote}
		if seen, ok := v.ends[key]; ok && !sameSocket(seen, s) {
			v.twice[key] = true
		}
		v.ends[key] = s
	}
	return nil
}

// sameSocket reports whether two rows of one view are one socket's: they
// are equal and have an inode. The kernel can list a socket twice if
// others are added while its table is read. Any other rows with the same
// ends may be two sockets, and which is the peer is never guessed
// (decision #49).
func sameSocket(a, b tcpSocket) bool {
	return a == b && a.inode != "0"
}

// closedHere returns nil if q's connection, whose other end is not among
// v's sockets, was one that ended in this namespace and is closed by now.
// One still established must have its other end somewhere else (over
// loopback, or one address, find took it for a row left out). A closed
// one leaves no such trace. Then owning its remote address is not
// enough: a device-bound socket, a VRF or a policy rule may have sent it
// to another host with that address. Loopback never leaves the host, and
// neither does a connection with one address at both ends: another host
// would send its replies to itself. NAT has to be ruled out too, which
// reads conntrack's table. That it was not is remembered for q's process
// and server. A live connection is always judged anew.
func (v *netView) closedHere(q PeerQuery) error {
	own, ok := v.ends[[2]netip.AddrPort{q.Local, q.Remote}]
	if ok && own.state == tcpEstablishedState {
		return ErrPeerUnproven
	}
	if !q.Remote.Addr().IsLoopback() && q.Local.Addr() != q.Remote.Addr() {
		return ErrPeerUnproven
	}
	key := failKey{q.PID, q.StartNS, q.Remote.String()}
	if err := v.failed.get(key); err != nil {
		return err
	}
	err := v.p.notTranslated(v.pid, q, v.bootNow())
	v.failed.put(key, err)
	return err
}

// pickListener returns the sockets listening for dst that the kernel
// prefers (bindRank). With the connection's other end at hand (proven),
// only listeners of its address family count: an accepted socket has its
// listener's. Equal listeners are a SO_REUSEPORT group, which one user
// must own; otherwise (one bound to a device, say, which the table does
// not show) the owner is ambiguous.
func pickListener(socks []tcpSocket, dst netip.AddrPort, proven, v6 bool) (map[string]bool, error) {
	best, uid := -1, ""
	var inodes map[string]bool
	ambiguous := false
	for _, s := range socks {
		rank := bindRank(s, dst)
		if rank < 0 || (proven && s.v6 != v6) || (best >= 0 && rank > best) {
			continue
		}
		if best < 0 || rank < best {
			best, uid, ambiguous, inodes = rank, s.uid, false, map[string]bool{}
		}
		ambiguous = ambiguous || s.uid != uid
		inodes[s.inode] = true
	}
	switch {
	case ambiguous:
		return nil, ErrPeerAmbiguous
	case len(inodes) == 0:
		return nil, ErrPeerGone
	}
	return inodes, nil
}

// bindRank is how well the socket s listens for dst, lower is better, in
// the order of the kernel's lookup: an exact bind before a wildcard,
// and within each an IPv4 socket before a dual-stack one. -1: not at all.
// An IPv6-only wildcard looks the same as a dual-stack one; it counts
// only where no IPv4 socket listens, and then a connection that was
// established cannot have ended anywhere else.
func bindRank(s tcpSocket, dst netip.AddrPort) int {
	if s.state != tcpListen || s.local.Port() != dst.Port() {
		return -1
	}
	rank := 0
	switch addr := s.local.Addr(); {
	case addr == dst.Addr():
	case addr == netip.IPv4Unspecified() && dst.Addr().Is4() && !s.v6,
		addr == netip.IPv6Unspecified() && s.v6:
		rank = 2
	default:
		return -1
	}
	if s.v6 && dst.Addr().Is4() {
		rank++
	}
	return rank
}

// incarnation reports whether pid is the process that started at startNS;
// an unknown start time is no proof of it.
func (p ProcFS) incarnation(pid uint32, startNS uint64) bool {
	st, err := p.Stat(pid)
	return err == nil && startNS != 0 && st.StartNS == startNS
}

// unmapped gives an IPv4-mapped IPv6 address (a dual-stack socket's) its
// IPv4 form, the one both ends of a connection share.
func unmapped(a netip.AddrPort) netip.AddrPort {
	return netip.AddrPortFrom(a.Addr().Unmap(), a.Port())
}
