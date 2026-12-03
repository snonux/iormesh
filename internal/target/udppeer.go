package target

import (
	"fmt"
	"net/netip"
)

// A UDP socket's peer (decision #56). A datagram names neither its
// receiver, which the kernel's lookup picks with inputs the tables do not
// all show, nor, for long, its sender, whose port another socket may take
// as soon as it closes. Only connect() ties two UDP sockets: a connected
// socket sends to one end only and takes datagrams from it only, and its
// row shows that end. So a traced socket X, with its end L, and the
// remote end R of one of its datagram records have a proven peer only if
//  1. X is connected to R, and the socket the kernel hands X's datagrams
//     to is connected to L (a mirror, at any owned address), or
//  2. X is connected to R, and that socket is unconnected (a service), or
//  3. a socket bound at R is connected to X's end, and the kernel hands
//     its datagrams to X.
//
// Cases 2 and 3 need loopback or one address at both ends, as a closed TCP
// connection does (decision #45). Several sockets count as one peer when
// the same processes hold each (settle, the owner's answer in #56).

// errUDPUnconnected: neither of two UDP sockets is connected to the other,
// so nothing in the kernel ties them (decision #56).
var errUDPUnconnected = fmt.Errorf("%w: no connect ties the two UDP sockets", ErrPeerUnproven)

// unconnected reports whether the row s is of an unconnected socket, which
// shows no remote end.
func unconnected(s tcpSocket) bool {
	return s.remote.Port() == 0 && s.remote.Addr().IsUnspecified()
}

// udpFind is find for a UDP query: the sockets of q's peer, read in v's
// namespace, which X's own row shows to be X's (ownUDP).
func (v *netView) udpFind(q PeerQuery) (PeerSockets, error) {
	if q.Remote.Port() == 0 { // an ICMP ping socket's, or none
		return PeerSockets{}, ErrPeerGone
	}
	local, err := v.owns(q)
	if err != nil {
		return PeerSockets{}, err
	}
	if !local { // multicast and broadcast addresses are never owned
		return PeerSockets{}, ErrPeerRemote
	}
	if err := v.loadUDP(); err != nil {
		return PeerSockets{}, err
	}
	own := v.ownUDP(q)
	if len(own) == 0 {
		// X's record shows its socket; a read can leave out its row
		// (decision #49), so it is read once more before X counts as gone.
		return PeerSockets{}, readAgain{ErrPeerGone}
	}
	for _, s := range own {
		if s.remote == q.Remote {
			return v.fromX(q)
		}
	}
	for _, s := range own {
		if unconnected(s) {
			return v.toX(q)
		}
	}
	return PeerSockets{}, errUDPUnconnected // X is connected elsewhere
}

// loadUDP reads the namespace's UDP tables into v once. Two empty tables
// leave v.udp nil, so the next query of v reads them again; it finds no
// row of its own socket either way.
func (v *netView) loadUDP() error {
	if v.udp != nil {
		return nil
	}
	socks, err := v.p.udpSockets(v.pid)
	if err != nil {
		return err
	}
	v.udp = socks
	return nil
}

// ownUDP returns the rows at q's end L that q's process holds. A socket's
// inode is the whole kernel's, so they are of the namespace read.
func (v *netView) ownUDP(q PeerQuery) []tcpSocket {
	inodes := map[string]bool{}
	for _, s := range v.udp {
		if s.local == q.Local && s.inode != "0" {
			inodes[s.inode] = true
		}
	}
	if len(inodes) == 0 {
		return nil
	}
	held := v.p.heldSockets(q.PID, inodes)
	var own []tcpSocket
	for _, s := range v.udp {
		if s.local == q.Local && held[s.inode] {
			own = append(own, s)
		}
	}
	return own
}

// fromX answers cases 1 and 2: X is connected to R. A socket at L
// connected to R that X does not hold is another sender to R, whose
// datagrams the mirror takes as well: ambiguous.
func (v *netView) fromX(q PeerQuery) (PeerSockets, error) {
	twins := map[string]bool{}
	for _, s := range v.udp {
		if s.local == q.Local && s.remote == q.Remote {
			twins[s.inode] = true
		}
	}
	if len(v.p.heldSockets(q.PID, twins)) != len(twins) {
		return PeerSockets{}, ErrPeerAmbiguous
	}
	top := receivers(v.udp, q.Local, q.Remote)
	switch {
	case len(top) == 0:
		return PeerSockets{}, ErrPeerGone
	case !unconnected(top[0]): // all of top score alike: case 1
	case !oneHost(q.Remote.Addr(), q.Local.Addr()):
		return PeerSockets{}, ErrPeerUnproven
	case q.Remote.Addr().Is4() && dualStackOnly(top):
		return PeerSockets{}, ErrPeerUnproven // it may be IPv6-only
	}
	if err := v.natFree(q, q.Local); err != nil {
		return PeerSockets{}, err
	}
	return peerSockets(top), nil
}

// natFree returns nil if NAT is ruled out for the flow between the ends
// local and q's remote one (notTranslated, decision #56), else why not. A
// failure is remembered for q's process and that flow, as closedHere's.
func (v *netView) natFree(q PeerQuery, local netip.AddrPort) error {
	q.Local = local
	key := failKey{q.PID, q.StartNS, "udp " + local.String() + " " + q.Remote.String()}
	if err := v.failed.get(key); err != nil {
		return err
	}
	err := v.p.notTranslated(v.pid, q, v.bootNow())
	v.failed.put(key, err)
	return err
}

// toX answers case 3: X is unconnected, and each socket bound at R that is
// connected to X's end, or to X's port where X is bound to a wildcard, is
// the peer if the kernel hands its datagrams to X: every socket it scores
// best for them is X's. X's own record of a datagram with R proves that a
// dual-stack X is not IPv6-only.
func (v *netView) toX(q PeerQuery) (PeerSockets, error) {
	var peers []tcpSocket
	var err error = errUDPUnconnected
	for _, s := range v.udp {
		if s.local != q.Remote || unconnected(s) || !towards(s.remote, q.Local) {
			continue
		}
		owned, oerr := v.owns(PeerQuery{Local: q.Remote, Remote: s.remote})
		switch {
		case oerr != nil:
			return PeerSockets{}, oerr
		case !owned || !oneHost(q.Remote.Addr(), s.remote.Addr()) || !v.allX(q, receivers(v.udp, q.Remote, s.remote)):
			err = ErrPeerUnproven
		default:
			// The flow's end at X is the one the client is connected to.
			if nerr := v.natFree(q, s.remote); nerr != nil {
				err = nerr
				continue
			}
			peers = append(peers, s)
		}
	}
	if len(peers) == 0 {
		return PeerSockets{}, err
	}
	return peerSockets(peers), nil
}

// towards reports whether a socket connected to dst sends to the socket
// bound at end: its end, or a wildcard of its port.
func towards(dst, end netip.AddrPort) bool {
	return dst == end || (end.Addr().IsUnspecified() && dst.Port() == end.Port())
}

// allX reports whether every socket of top is one q's process holds.
func (v *netView) allX(q PeerQuery, top []tcpSocket) bool {
	inodes := peerSockets(top).Inodes
	return len(top) > 0 && len(v.p.heldSockets(q.PID, inodes)) == len(inodes)
}

// oneHost reports whether a datagram between the addresses a and b stays
// on the host: a is loopback, or both are one address (decision #45's rule
// for a closed TCP connection). A link-local address is never enough.
func oneHost(a, b netip.Addr) bool {
	if isLinkLocal(a) || isLinkLocal(b) {
		return false
	}
	return a.IsLoopback() || a == b
}

// dualStackOnly reports whether all of top are IPv6 wildcards, which an
// IPv4 datagram reaches only if they are not IPv6-only, which the table
// does not show.
func dualStackOnly(top []tcpSocket) bool {
	for _, s := range top {
		if !s.v6 || !s.local.Addr().IsUnspecified() {
			return false
		}
	}
	return true
}

// peerSockets is the peer's sockets, rows; several are one peer only if
// the same processes hold each.
func peerSockets(rows []tcpSocket) PeerSockets {
	inodes := map[string]bool{}
	for _, s := range rows {
		inodes[s.inode] = true
	}
	return PeerSockets{Inodes: inodes, SameHolders: true}
}

// receivers returns the rows the kernel scores best for a datagram from
// src to dst (__udp4_lib_lookup, __udp6_lib_lookup, Linux 5.14): first the
// sockets bound to dst's address; only if none matches, the wildcard
// ones. Rows of one score are equal as far as the tables show: the kernel
// picks among them by the CPU a socket last received on, or a
// SO_REUSEPORT group's hash.
func receivers(socks []tcpSocket, src, dst netip.AddrPort) []tcpSocket {
	if top := bestScored(socks, src, dst, dst.Addr()); len(top) > 0 {
		return top
	}
	if dst.Addr().Is4() {
		return bestScored(socks, src, dst, netip.IPv4Unspecified())
	}
	return bestScored(socks, src, dst, netip.IPv6Unspecified())
}

// bestScored returns the rows bound to bound, at dst's port, with the best
// udpScore.
func bestScored(socks []tcpSocket, src, dst netip.AddrPort, bound netip.Addr) []tcpSocket {
	best := -1
	var top []tcpSocket
	for _, s := range socks {
		score := udpScore(s, src, dst, bound)
		if score < 0 || score < best {
			continue
		}
		if score > best {
			best, top = score, nil
		}
		top = append(top, s)
	}
	return top
}

// udpScore is compute_score as far as a row shows it, -1 for no match: a
// socket connected to src scores above any other (IPv4 +4 each for its
// address and port, IPv6 +1 each), one connected elsewhere never matches;
// for an IPv4 datagram an IPv4 socket scores 2, a dual-stack one 1 (an
// IPv6-only one, which the row does not show, never matches). A matching
// device adds the same to all, and the CPU's point is not shown.
func udpScore(s tcpSocket, src, dst netip.AddrPort, bound netip.Addr) int {
	if s.local.Port() != dst.Port() {
		return -1
	}
	addr, score := s.local.Addr(), 0
	switch v4 := dst.Addr().Is4(); {
	case !v4 && !s.v6:
		return -1
	case !v4 && addr != bound:
		return -1
	case v4 && addr != bound && !(s.v6 && bound.IsUnspecified() && addr == netip.IPv6Unspecified()):
		return -1
	case v4 && s.v6:
		score = 1
	case v4:
		score = 2
	}
	if !unconnected(s) {
		if s.remote != src {
			return -1
		}
		score += 8
	}
	return score
}
