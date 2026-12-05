package cli

import (
	"net/netip"
	"time"

	"git.buetow.org/iormesh/internal/target"
	"git.buetow.org/iormesh/internal/types"
)

// Following a traced process's UDP peers (decision #56). The triggers are
// its own socket address records (sockaddr.c); the resolver decides
// whether a connect ties the flow to a peer (target, udppeer.go).

const (
	// udpFlowFor is how long one UDP flow is not asked about again, and
	// maxUDPFlows bounds the flows remembered: a busy socket costs one map
	// lookup per record, not a lookup per datagram.
	udpFlowFor  = 5 * time.Second
	maxUDPFlows = 4096
)

// The address families and the datagram socket type of the records.
const (
	afInet     = 2
	afInet6    = 10
	sockDgramT = 2
)

// udpFlow is one UDP flow of one traced process: its incarnation, its own
// end and the other one.
type udpFlow struct {
	p             incarnation
	local, remote netip.AddrPort
}

// datagram queues the lookup of the UDP flow r names, if r is a datagram
// call's or a connect's of a traced process on an inet datagram socket.
// The other end is the call's address argument (a send's destination, a
// receive's source), else the socket's connected one. A port of 0 (an
// ICMP ping socket's), a multicast or broadcast end and an unknown process
// start nothing; nor does a flow asked about within udpFlowFor.
func (s *session) datagram(r *types.SockAddrEvent) {
	if s.local == nil || r.SockType != sockDgramT || !udpCall(r.TraceId) {
		return
	}
	local := sockEnd(r.Family, r.LocalAddr, r.LocalPort)
	remote := sockEnd(r.ArgFamily, r.ArgAddr, r.ArgPort)
	if !remote.IsValid() {
		remote = sockEnd(r.Family, r.RemoteAddr, r.RemotePort)
	}
	if !local.IsValid() || !unicastEnd(remote) {
		return
	}
	p := s.whose(r.Pid, r.Time)
	if r.Pid == 0 || p.start == 0 || !s.local.flowDue(udpFlow{p, local, remote}) {
		return
	}
	s.local.finder.find(target.PeerQuery{PID: p.pid, StartNS: p.start, Local: local, Remote: remote,
		BootNS: r.Time, UDP: true, Connect: r.TraceId == types.SYS_EXIT_CONNECT})
}

// udpCall reports whether id is the exit of a call whose socket address
// record names a UDP flow: a datagram's, or a connect's.
func udpCall(id types.TraceId) bool {
	switch id {
	case types.SYS_EXIT_SENDTO, types.SYS_EXIT_RECVFROM, types.SYS_EXIT_SENDMSG, types.SYS_EXIT_RECVMSG,
		types.SYS_EXIT_SENDMMSG, types.SYS_EXIT_RECVMMSG, types.SYS_EXIT_CONNECT:
		return true
	}
	return false
}

// sockEnd decodes one inet address of a socket address record; an
// IPv4-mapped IPv6 one is unmapped, as the resolver's tables are. Another
// family yields an invalid one.
func sockEnd(family uint32, addr [types.TCP_ADDR_LEN]byte, port uint32) netip.AddrPort {
	switch family {
	case afInet:
		return netip.AddrPortFrom(netip.AddrFrom4([4]byte(addr[:4])), uint16(port))
	case afInet6:
		return netip.AddrPortFrom(netip.AddrFrom16(addr).Unmap(), uint16(port))
	}
	return netip.AddrPort{}
}

// unicastEnd reports whether a is one end of a unicast flow: a port and an
// address that is neither unspecified, multicast nor the limited
// broadcast. A subnet's broadcast address is left to the resolver, which
// finds no namespace owns it.
func unicastEnd(a netip.AddrPort) bool {
	addr := a.Addr()
	return a.IsValid() && a.Port() != 0 && !addr.IsUnspecified() && !addr.IsMulticast() &&
		addr != netip.AddrFrom4([4]byte{255, 255, 255, 255})
}

// flowDue reports whether f is to be asked about now, and notes it so.
func (l *localFollow) flowDue(f udpFlow) bool {
	now := l.now()
	if at, ok := l.flows[f]; ok && now.Sub(at) < udpFlowFor {
		return false
	}
	bounded(l.flows, maxUDPFlows)[f] = now
	return true
}
