package correlate

import (
	"maps"
	"slices"

	"iormesh/internal/schema"
	"iormesh/internal/types"
)

// Decision #51 in the correlator: a pid switches from one process to the
// next at the next process's activation record, which the kernel puts into
// the ring before that process's first traced record, with its exact start
// (#47). Records with a stamp (an exit's leader start, a socket's owner
// start, an activation's start) go by the stamp; the others belong to the
// pid's state at their place in the ring.
//
// A claim is how a state comes to be expected: an adoption the session
// made (Identity.Bound) or a fork record (its time is the child's bound).
// The first activation record of the pid made at or after the bound
// settles it: the claim's process is that record's if its exact start is
// at or before the bound.

// procTick is /proc's resolution of start times (target.Stat.StartNS): a
// process that started at exact shows exact rounded down to it.
const procTick = uint64(10_000_000)

// tickOf is the /proc start of the process that started at exact.
func tickOf(exact uint64) uint64 { return exact - exact%procTick }

// claim is an adoption that has not met its activation record yet.
type claim struct {
	bound uint64
	id    Identity
}

// nextProc is the identity a pid's next state starts with: its activation
// record switched the pid, and the state is made at its first record, so
// a process that makes none adds no node to the graph (the rebuild has
// none either).
type nextProc struct {
	id           Identity
	exact, bound uint64
}

// heldFork is a fork record held back until the child's first stamped
// record says whether the pid's state is the child's own (decision #51),
// with the child's identity read when the record was handled.
type heldFork struct {
	r  types.TaskNewtaskEvent
	id Identity
}

// activate handles an activation record: it settles a held fork record
// and a claim of its pid, and keeps the pid's state if it is the process
// that activated, or switches the pid to a new one. A start of 0 (a kernel
// without the fields of #47) tells nothing: the pid keeps its state, as
// before the decision. A refusal record is the session's to report.
func (c *Correlator) activate(r *types.ActivationEvent) {
	c.advance(r.Time)
	if r.EventType != types.ACTIVATION_EVENT {
		return
	}
	c.settleHeld(r.Pid, r.Start)
	cl, settled := c.settleClaim(r)
	if r.Start == 0 {
		return
	}
	if p := c.procs[r.Pid]; p != nil && p.activatedBy(r) {
		p.exact = r.Start
		return
	}
	if n, ok := c.next[r.Pid]; ok && n.exact == r.Start {
		return
	}
	c.switchTo(r, cl, settled)
}

// settleClaim removes pid's claim once r was made at or after its bound,
// and reports whether r is its process's: one that started at or before
// the bound. An earlier record is an earlier process's, and the claim
// waits.
func (c *Correlator) settleClaim(r *types.ActivationEvent) (claim, bool) {
	cl, ok := c.claims[r.Pid]
	if !ok || r.Time < cl.bound {
		return claim{}, false
	}
	delete(c.claims, r.Pid)
	return cl, r.Start != 0 && r.Start <= cl.bound
}

// activatedBy reports whether r is p's own activation record: p has r's
// exact start, or p's exact start is unknown and r settles the claim p was
// made under (a fork record's time, an adoption's bound). A state of no
// claim, read from /proc at its first record, keeps its pid as before.
func (p *procState) activatedBy(r *types.ActivationEvent) bool {
	if p.exact != 0 {
		return p.exact == r.Start
	}
	if p.dead {
		return false
	}
	return p.bound == 0 || (r.Start <= p.bound && r.Time >= p.bound)
}

// switchTo makes r's process the pid's next state: with the identity of
// the adoption r settled, else as /proc shows a process of r's start. The
// state it replaces stays the one its own stamped records name (earlier).
func (c *Correlator) switchTo(r *types.ActivationEvent, cl claim, settled bool) {
	n := nextProc{id: Identity{StartNS: tickOf(r.Start)}, exact: r.Start}
	if settled {
		n.id, n.bound = Identity{Comm: cl.id.Comm, StartNS: cl.id.StartNS}, cl.bound
	} else if comm, start := c.cfg.ProcInfo(r.Pid); start == n.id.StartNS {
		n.id.Comm = comm
	}
	c.retire(r.Pid)
	c.next[r.Pid] = n
}

// retire takes pid's state out of the table, keeping it for the stamped
// records still to come if its exact start is known.
func (c *Correlator) retire(pid uint32) {
	if old := c.procs[pid]; old != nil {
		if old.exact != 0 {
			c.earlier[pid] = old
		}
		delete(c.procs, pid)
	}
	if c.lastPID == pid {
		c.lastProc = nil
	}
}

// fromNext makes pid's state from the identity its activation record left
// (switchTo), if there is one.
func (c *Correlator) fromNext(pid uint32) *procState {
	n, ok := c.next[pid]
	if !ok {
		return nil
	}
	delete(c.next, pid)
	p := c.newProc(pid, n.id)
	p.exact, p.bound = n.exact, n.bound
	return p
}

// holds reports whether a fork record of pid made at at is held back:
// pid's state may be the child's own, taken on before its fork record was
// handled. That is so if it started at or before at, or its start is
// unknown, which may be an earlier process's that the reset must not take
// without the activation record's check. A dead state's fork record
// cannot be its own: the fork record comes before every record of the
// child.
func (c *Correlator) holds(pid uint32, at uint64) bool {
	start := uint64(0)
	switch p := c.procs[pid]; {
	case p != nil && p.dead:
		return false
	case p != nil:
		start = p.exact
		if start == 0 {
			start = p.inc
		}
	default:
		n, ok := c.next[pid]
		if !ok {
			return false
		}
		start = n.exact
	}
	return start <= at
}

// Holds reports whether the correlator holds a fork record of pid back
// (decision #51). The session then runs the activation pass for the pid,
// which bounds the wait for the child's activation record.
func (c *Correlator) Holds(pid uint32) bool {
	_, ok := c.held[pid]
	return ok
}

// settleHeld applies pid's held fork record now that a record stamped
// with start, the child's, came: the same exact start as the pid's state
// keeps that state and adds the parent; any other, or none (0), resets it
// from the parent, as a fork record does that is not held.
func (c *Correlator) settleHeld(pid uint32, start uint64) {
	h, ok := c.held[pid]
	if !ok {
		return
	}
	delete(c.held, pid)
	if p := c.procs[pid]; p != nil && start != 0 && p.exact == start {
		c.keepFork(&h.r, p)
		return
	}
	c.applyFork(&h.r, h.id)
}

// settleFor settles the held fork record of rec's pid, if rec tells
// whose the pid is now: any record of the pid but those that settle it
// themselves (activation, fork and exit records) and a socket record of
// the state's own process, which can be an earlier process's late one.
func (c *Correlator) settleFor(rec any) {
	switch r := rec.(type) {
	case *types.ActivationEvent, *types.TaskNewtaskEvent, *types.ProcessExitEvent:
		return
	case *types.TcpStateEvent:
		if p := c.procs[r.Pid]; r.OwnerStart != 0 && p != nil && p.exact == r.OwnerStart {
			return
		}
		c.settleHeld(r.Pid, r.OwnerStart)
	case interface{ GetPid() uint32 }:
		c.settleHeld(r.GetPid(), 0)
	}
}

// settleAll applies every held fork record as a reset, as at the end of
// the session: no activation record will say otherwise.
func (c *Correlator) settleAll() {
	for _, pid := range slices.Sorted(maps.Keys(c.held)) {
		c.settleHeld(pid, 0)
	}
}

// keepFork is a fork record of p's own process, handled after the session
// took it on: p keeps its fds, under the numbers it has used, and gets the
// parent's others, and the fork event adds the parent. Its own records
// before its fork record can only be the seeding's (it had not run yet),
// which name sockets, not paths, so the rebuild's copy of the parent's fd
// table at the fork event holds the same paths.
func (c *Correlator) keepFork(r *types.TaskNewtaskEvent, p *procState) {
	ev := c.processEvent(schema.KindFork, r.Pid, p, r.Time)
	if r.CreatorPid != 0 && r.CreatorPid != r.Pid {
		parent := c.stateOf(r.CreatorPid, r.CreatorStart)
		p.inheritUnder(parent)
		c.inheritPod(p, parent)
		c.graph.forked(r.CreatorPid, parent.inc, r.Pid, p.inc)
		ppid, pinc := r.CreatorPid, parent.inc
		ev.Args.ParentPID, ev.Args.ParentInc = &ppid, &pinc
	}
	c.enqueue(ev, nil)
}

// inheritUnder gives p its parent's fd tables but for the numbers p has
// used itself, which keep p's own entries.
func (p *procState) inheritUnder(parent *procState) {
	own := p.lastGen
	p.fds = underParent(own, p.fds, parent.fds)
	p.sockOf = underParent(own, p.sockOf, parent.sockOf)
	p.paths = underParent(own, p.paths, parent.paths)
	p.cloexec = underParent(own, p.cloexec, parent.cloexec)
	p.born = underParent(own, p.born, parent.born)
	p.past = underParent(own, p.past, parent.past)
	p.lastGen = underParent(own, p.lastGen, parent.lastGen)
}

// underParent is a copy of theirs with mine's entries, or none, for every
// number in own.
func underParent[V any](own map[int32]uint32, mine, theirs map[int32]V) map[int32]V {
	out := maps.Clone(theirs)
	if out == nil {
		out = map[int32]V{}
	}
	for fd := range own {
		delete(out, fd)
		if v, ok := mine[fd]; ok {
			out[fd] = v
		}
	}
	return out
}

// stateOf is the state a record of pid stamped with stamp (0: none)
// belongs to: the pid's earlier state if it has that exact start and the
// current one has not, else the current one (proc).
func (c *Correlator) stateOf(pid uint32, stamp uint64) *procState {
	if e := c.earlier[pid]; stamp != 0 && e != nil && e.exact == stamp {
		if p := c.procs[pid]; p == nil || p.exact != stamp {
			return e
		}
	}
	return c.proc(pid)
}

// exitState is the state the group-dead exit record of pid, stamped with
// stamp, ends, or nil. Unstamped, it is the current one: the session let
// it through only as such. Stamped, it is the state with that exact start,
// or the current one if its start is unknown and its /proc start is the
// stamp's (or unknown too); an earlier state with the stamp is ended
// already or ends without a mark (it is out of the table).
func (c *Correlator) exitState(pid uint32, stamp uint64) *procState {
	p := c.procs[pid]
	if stamp == 0 || p == nil {
		if n, ok := c.next[pid]; ok && p == nil && n.exact == stamp {
			delete(c.next, pid) // it ended before its first record
		}
		return p
	}
	if p.exact != 0 {
		if p.exact == stamp {
			return p
		}
		return nil
	}
	if e := c.earlier[pid]; e != nil && e.exact == stamp {
		return nil
	}
	if p.inc == 0 || p.inc == tickOf(stamp) {
		return p
	}
	return nil
}

// StampOf answers the session's question about the exit record of pid
// stamped with stamp: is it the exit of pid's process whose /proc start
// is inc? known is false when the stamp or inc is 0, or the exact starts
// the correlator has seen cannot tell: then the clock ticks decide. One
// table answers for the session and the correlator (exitState).
func (c *Correlator) StampOf(pid uint32, inc, stamp uint64) (same, known bool) {
	if stamp == 0 || inc == 0 {
		return false, false
	}
	if tickOf(stamp) != inc {
		return false, true
	}
	if got, ok := c.IncarnationOf(pid, stamp); ok {
		return got == inc, true
	}
	return false, false
}

// IncarnationOf is the incarnation (the /proc start) of pid's process that
// started exactly at start, if the correlator has seen its activation.
func (c *Correlator) IncarnationOf(pid uint32, start uint64) (uint64, bool) {
	if start == 0 {
		return 0, false
	}
	for _, p := range []*procState{c.procs[pid], c.earlier[pid]} {
		if p != nil && p.exact == start {
			return p.inc, true
		}
	}
	if n, ok := c.next[pid]; ok && n.exact == start {
		return n.id.StartNS, true
	}
	return 0, false
}
