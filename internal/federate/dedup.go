package federate

import (
	"git.buetow.org/iormesh/internal/schema"
)

// Counting a process once when two sessions traced it (decision #58, task
// rq4). Two sessions on one host that trace one process — overlapping
// explicit sessions, or a target another session followed — each record
// every syscall of it, so a build that adds their events up counts its
// bytes and calls twice. No stamp is shared by two sessions' copies of one
// syscall (each program reads the clock itself), so the copies are not
// matched one by one. Instead each session has a span of the process: from
// its first record of it to its last, on the host's boot clock, which all
// sessions of a host share. The sessions are ranked by when their tracing
// of the process's lineage began — the process's own first record, or, for
// a child the session saw forked, its traced parent's rank — later first,
// then by session key. A kernel record of a session counts only if no
// higher-ranked session's span holds its time: at each instant one
// session counts the process. Before its first record and after its last
// a session has none, so the spans' edges are exact but for the two
// programs' stamps of one record, nanoseconds apart: each span is widened
// by dedupSlack, so at an edge a few records may count once less, never
// twice. A session's own losses inside its span are not filled from
// another's (fewer, never more). Later first: decision #55 lets no
// follower take a process already traced, so the later of two overlapping
// sessions is the explicit one, which after the hand-over reads the JVM's
// ring and so carries its Java attribution.
//
// The agent's records (http, dns) come from a ring one reader consumes:
// never duplicated, they always count. Host-level records (pid 0) too. An
// attach event is each session's own, made at its take-on, which may lie
// before the other session's span: only the top-ranked session's counts.

// dedupSlack widens each span at both ends: far more than two programs on
// one tracepoint lie apart, far less than a session's start takes.
const dedupSlack = 1_000_000 // 1 ms

// procSpan is one session's span of one process.
type procSpan struct {
	first, last uint64
	// parent is the process the session saw fork this one ("" if none).
	parent string
}

// dedupAcc gathers the spans while Merge reads the sources.
type dedupAcc struct {
	spans map[string]map[string]*procSpan // process node id → session → span
	ids   processIDs
}

// add folds one record of session into its process's span.
func (d *dedupAcc) add(session string, ev *schema.Event) {
	if ev.PID == 0 || agentRecord(ev) {
		return
	}
	p := d.ids.of(ev.HostID, ev.PID, ev.PIDInc)
	if d.spans == nil {
		d.spans = map[string]map[string]*procSpan{}
	}
	bySession := d.spans[p]
	if bySession == nil {
		bySession = map[string]*procSpan{}
		d.spans[p] = bySession
	}
	s := bySession[session]
	if s == nil {
		s = &procSpan{first: ev.BootNS, last: ev.BootNS}
		bySession[session] = s
	}
	s.first, s.last = min(s.first, ev.BootNS), max(s.last, ev.BootNS)
	if ev.Event == schema.KindFork && ev.Args.ParentPID != nil && ev.Args.ParentInc != nil {
		s.parent = schema.ProcessNodeID(ev.HostID, *ev.Args.ParentPID, *ev.Args.ParentInc)
	}
}

// agentRecord says whether ev came from the agent's ring, not the kernel.
func agentRecord(ev *schema.Event) bool {
	return ev.Event == schema.KindHTTP || ev.Event == schema.KindDNS || ev.Event == schema.KindAuth
}

// Dedup says which records of a build count (Keep). A nil Dedup keeps
// everything.
type Dedup struct {
	// spans lists, per process traced by more than one session, each
	// session's span and rank.
	spans map[string][]rankedSpan
}

// rankedSpan is one session's span of a process with its rank: when its
// tracing of the process's lineage began.
type rankedSpan struct {
	session     string
	first, last uint64
	rank        uint64
}

// Keep says whether session's record ev counts in the build: no session
// ranked above it traced ev's process at ev's time.
func (d *Dedup) Keep(session string, ev *schema.Event) bool {
	if d == nil || len(d.spans) == 0 || ev.PID == 0 || agentRecord(ev) {
		return true
	}
	spans := d.spans[schema.ProcessNodeID(ev.HostID, ev.PID, ev.PIDInc)]
	own := -1
	for i, s := range spans {
		if s.session == session {
			own = i
		}
	}
	if own < 0 {
		return true
	}
	if ev.Event == schema.KindAttach {
		// Each session writes its own, at its own take-on: no copy of a
		// syscall, and maybe outside the other's span. The top session's
		// alone counts.
		for i, s := range spans {
			if i != own && above(s, spans[own]) {
				return false
			}
		}
		return true
	}
	for i, s := range spans {
		if i != own && above(s, spans[own]) && s.first <= ev.BootNS+dedupSlack && ev.BootNS <= s.last+dedupSlack {
			return false
		}
	}
	return true
}

// above ranks a over b: later lineage first, then the smaller session key.
func above(a, b rankedSpan) bool {
	if a.rank != b.rank {
		return a.rank > b.rank
	}
	return a.session < b.session
}

// dedup ranks the spans gathered while reading: only processes more than
// one session traced need any.
func (c *collector) dedup() *Dedup {
	d := &Dedup{spans: map[string][]rankedSpan{}}
	for p, bySession := range c.dd.spans {
		if len(bySession) < 2 {
			continue
		}
		for session, s := range bySession {
			d.spans[p] = append(d.spans[p], rankedSpan{session: session, first: s.first, last: s.last,
				rank: c.dd.rank(p, session)})
		}
	}
	return d
}

// rank is when session's tracing of p's lineage began: its parent's rank
// if the session saw p forked by a process it traced, else p's own first
// record. The walk is bounded: a lineage loop (a corrupt trace) ends it.
func (d *dedupAcc) rank(p, session string) uint64 {
	r := d.spans[p][session].first
	for range 64 {
		s := d.spans[p][session]
		if s == nil || s.parent == "" {
			return r
		}
		ps := d.spans[s.parent][session]
		if ps == nil {
			return r
		}
		p, r = s.parent, ps.first
	}
	return r
}
