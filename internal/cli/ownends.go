package cli

import (
	"net/netip"
	"time"

	"git.buetow.org/iormesh/internal/target"
)

const (
	// maxOwnEnds bounds the traced processes' ends remembered; the map is
	// emptied when it is full, which only costs lookups.
	maxOwnEnds = 4096
	// ownEndFor is how long an end is remembered. Both ends' records of a
	// new connection come close together. The close record takes an end
	// out, but it may be lost, and another process's connection may then
	// have the same addresses.
	ownEndFor = 5 * time.Second
)

// connEnd is one end of a connection: its network namespace, its own
// address and the other end's.
type connEnd struct {
	ns            uint32
	local, remote netip.AddrPort
}

// ownEnd is a traced process's end of a live connection: the lookup its
// record asked for, and when.
type ownEnd struct {
	q  target.PeerQuery
	at time.Time
}

// otherEnd remembers q's end, and returns the lookup that asked about the
// connection's other end, if a process the session traces has it. Then
// the two need no lookup: the kernel named both ends' owners. Both must
// be in one known namespace, since others may use the same addresses.
// (An accepted connection passed on to an untraced process, as
// SCM_RIGHTS can, stays its acceptor's here; such a worker is found
// only by a connection of its own.)
func (l *localFollow) otherEnd(q target.PeerQuery) (other target.PeerQuery, ok bool) {
	if q.NetNS == 0 {
		return other, false
	}
	now := l.now()
	end, found := l.ends[connEnd{q.NetNS, q.Remote, q.Local}]
	if found && now.Sub(end.at) < ownEndFor {
		_, ok = l.graph.traced(incarnation{end.q.PID, end.q.StartNS})
	}
	bounded(l.ends, maxOwnEnds)[connEnd{q.NetNS, q.Local, q.Remote}] = ownEnd{q, now}
	return end.q, ok
}

// endClosed forgets an end that closed: another connection may have its
// addresses next.
func (l *localFollow) endClosed(ns uint32, local, remote netip.AddrPort) {
	delete(l.ends, connEnd{ns, local, remote})
}
