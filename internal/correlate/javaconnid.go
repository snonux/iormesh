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
// counting per (ring, id) — the connection's requests in the order
// they completed — and the count may start before the session: it
// covers every request the ring holds, those from before the session
// (which get no event, but take their ordinal: countOld) and the
// session's own. That is sound only when the ring holds every request
// of the JVM: its agent was loaded at the JVM's start (Header.AtStart)
// and no other reader took from the ring (jvm.complete). Any other ring
// keeps the strict rule of whole (#62), as does a request with no id.

// ringKey names the ring a connection id belongs to: its process's pid
// and start (the incarnation), and the ring's creation stamp. An id
// means something only inside its ring — every agent numbers its
// connection objects from 1 — so a later JVM under the same pid must
// not continue an earlier one's counts (task lu4, the review of 9u4:
// keyed by pid alone, a restarted JVM's requests took ordinals too high
// and paired with the wrong ones of the other end). An accepted ring's
// start is never 0 (isTraced); the creation stamp tells a second ring of
// one incarnation, which replaces the first (accept), from it.
type ringKey struct {
	pid            uint32
	start, created uint64
}

// idKey is a connection object as one JVM's agent numbered it.
type idKey struct {
	ring ringKey
	id   uint64
}

func (v *jvm) ringKey() ringKey {
	return ringKey{v.pid, v.start, v.createdMono}
}

// maxIDCounters bounds the counters a session keeps, over all rings.
// What frees a counter: the purge of the close of the kernel connection
// it was tied to (connIndex.purge), and the end of its ring — every
// counter of a ring goes once the ring is closed and its last queued
// record was numbered (idsDone), the ones never tied to a kernel
// connection included (a connection closed before the session, a request
// that found none). So the counters left are those of the rings still
// read, and in each of them the connection objects whose close the
// session has not seen: a long-lived JVM whose requests find no kernel
// connection is what the bound is for. Past it no new connection object
// is counted, and never again (idFull): a counter started late would
// pair wrongly.
const maxIDCounters = 1 << 18

// idSeq numbers a request of a ring that holds every request of its JVM
// by its connection's id, as its end saw it; 0 when it cannot be
// numbered soundly: no kernel connection to name it (the count goes on
// regardless), HTTP/2, a JVM that lost an HTTP record, a java.net.http
// request after a sendAsync (netHTTPNumbered), the first request that
// took several exchanges, an unordered record — each of which also
// stops the count of its connection, as a request left out would shift
// the ordinals of the later ones against the other end's.
func (j *JavaJoin) idSeq(v *jvm, conn string, r agentspool.HTTP) uint32 {
	x := j.conns
	k := idKey{v.ringKey(), r.ConnID}
	n, known := x.idSeq[k.ring][k.id]
	if !known {
		if x.idFull || x.ids >= maxIDCounters {
			x.idFull = true
			return 0
		}
	}
	if conn != "" {
		x.tie(connKey{v.pid, conn}, k)
	}
	if n == seqStopped || r.Exchanges > 1 || r.Unordered || strings.HasPrefix(r.Version, "HTTP/2") ||
		httpLost(v.ring.Losses()) || !netHTTPNumbered(v, r) {
		x.setID(k, seqStopped)
		return 0
	}
	n++
	x.setID(k, n)
	if conn == "" {
		return 0
	}
	return n
}

// setID stores connection object k's count, a new counter's first too.
func (x *connIndex) setID(k idKey, n uint32) {
	m := x.idSeq[k.ring]
	if m == nil {
		m = map[uint64]uint32{}
		x.idSeq[k.ring] = m
	}
	if _, known := m[k.id]; !known {
		x.ids++
	}
	m[k.id] = n
}

// forgetID drops connection object k's counter, if there is one.
func (x *connIndex) forgetID(k idKey) {
	m := x.idSeq[k.ring]
	if _, known := m[k.id]; !known {
		return
	}
	delete(m, k.id)
	x.ids--
	if len(m) == 0 {
		delete(x.idSeq, k.ring)
	}
}

// forgetRing drops every counter of ring r.
func (x *connIndex) forgetRing(r ringKey) {
	x.ids -= len(x.idSeq[r])
	delete(x.idSeq, r)
}

// tie remembers that connection object id was found on kernel
// connection k, so purge forgets its counter with the connection. The
// whole key is kept, the ring too: the connection's close may be purged
// when another JVM under the pid already counts an object of that id.
func (x *connIndex) tie(k connKey, id idKey) {
	if !slices.Contains(x.idsOf[k], id) {
		x.idsOf[k] = append(x.idsOf[k], id)
	}
}

// idsDone drops the counters of v's ring once nothing can ask for them
// any more: the ring is closed (closeRing: replaced by a later ring of
// the pid, retired after its JVM's exit, or failed at a retake), so no
// record of it will be read, and none of those read is still queued —
// one is numbered only when it leaves the queue (emitHTTP), and a
// counter dropped before that would start again at 1. closeRing and
// emitHTTP both ask. This is what keeps a session that sees many JVMs
// come and go from keeping the counters of the dead ones, which no
// connection's close would free (maxIDCounters).
//
// A ring closed at a failed retake may be found in the spool and
// accepted again as a new jvm of the same key: its counters are then
// that one's to drop.
func (j *JavaJoin) idsDone(v *jvm) {
	if !v.closed || v.queued != 0 {
		return
	}
	if cur := j.jvms[v.pid]; cur != nil && cur != v && cur.ringKey() == v.ringKey() {
		return
	}
	j.conns.forgetRing(v.ringKey())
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
