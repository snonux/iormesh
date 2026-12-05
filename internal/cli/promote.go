package cli

import (
	"fmt"

	"git.buetow.org/iormesh/internal/types"
)

// A followed process that becomes a target takes its descendants along
// (decision #52): its traced exec matched -pattern (execTraced), it is a
// port's new owner (moveHolder), or the kernel raised it. The session's
// follow graph knows its descendants from their fork records and from
// the links in their activation records, also when a fork record was lost,
// and from the lineage it keeps when it forgets a process. Each one the
// kernel still follows moves to target_map with its own identity as the
// bound (bpf.Tracer.Promote): its exact start, or its fork bound before its
// activation record came. No attach event, seeding or agent load: the
// correlator keeps its state at the extra activation record.

// promoteDue moves p and those of its descendants that the session must
// move (followGraph.due). Once a drain has begun it moves nothing
// (decision #53): after the drain switch a moved word would stop the
// followed one's records, and the children forked between the switch and
// the word would get no entry, no record and no count. In the final
// drain's first part the followed processes are still traced, and the
// session waits for a target in it to end, as before; the switch then
// stops them. This one guard covers every record's path to a move: an
// activation record (activatedFollowed, activatedTarget), a fork record
// (forked) and setTarget. The one move that does not come through here is
// a port's new owner's (moveHolder), which goes through addRunning. That
// needs no guard: moveHolder runs only from ended() in finished(), the
// main loop's check, which no drain (drainQuiet, drainStopped) calls.
func (s *session) promoteDue(p incarnation) {
	if s.local == nil || s.draining {
		return
	}
	for _, m := range s.local.graph.due(p) {
		s.promote(m)
	}
}

// promote moves m's process with its bound. One that has exited is not
// moved (the identity and the pidfd check), and nothing is written for its
// pid. One the kernel did not take, as target_map is full, stays followed
// in the kernel and a target in the session: one line names the first,
// and the summary counts them. The session does not end for it, as it
// does when the port's owner cannot move (moveHolder): the owner decides
// which process the session follows, a descendant does not.
func (s *session) promote(m movable) {
	a, err := s.tr.Promote(m.p.pid, m.bound, func() bool { return processAlive(m.p.pid, m.p.start) })
	s.local.graph.triedMove(m.p, a.Taken())
	if err == nil {
		return
	}
	if s.unmoved++; s.unmoved == 1 {
		_, _ = fmt.Fprintf(s.log, "iormesh: pid %d, a target's descendant, could not be moved to the targets: %v; "+
			"it stays followed in the kernel, and its children use the followed processes' room (decision #52)\n",
			m.p.pid, err)
	}
}

// activatedTarget handles the target-class activation record of pid's
// process, incarnation inc: a target's child whose fork record was lost
// joins the live set (the orchestrator's answer to #52), and a followed
// process becomes a target in the session, its descendants too: the
// kernel raised it (a child of an unknown creator, decision #48), its fork
// hook gave it a target's word, or the session moved it. A record of an
// earlier process of pid than the live one changes nothing. One the session
// did not have is counted and the first named (foundNoFork, decision #57).
func (s *session) activatedTarget(pid uint32, inc uint64) error {
	switch live, had := s.live[pid]; {
	case live > inc:
		return nil
	case live != inc:
		s.foundNoFork(pid, had && live == 0)
		s.setLive(pid, inc)
		s.targetJoined()
	}
	if s.local == nil {
		return nil
	}
	p := incarnation{pid, inc}
	// The kernel has it as a target now: the session moved it, took it on
	// or started with it, or the fork hook or a raise gave it the class.
	// Fork records of either class may still come of one it followed.
	s.local.graph.moved(p)
	return s.setTarget(pid, inc)
}

// activatedFollowed handles the followed-class activation record r of
// incarnation inc. Its exact start is its bound for a move. A process the
// session does not trace yet, whose fork record was lost, is added under
// the creator its record names (decision #52), into the live set; a target
// creator makes it a target too, which then moves.
func (s *session) activatedFollowed(r *types.ActivationEvent, inc uint64) error {
	p := incarnation{r.Pid, inc}
	if _, traced := s.local.graph.traced(p); !traced {
		if r.CreatorPid == 0 || s.live[r.Pid] > inc {
			return nil
		}
		from := s.whoseOf(r.CreatorPid, r.CreatorStart,
			func(q incarnation) bool { return s.local.graph.gives(q, types.ClassFollowed) })
		if from.start == 0 {
			return nil
		}
		s.setLive(r.Pid, inc)
		if err := s.takePeers(s.local.graph.fork(from, p, types.ClassFollowed)); err != nil {
			return err
		}
	}
	s.local.graph.setBound(p, r.Start, true)
	s.promoteDue(p)
	return nil
}
