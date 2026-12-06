package correlate

import (
	"slices"
	"strings"

	"git.buetow.org/iormesh/internal/agentspool"
)

// Numbering by the agent's connection id (task 9u4, decisions.md #70).
//
// An HTTP record of ring version 9 may carry the per-JVM id of the
// connection object the request ran on. An id names one TCP connection
// as the library holds it, which a 4-tuple does not: after ephemeral
// port reuse the server's tally by ends would count another client
// process's earlier requests. So a request with an id is numbered by
// counting per (process, id) — the connection's requests in the order
// they completed — and the count may start before the session: it
// covers every request the ring holds, those from before the session
// (which get no event, but take their ordinal: countOld) and the
// session's own. That is sound only when the ring holds every request
// of the JVM: its agent was loaded at the JVM's start (Header.AtStart)
// and no other reader took from the ring (jvm.complete). Any other ring
// keeps the strict rule of whole (#62), as does a request with no id.

// idKey is a connection object as one JVM's agent numbered it.
type idKey struct {
	pid uint32
	id  uint64
}

// maxIDCounters bounds the counters a session keeps: a counter lives
// until its connection's close is purged, and one never tied to a
// kernel connection (its requests found none) would live for the
// session. Past the bound no new connection object is counted, and
// never again (idFull): a counter started late would pair wrongly.
const maxIDCounters = 1 << 18

// idSeq numbers a request of a ring that holds every request of its JVM
// by its connection's id, as its end saw it; 0 when it cannot be
// numbered soundly: no kernel connection to name it (the count goes on
// regardless), HTTP/2, a JVM that lost an HTTP record, a java.net.http
// request after a sendAsync (netHTTPNumbered), the first request that
// took several exchanges, an unordered record — each of which also stops
// the count of its connection, as a request left out would shift the
// ordinals of the later ones against the other end's.
func (j *JavaJoin) idSeq(v *jvm, conn string, r agentspool.HTTP) uint32 {
	x := j.conns
	k := idKey{v.pid, r.ConnID}
	n, known := x.idSeq[k]
	if !known {
		if x.idFull || len(x.idSeq) >= maxIDCounters {
			x.idFull = true
			return 0
		}
	}
	if conn != "" {
		x.tie(connKey{v.pid, conn}, k.id)
	}
	if n == seqStopped || r.Exchanges > 1 || r.Unordered || strings.HasPrefix(r.Version, "HTTP/2") ||
		httpLost(v.ring.Losses()) || !netHTTPNumbered(v, r) {
		x.idSeq[k] = seqStopped
		return 0
	}
	n++
	x.idSeq[k] = n
	if conn == "" {
		return 0
	}
	return n
}

// tie remembers that connection id id was found on kernel connection k,
// so purge forgets its counter with the connection.
func (x *connIndex) tie(k connKey, id uint64) {
	if !slices.Contains(x.idsOf[k], id) {
		x.idsOf[k] = append(x.idsOf[k], id)
	}
}

// countOld takes the ordinal of a request that completed before the
// session traced its process (it gets no event), when it has one to
// take: the ring holds every request of its JVM and the record has a
// connection id. Its kernel connection is looked up only to tie the
// counter to it, for the purge.
func (j *JavaJoin) countOld(h pendingHTTP) {
	r := h.rec
	if h.dns != nil || !h.v.complete || r.ConnID == 0 {
		return
	}
	j.idSeq(h.v, j.conns.lookup(h.v.pid, r.Local, r.Remote), r)
}
