package correlate

import "slices"

// Which of the agent's records a session shows (task yr4, decisions.md
// #27 as amended). The agent records while no session reads its ring,
// and the next reader drains all of it: a later session on the JVM, or
// the first one on a JVM that has had the agent since its start. So an
// HTTP or DNS record gets an event only if it completed at or after the
// moment the session began to trace its process. A request that began
// earlier and completed later is kept whole, with its real start: the
// only event that may begin before that moment.
//
// The session reports that moment per process incarnation (TracedFrom),
// on CLOCK_MONOTONIC, the agent's clock (System.nanoTime): the records
// are compared on their own stamps, never converted, so a suspend, which
// moves the boot clock alone, changes nothing. A process the session
// saw born (a followed child) has none: everything its agent wrote is
// the session's. The records are untrusted, like the rest of the ring:
// a JVM can stamp its own records as it likes, and so hide or show only
// its own requests.
//
// A skipped record still counts where the session's own depend on it: a
// sendAsync marker (no request, never queued) stops the numbering in
// record. An earlier request takes an ordinal only by its connection id,
// in a ring that holds every request of its JVM (countOld, decisions.md
// #70); otherwise a connection open before the session is numbered on
// neither end, and one the session saw begin carried none of them
// (decisions.md #62).
// Brackets and the dictionary records are left alone: they become no
// event of their own.

// traceStart is when the session began to trace one incarnation of a pid
// (its start time from /proc), on CLOCK_MONOTONIC.
type traceStart struct {
	start, mono uint64
}

// TracedFrom records that the session traces process pid, started at
// start, from mono (CLOCK_MONOTONIC) on. It must come before the process's
// first event (its attach or fork event), with which the join reads the
// ring. A second report of the incarnation keeps the earlier moment: the
// trace has covered it since. A zero start or moment means nothing.
func (j *JavaJoin) TracedFrom(pid uint32, start, mono uint64) {
	if start == 0 || mono == 0 {
		return
	}
	starts := j.from[pid]
	i := slices.IndexFunc(starts, func(s traceStart) bool { return s.start == start })
	if i < 0 {
		j.from[pid] = append(starts, traceStart{start, mono})
	} else {
		starts[i].mono = min(starts[i].mono, mono)
	}
	// A ring already read keeps its own copy (addRing).
	update := func(v *jvm) {
		if v != nil && v.pid == pid && v.start == start {
			v.from = earlier(v.from, mono)
		}
	}
	update(j.jvms[pid])
	for _, v := range j.waiting {
		update(v)
	}
}

// fromOf is when the session began to trace pid's incarnation start, 0
// when it saw it born. An incarnation that exited lately is still found
// (j.gone, filled by forgetFrom).
func (j *JavaJoin) fromOf(pid uint32, start uint64) uint64 {
	for _, s := range j.from[pid] {
		if s.start == start {
			return s.mono
		}
	}
	for _, g := range j.gone {
		if g.pid == pid && g.start == start {
			return g.mono
		}
	}
	return 0
}

// goneStart is the trace start of an incarnation that exited at at.
type goneStart struct {
	pid      uint32
	start    uint64
	mono, at uint64
}

// goneKeep is how long, on the boot clock, an exited incarnation's trace
// start stays findable: far beyond the scan that can still adopt the ring
// of an unreaped zombie (task is4), short enough that the list stays as
// long as the exits of those seconds.
const goneKeep = 10_000_000_000

// forgetFrom drops the moments of pid's incarnations that started by at,
// when the thread group died at at (Exited): a ring found before holds
// its own copy, and a later incarnation starts after at. A ring found
// afterwards, of an unreaped zombie (a crashed JVM adopted within a scan
// of creating its ring), would get none and show its older records, so
// the dropped moments move to a short list, j.gone, that fromOf also asks
// and that exits older than goneKeep leave (task is4).
func (j *JavaJoin) forgetFrom(pid uint32, at uint64) {
	for _, s := range j.from[pid] {
		if s.start <= at {
			j.gone = append(j.gone, goneStart{pid, s.start, s.mono, at})
		}
	}
	j.gone = slices.DeleteFunc(j.gone, func(g goneStart) bool { return g.at+goneKeep < at })
	starts := slices.DeleteFunc(j.from[pid], func(s traceStart) bool { return s.start <= at })
	if len(starts) == 0 {
		delete(j.from, pid)
	} else {
		j.from[pid] = starts
	}
}

// earlier is the earlier of two moments, 0 meaning none.
func earlier(a, b uint64) uint64 {
	switch {
	case a == 0:
		return b
	case b == 0:
		return a
	}
	return min(a, b)
}

// beforeSession reports whether a queued record completed before the
// session traced its process.
func (j *JavaJoin) beforeSession(h pendingHTTP) bool {
	exit := h.rec.ExitMono
	if h.dns != nil {
		exit = h.dns.ExitMono
	}
	return exit < h.v.from
}

// skipOld counts a record from before the session, which gets no event
// and, without a connection id (decisions.md #62), takes no ordinal; its
// stack is not resolved, so it puts no row into the method table.
// A request that completed before the session ran its I/O before it too,
// so the session's socket index (the join by the thread's own I/O
// included) knows no more of it than its ends.
func (j *JavaJoin) skipOld(h pendingHTTP) {
	j.stats.BeforeSession++
	j.countOld(h)
}
