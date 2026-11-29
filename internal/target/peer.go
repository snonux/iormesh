package target

import (
	"errors"
	"fmt"
	"net/netip"
	"os"
)

// Why LocalPeer names no process. None is a failure of the session: the
// connection only stays unresolved (decision #45, never guess).
var (
	// ErrPeerRemote: the other end's address is not one the traced
	// process's network namespace provably owns.
	ErrPeerRemote = errors.New("target: the peer's address is not local")
	// ErrPeerUnproven: the address is local, but the connection may go
	// through NAT, a proxy or another namespace.
	ErrPeerUnproven = errors.New("target: not proven to end in this network namespace")
	// ErrPeerAmbiguous: equally good listeners of different users.
	ErrPeerAmbiguous = errors.New("target: more than one listener may own the connection")
	// ErrPeerGone: the traced process, the peer's socket or its holder is
	// not there (any more), or no process holds it (a kernel socket).
	ErrPeerGone = errors.New("target: no process holds the peer's socket")
)

// PeerQuery is one TCP connection of a traced process, as its state
// records name it, whose local peer is wanted.
type PeerQuery struct {
	// PID and StartNS are the traced process: its network namespace is
	// the one that decides, and only while it is that incarnation.
	PID     uint32
	StartNS uint64
	// Local is the traced process's end, Remote the peer's.
	Local, Remote netip.AddrPort
	// Inbound: the peer connected to the traced process.
	Inbound bool
}

// NetView is one read of a network namespace's addresses and TCP sockets
// through a traced process's /proc/<pid>/net. Many connections seen in
// that namespace are answered from it (Sockets) at the cost of one read.
// It is meant for one round of lookups and never kept: an address that
// was added or moved away must count as it does now (decision #45).
type NetView struct {
	p       ProcFS
	pid     uint32
	startNS uint64
	// addrs are the addresses the namespace owns, besides loopback ones;
	// nil until the first lookup of one. ends indexes socks by both
	// ends; nil until the sockets are first needed, which a remote
	// peer's lookup never does.
	addrs map[netip.Addr]bool
	socks []tcpSocket
	ends  map[[2]netip.AddrPort]tcpSocket
}

// NetView returns a view, read on demand, of the network namespace of pid
// while it is the process that started at startNS.
func (p ProcFS) NetView(pid uint32, startNS uint64) *NetView {
	return &NetView{p: p, pid: pid, startNS: startNS}
}

// NetNS names pid's network namespace ("net:[inode]"), "" if unreadable.
func (p ProcFS) NetNS(pid uint32) string {
	ns, err := os.Readlink(p.path(pid, "ns/net"))
	if err != nil {
		return ""
	}
	return ns
}

// LocalPeer returns the processes at the other end of q's connection when
// that end is proven to be on this host: the holders (SocketHolders) of
// the sockets a fresh view finds (NetView.Sockets).
func (p ProcFS) LocalPeer(q PeerQuery) ([]Holder, error) {
	inodes, err := p.NetView(q.PID, q.StartNS).Sockets(q)
	if err != nil {
		return nil, err
	}
	return p.SocketHolders(inodes)
}

// Sockets returns the inodes of the sockets at the other end of q's
// connection, which must be one of v's namespace, when that end is
// proven to be there (decision #45). For an outbound connection they are
// the listener's that accepts it, so a closed connection can still name
// its server; for an inbound one, the client's live socket's.
func (v *NetView) Sockets(q PeerQuery) (map[string]bool, error) {
	q.Local, q.Remote = unmapped(q.Local), unmapped(q.Remote)
	if !q.Local.IsValid() || !q.Remote.IsValid() || q.Local == q.Remote {
		return nil, ErrPeerGone // unknown, or a socket connected to itself
	}
	if !v.p.incarnation(v.pid, v.startNS) {
		return nil, ErrPeerGone
	}
	inodes, err := v.find(q)
	// What was read through v.pid may be another namespace's if the pid
	// was reused meanwhile.
	if !v.p.incarnation(v.pid, v.startNS) {
		return nil, ErrPeerGone
	}
	return inodes, err
}

// find is Sockets without the incarnation checks.
func (v *NetView) find(q PeerQuery) (map[string]bool, error) {
	// First: most peers are remote, and this is the cheapest answer.
	local, err := v.owns(q.Remote.Addr())
	if err != nil {
		return nil, err
	}
	if !local {
		return nil, ErrPeerRemote
	}
	if err := v.loadSockets(); err != nil {
		return nil, err
	}
	mirror, found := v.ends[[2]netip.AddrPort{q.Remote, q.Local}]
	if q.Inbound {
		// A closed client leaves at most a TIME_WAIT entry nobody holds.
		if !found || mirror.inode == "0" {
			return nil, ErrPeerGone
		}
		return map[string]bool{mirror.inode: true}, nil
	}
	if !found {
		if err := v.closedHere(q); err != nil {
			return nil, err
		}
	}
	return pickListener(v.socks, q.Remote, found, mirror.v6)
}

// owns reports whether the namespace owns addr: a loopback address, or
// one its kernel lists as its own.
func (v *NetView) owns(addr netip.Addr) (bool, error) {
	if addr.IsLoopback() {
		return true, nil
	}
	if v.addrs == nil {
		addrs, err := v.p.ownAddrs(v.pid)
		if err != nil {
			return false, err
		}
		v.addrs = addrs
	}
	return v.addrs[addr], nil
}

func (v *NetView) loadSockets() error {
	if v.ends != nil {
		return nil
	}
	socks, err := v.p.tcpSockets(v.pid)
	if err != nil {
		return err
	}
	v.socks, v.ends = socks, make(map[[2]netip.AddrPort]tcpSocket, len(socks))
	for _, s := range socks {
		v.ends[[2]netip.AddrPort{s.local, s.remote}] = s
	}
	return nil
}

// closedHere returns nil if q's connection, whose other end is not among
// v's sockets, was one that ended in this namespace and is closed by now.
// One still established must have its other end somewhere else. A closed
// one leaves no such trace, so NAT has to be ruled out instead.
func (v *NetView) closedHere(q PeerQuery) error {
	own, ok := v.ends[[2]netip.AddrPort{q.Local, q.Remote}]
	if ok && own.state == tcpEstablishedState {
		return ErrPeerUnproven
	}
	return v.p.notTranslated(v.pid, q)
}

// SocketHolders returns the processes holding one of the sockets inodes,
// each with its start time (Holder), never a service manager
// (ErrManagerOnly when only one holds them). It reads every process's fd
// table. What of them may be adopted is the session's decision.
func (p ProcFS) SocketHolders(inodes map[string]bool) ([]Holder, error) {
	holders, err := p.socketOwners(inodes)
	if err != nil {
		return nil, err
	}
	var apps []Holder
	for _, h := range holders {
		if !IsServiceManager(p.Exe(h.PID)) {
			apps = append(apps, h)
		}
	}
	switch {
	case len(apps) > 0:
		return apps, nil
	case len(holders) > 0:
		return nil, fmt.Errorf("%w (its service is not running)", ErrManagerOnly)
	}
	return nil, ErrPeerGone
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
