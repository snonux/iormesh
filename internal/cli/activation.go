package cli

import (
	"fmt"

	"git.buetow.org/iormesh/internal/types"
)

// The session's part of decision #51: what it says and counts of the
// kernel's activation and refusal records, and the activation pass that
// bounds a held fork record. The correlator switches the pids
// (correlate's activate.go).

// maxRefusalLines bounds the stderr lines of refusals; the summary counts
// all of them.
const maxRefusalLines = 10

// refusal reports a refusal record: a process that started after the
// bound of the entry it found, so the kernel withdrew the entry and does
// not trace it. It is a later process of a reused pid, or a real child
// whose start the clocks put after its bound; the kernel cannot tell the
// two apart, so the count is what shows the second (decision #51). Its
// entry can be a fork child's, an exec's or a take-on's. The refused
// process leaves the live set (refusedLive), so a stranger the session
// counted as a target no longer keeps a PID or port session going
// (review of task kq4).
func (s *session) refusal(r *types.ActivationEvent) {
	s.refusedLive(r)
	s.refused++
	switch {
	case s.refused == maxRefusalLines+1:
		_, _ = fmt.Fprintf(s.log, "iormesh: more processes refused; the summary counts them\n")
	case s.refused <= maxRefusalLines:
		margin := uint64(0)
		if r.Start > r.Bound {
			margin = r.Start - r.Bound
		}
		_, _ = fmt.Fprintf(s.log, "iormesh: pid %d not traced: it started %dns after the bound of its %s entry "+
			"(decision #51): a later process of a reused pid, or a traced process's child the clocks refused\n",
			r.Pid, margin, classWord(types.Class(r.Class)))
	}
}

// refusedLive takes the refused process of r out of the live set: the
// session's live process of the pid whose /proc start is the refused one's.
//
// Not if the session took that process on since (taken): a take-on's
// bound is after the start of the process it was taken for, so a process
// that started at or before it passes the take-on's own word, and the
// refused word was an earlier one, which the record, made before the
// take-on, was still queued with (review item 1 of task os4). A stranger
// that refused the take-on's word started after its bound.
//
// A refused followed entry is the last the kernel tries (target_map
// first), so that process is untraced. A refused target entry may be
// followed by its followed entry's activation, in the same hook run and
// so as the pid's next record (activate.c): if the session follows the
// process, the drop waits for that record (refusalSettled). If it does
// not, the process has no followed entry, makes no record, and leaves at
// once (review item 2 of task os4: it stayed until it exited).
func (s *session) refusedLive(r *types.ActivationEvent) {
	start, ok := s.live[r.Pid]
	if !ok || start == 0 || r.Start == 0 || start != r.Start-r.Start%startTick || r.Start <= s.taken[r.Pid] {
		return
	}
	if types.Class(r.Class) == types.ClassTarget && s.follows(r.Pid, start) {
		s.unsure[r.Pid] = r.Start
		return
	}
	s.exited(r.Pid, start)
	delete(s.live, r.Pid)
}

// follows reports whether the kernel may follow pid's process that started
// at start: it has a followed entry, from its fork hook or a take-on, both
// of which the session saw (followNode.givesFollowed). That is its class in
// the kernel, not its hop: since #52 a target in the session (hop 0) can
// still be followed in the kernel, before its move or if target_map had
// no room, and its followed activation can come after a refused target
// word (review of task oq4). A moved process whose own activation has
// deleted its followed entry since only waits for its next record.
func (s *session) follows(pid uint32, start uint64) bool {
	if s.local == nil {
		return false
	}
	return s.local.graph.gives(incarnation{pid, start}, types.ClassFollowed)
}

// recordStamp is the exact process start a record is stamped with (#47),
// 0 if none: an exit's, an exec's, a socket owner's or an activation's.
func recordStamp(rec any) uint64 {
	switch r := rec.(type) {
	case *types.ProcessExitEvent:
		return r.LeaderStart
	case *types.ProcessExecEvent:
		return r.LeaderStart
	case *types.TcpStateEvent:
		return r.OwnerStart
	case *types.ActivationEvent:
		return r.Start
	}
	return 0
}

// refusalSettled settles a refused target entry's drop (refusedLive) at
// the next record of its pid: an activation record of the same process
// says that it is traced after all (followed), anything else that it is
// not, and it leaves the live set. A record stamped with an earlier start
// than the refused process's is a late one of the pid's earlier process,
// a socket's state change or an iterator's activation record, and says
// nothing about it (review item 3 of task os4).
func (s *session) refusalSettled(rec any) {
	p, ok := rec.(interface{ GetPid() uint32 })
	if !ok {
		return
	}
	refused, ok := s.unsure[p.GetPid()]
	if !ok {
		return
	}
	if stamp := recordStamp(rec); stamp != 0 && stamp < refused {
		return
	}
	pid := p.GetPid()
	delete(s.unsure, pid)
	if a, ok := rec.(*types.ActivationEvent); ok && a.EventType == types.ACTIVATION_EVENT && a.Start == refused {
		return
	}
	if start := s.live[pid]; start != 0 && start == refused-refused%startTick {
		s.exited(pid, start)
		delete(s.live, pid)
	}
}

// classWord names a class in a stderr line.
func classWord(c types.Class) string {
	if c == types.ClassFollowed {
		return "followed"
	}
	return "target"
}

// activated handles an activation record once the correlator has it,
// which says which incarnation activated: one of the target class
// (activatedTarget) or of the followed class (activatedFollowed, which
// needs following), both in promote.go (decision #52).
func (s *session) activated(r *types.ActivationEvent) error {
	inc, ok := s.c.IncarnationOf(r.Pid, r.Start)
	if !ok || inc == 0 {
		return nil
	}
	switch types.Class(r.Class) {
	case types.ClassTarget:
		return s.activatedTarget(r.Pid, inc)
	case types.ClassFollowed:
		if s.local != nil {
			return s.activatedFollowed(r, inc)
		}
	}
	return nil
}

// youngCreator notes a fork record of unknown class for a process the
// session follows: its creator is untraced and younger than the session,
// or a target's descendant whose own fork went unseen. The kernel cannot
// tell the two apart, so the process counts as a target, as before (#51's
// known limit). One line says so; the summary counts them.
func (s *session) youngCreator(r *types.TaskNewtaskEvent) {
	start := s.live[r.Pid]
	if s.local == nil || r.Class() != types.ClassUnknown || start == 0 || start > r.Time {
		return
	}
	if hop, traced := s.local.graph.traced(incarnation{r.Pid, start}); !traced || hop == 0 {
		return
	}
	if s.young++; s.young == 1 {
		_, _ = fmt.Fprintf(s.log, "iormesh: pid %d, which the session follows, counts as a target: its creator "+
			"is younger than the session and untraced, or a target's descendant whose fork went unseen, "+
			"which the kernel cannot tell apart (decision #51)\n", r.Pid)
	}
}

// untracedChild reports whether r, a fork record of class none, is of a
// child the session did not take on: its creator is certainly untraced, so
// the child's entry, if it has one, is an earlier process's, which its
// bound refuses (decision #51). It is no process of the session's, and
// the correlator does not see the record. One the session took on (live
// with this start, or gone since) keeps its own class.
func (s *session) untracedChild(r *types.TaskNewtaskEvent, start uint64) bool {
	if r.Class() != types.ClassNone {
		return false
	}
	live := s.live[r.Pid]
	return live == 0 || (start != 0 && live != start)
}

// passFor runs the activation pass for pid, whose fork record the
// correlator holds back: a process that makes no event of its own would
// hold it until the session ends. A failure only lengthens the wait, so it
// is named once.
func (s *session) passFor(pid uint32) {
	if err := s.tr.ActivationPassFor(pid); err != nil && !s.passFailed {
		s.passFailed = true
		_, _ = fmt.Fprintf(s.log, "iormesh: activation pass: %v\n", err)
	}
}

// activationText is the summary's part about decision #51: the activations
// the kernel refused (its count, which has those whose record a full ring
// lost too), the bounds it could not take, the words the sweeps withdrew,
// and, when there were any, the followed processes raised for an unknown
// creator, the running processes not taken on without exact starts and
// the targets' descendants not moved to target_map (decision #52), and
// decision #57's figures (lostText), which read the kernel's maps once more,
// and, in a session that follows, how many processes it followed
// (followedText, task uq4), as stderr names only the first of them.
// The first two count every entry with a bound: a fork's child, an exec's
// pending word, a take-on; the labels say so, where "take-ons" said less
// (review of task kq4). Each is counted once. It reads the kernel's
// counters, so it runs before the tracer closes.
func (s *session) activationText() string {
	refused, unbound, err := s.tr.Activations()
	if err != nil {
		refused, unbound = s.refused, 0
	}
	text := fmt.Sprintf(", activations refused %d, bounds not taken %d, words withdrawn %d",
		max(refused, s.refused), unbound, s.withdrawn)
	if s.young > 0 {
		text += fmt.Sprintf(", followed processes raised for an unknown creator %d", s.young)
	}
	if len(s.noStart) > 0 {
		text += fmt.Sprintf(", running processes not taken on without exact starts %d", len(s.noStart))
	}
	if s.unmoved > 0 {
		text += fmt.Sprintf(", descendants not moved to the targets %d", s.unmoved)
	}
	return text + s.lostText() + s.local.followedText()
}
