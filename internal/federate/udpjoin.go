package federate

import (
	"cmp"
	"net/netip"
	"slices"

	"git.buetow.org/iormesh/internal/schema"
)

// UDP flows whose two ends two sessions traced (decision #65, task ws4).
// A UDP flow has no handshake and so no ISN pair: each session's
// correlator names the flow it saw by its (local, remote) address pair,
// and fuses the two only when it saw both ends mirror each other (a
// loopback flow, correlate/ipc.go). Another session of the same host that
// traced the other end reports it under a conn id of its own, so the build
// drew two sockets.
//
// The join below keeps the correlator's own rule and adds what the build
// can see across sessions: on one host (one network namespace, as
// foldSessions assumes) a flow's two ends carry the same address pair,
// each from its own side, so conn ids with the same unordered pair, each
// reported by a session of its own, whose activity lies within the window
// of each other's, are one flow. A conn id is never joined to another one
// its own session reported (a flow after a close that reused the tuple, or
// a flow the session itself left unfused), and a cluster in which two
// conn ids share a session stays unjoined: no tuple ties a UDP socket to
// its peer more firmly than this, so what is not unique is not guessed.

// udpDatagram says whether kind is a datagram call, whose events carry
// the flow's addresses.
func udpDatagram(kind string) bool {
	switch kind {
	case schema.KindSendto, schema.KindRecvfrom, schema.KindSendmsg,
		schema.KindRecvmsg, schema.KindSendmmsg, schema.KindRecvmmsg:
		return true
	}
	return false
}

// udpAcc is what one conn id's datagram events said of its flow.
type udpAcc struct {
	key         [2]netip.AddrPort // the flow's two ends, ordered; see flowKey
	conflict    bool              // events named more than one flow
	first, last uint64            // wall ns of the first and last datagram
	sessions    []string
}

// add folds one datagram event of session sess into the flow.
func (u *udpAcc) add(ev *schema.Event, sess string) {
	t, ok := eventTuple(&ev.Args)
	if !ok {
		return
	}
	key := flowKey(t)
	switch {
	case len(u.sessions) == 0: // the flow's first datagram
		u.key, u.first = key, ev.WallNS
	case u.key != key:
		u.conflict = true
	}
	u.first, u.last = min(u.first, ev.WallNS), max(u.last, ev.WallNS)
	if !slices.Contains(u.sessions, sess) {
		u.sessions = append(u.sessions, sess)
	}
}

// flowKey is the (local, remote) pair of one side as the unordered pair
// both sides share. A wildcard local address towards a loopback peer is
// the peer's own address (the correlator's flowLocal), as eventTuple
// keeps it when the event names none.
func flowKey(t [2]netip.AddrPort) [2]netip.AddrPort {
	if t[0].Addr().IsUnspecified() && t[1].Addr().IsLoopback() {
		t[0] = netip.AddrPortFrom(t[1].Addr(), t[0].Port())
	}
	if t[1].Compare(t[0]) < 0 {
		t[0], t[1] = t[1], t[0]
	}
	return t
}

// udpEnd is one host-local conn id of a UDP flow.
type udpEnd struct {
	host, connID string
	acc          *udpAcc
}

// udpJoins returns, for every UDP flow whose ends several sessions of one
// host reported under different conn ids, the conn id that stays (the
// smallest) and the others, its aliases.
func (c *collector) udpJoins(window uint64) map[LocalConn][]string {
	type group struct {
		host string
		key  [2]netip.AddrPort
	}
	groups := map[group][]udpEnd{}
	for k, a := range c.acc {
		// A TCP end has its own join; a conn id whose events named no
		// flow, or two, ties to nothing.
		if a.tcp || a.udp == nil || len(a.udp.sessions) == 0 || a.udp.conflict {
			continue
		}
		g := group{k.Host, a.udp.key}
		groups[g] = append(groups[g], udpEnd{k.Host, k.ConnID, a.udp})
	}
	joins := map[LocalConn][]string{}
	for _, ends := range groups {
		slices.SortFunc(ends, func(a, b udpEnd) int {
			return cmp.Or(cmp.Compare(a.acc.first, b.acc.first), cmp.Compare(a.connID, b.connID))
		})
		for len(ends) > 0 {
			n := udpCluster(ends, window)
			if keep, others, ok := udpUnique(ends[:n]); ok {
				joins[keep] = others
			}
			ends = ends[n:]
		}
	}
	return joins
}

// udpCluster is how many leading ends, sorted by first datagram, form one
// flow: each starts no later than window after the cluster's latest
// datagram so far, so the activity of two ends of one flow overlaps or
// nearly so, and a tuple reused long after is another flow.
func udpCluster(ends []udpEnd, window uint64) int {
	last := ends[0].acc.last
	n := 1
	for n < len(ends) && ends[n].acc.first <= last+window {
		last = max(last, ends[n].acc.last)
		n++
	}
	return n
}

// udpUnique returns the end that stays and the aliases of a cluster of
// two or more ends, none of whose sessions reported two of them.
func udpUnique(ends []udpEnd) (keep LocalConn, aliases []string, ok bool) {
	if len(ends) < 2 {
		return keep, nil, false
	}
	var seen []string
	for _, e := range ends {
		for _, s := range e.acc.sessions {
			if slices.Contains(seen, s) {
				return keep, nil, false
			}
			seen = append(seen, s)
		}
	}
	first := slices.MinFunc(ends, func(a, b udpEnd) int { return cmp.Compare(a.connID, b.connID) })
	for _, e := range ends {
		if e.connID != first.connID {
			aliases = append(aliases, e.connID)
		}
	}
	slices.Sort(aliases)
	return LocalConn{first.host, first.connID}, aliases, true
}

// joinUDP renames the aliases of every joined UDP flow to the kept id
// (after requalify, like renameAliases, so an alias follows the kept id's
// final name) and marks it fused: both ends are traced.
func joinUDP(joins map[LocalConn][]string, renames map[LocalConn]string, fused map[string]bool) {
	for keep, aliases := range joins {
		to := keep.ConnID
		if r, ok := renames[keep]; ok {
			to = r
		}
		for _, a := range aliases {
			renames[LocalConn{keep.Host, a}] = to
		}
		fused[to] = true
	}
}
