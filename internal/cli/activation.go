package cli

import (
	"fmt"

	"iormesh/internal/types"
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
// two apart, so the count is what shows the second (decision #51).
func (s *session) refusal(r *types.ActivationEvent) {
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

// classWord names a class in a stderr line.
func classWord(c types.Class) string {
	if c == types.ClassFollowed {
		return "followed"
	}
	return "target"
}

// activated makes a followed process a target in the session when its
// activation record has the target class: the kernel raised it (a child
// of an unknown creator, decision #48), or its fork hook gave it a
// target's word. The correlator says which incarnation activated.
func (s *session) activated(r *types.ActivationEvent) error {
	if s.local == nil || types.Class(r.Class) != types.ClassTarget {
		return nil
	}
	inc, ok := s.c.IncarnationOf(r.Pid, r.Start)
	if !ok || inc == 0 {
		return nil
	}
	if hop, traced := s.local.graph.traced(incarnation{r.Pid, inc}); !traced || hop == 0 {
		return nil
	}
	return s.setTarget(r.Pid, inc)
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

// activationText is the summary's part about decision #51: the take-ons
// the kernel refused (its count, which has those whose record a full ring
// lost too), the bounds it could not take, the words the sweeps withdrew,
// and, when there were any, the followed processes raised for an unknown
// creator and the running processes not taken on without exact starts.
// Each is counted once. It reads the kernel's counters, so it runs before
// the tracer closes.
func (s *session) activationText() string {
	refused, unbound, err := s.tr.Activations()
	if err != nil {
		refused, unbound = s.refused, 0
	}
	text := fmt.Sprintf(", refused take-ons %d, take-ons without a bound %d, withdrawn words %d",
		max(refused, s.refused), unbound, s.withdrawn)
	if s.young > 0 {
		text += fmt.Sprintf(", followed processes raised for an unknown creator %d", s.young)
	}
	if len(s.noStart) > 0 {
		text += fmt.Sprintf(", running processes not taken on without exact starts %d", len(s.noStart))
	}
	return text
}
