package cli

import (
	"slices"
	"time"

	"git.buetow.org/iormesh/internal/types"
)

// pastProcess is a process the session traced and that has exited, or
// whose pid is another process's now. The session can learn that before
// it handles the records the process left in the queue: from the liveness
// check (over) or when it takes on the pid's new process. So the process
// keeps its name in the graph, and with it its hop, until its records were
// handled (handled). It says nothing about its children's class: that
// comes with their fork records (decision #48).
type pastProcess struct {
	p incarnation
	// at is when the session learned that it has exited, or that its
	// records were handled, whichever came last. Lookups it caused still
	// count for exitedPeerFor after that.
	at time.Time
	// ended says it can make no more records of its own
	// (target.ProcFS.Ended), and mark is the mark asked for after that
	// (askMark), 0 for none yet.
	ended bool
	mark  int
	// left says its exit record was handled: every fork of its threads
	// comes before that one.
	left bool
}

// handled reports whether every fork record of p was handled, given that
// the first came marks have come.
func (p *pastProcess) handled(came int) bool {
	return p.left || p.mark != 0 && p.mark <= came
}

// whose is the process that the record of pid made at bootNS is about: the
// latest one known under the pid that had started by then. A start time
// of 0 means none is known. Start times are rounded down to the clock
// tick, so within the tick in which the pid's next process started the
// time does not say whose the record is. The order does: the earlier
// process's records all come first, so it is that one's until they were
// handled.
func (s *session) whose(pid uint32, bootNS uint64) incarnation {
	return s.whoseOf(pid, bootNS, func(incarnation) bool { return true })
}

// creator is the process that made the fork record r: whose, but only
// among the processes that can have given the child its class. If there is
// none, its start is 0.
func (s *session) creator(r *types.TaskNewtaskEvent) incarnation {
	return s.whoseOf(r.CreatorPid, r.Time, func(p incarnation) bool { return s.local.graph.gives(p, r.Class()) })
}

// whoseOf is whose among the processes that may be it. Without following,
// may is not asked.
func (s *session) whoseOf(pid uint32, bootNS uint64, may func(incarnation) bool) incarnation {
	found := incarnation{pid: pid}
	live := s.live[pid]
	if s.local == nil {
		if live <= bootNS {
			found.start = live
		}
		return found
	}
	if live <= bootNS && may(incarnation{pid, live}) {
		found.start = live
	}
	sameTick := found.start != 0 && bootNS < found.start+startTick
	for _, old := range s.local.past[pid] {
		if !may(old.p) {
			continue
		}
		waiting := sameTick && old.p.start < live && !old.handled(s.marks.came)
		if old.p.start <= bootNS && (old.p.start > found.start || waiting) {
			found = old.p
			sameTick = false
		}
	}
	return found
}

// setLive makes the process that started at start, 0 if that is unknown,
// pid's live one. Another one the session had there has exited, although
// neither its exit record nor the liveness check said so yet.
func (s *session) setLive(pid uint32, start uint64) {
	if old := s.live[pid]; old != start {
		s.exited(pid, old)
	}
	s.live[pid] = start
}

// targetJoined notes that a target the session did not have joined it: any
// end check begins afresh (decision #57), as the target may have left lost
// children of its own the last check could not see, also if it exits
// before the session looks again. Only targets: a followed process does
// not keep a session going, and a busy followed server forks without
// pause, which would begin the check again and again and never let it end
// (TestFollowLocalDrainSwitch).
func (s *session) targetJoined() {
	s.check = endCheck{}
}

// exited notes that pid, traced since start, has exited.
func (s *session) exited(pid uint32, start uint64) {
	if s.local != nil && start != 0 {
		s.local.addPast(&pastProcess{p: incarnation{pid, start}, at: s.local.now()})
	}
}

// addPast remembers old. A target's last records may come after a mark
// asked for before it was known, so the end of the session asks for a new
// one (settled).
func (l *localFollow) addPast(old *pastProcess) {
	if hop, ok := l.graph.traced(old.p); !ok || hop == 0 {
		l.endMark = 0
	}
	pid := old.p.pid
	if !slices.ContainsFunc(l.past[pid], func(o *pastProcess) bool { return o.p == old.p }) {
		l.past[pid] = append(l.past[pid], old)
	}
}

// exitRecord notes that the exit record pid's process made at bootNS is
// handled (pastProcess.left). later says the process the session has under
// the pid is a later one (earlierExit), which has not exited.
func (s *session) exitRecord(pid uint32, bootNS uint64, later bool) {
	if s.local == nil {
		return
	}
	p := s.whose(pid, bootNS)
	if !later {
		s.exited(pid, s.live[pid])
	}
	for _, old := range s.local.past[pid] {
		if old.p == p {
			old.left, old.at = true, s.local.now()
		}
	}
}

// markCounts counts the marks a session asked for and those that have come.
// At most one is on its way (askMark). The session's, not the following's:
// the end check (decision #57) asks for marks in every PID or port session,
// and its marks and #45's drain parts must not move each other's.
type markCounts struct {
	asked, came int
}

// askMark asks for a mark behind every record that has its place in the
// queue now (bpf.Tracer.MarkDrain), unless one is still to come: a later
// call would move that one, and whoever waits for it would wait longer.
// In a session that follows, it is also the mark of every past process
// known to have ended that has none yet. It reports whether it asked;
// s.marks.asked is then the mark's number.
func (s *session) askMark() (bool, error) {
	m := &s.marks
	if m.asked > m.came {
		return false, nil
	}
	if err := s.tr.MarkDrain(); err != nil {
		return false, err
	}
	m.asked++
	if s.local == nil {
		return true, nil
	}
	for _, olds := range s.local.past {
		for _, old := range olds {
			if old.ended && old.mark == 0 {
				old.mark = m.asked
			}
		}
	}
	return true, nil
}

// markCame notes that the mark asked for has come.
func (s *session) markCame() {
	m := &s.marks
	if m.asked == m.came {
		return // nobody asked for it
	}
	m.came = m.asked
	if s.local == nil {
		return
	}
	for _, olds := range s.local.past {
		for _, old := range olds {
			if old.mark == m.came {
				old.at = s.local.now()
			}
		}
	}
}

// checkPast asks which past processes have ended, asks for a mark for
// those that have, and forgets those whose records were handled a while
// ago. A target is kept until it has ended: the end of the session waits
// for that (settled), and asks for marks of its own then.
func (s *session) checkPast() error {
	l := s.local
	needMark := false
	for _, olds := range l.past {
		for _, old := range olds {
			old.ended = old.ended || processEnded(old.p.pid, old.p.start)
			done := old.handled(s.marks.came) && (old.ended || !s.isTarget(old.p.pid, old.p.start))
			if done && l.now().Sub(old.at) >= exitedPeerFor {
				l.forget(old.p)
			} else if old.ended && !old.left && old.mark == 0 {
				needMark = true
			}
		}
	}
	if !needMark || s.settling() {
		return nil
	}
	_, err := s.askMark()
	return err
}

// forgetPast drops p from the past processes.
func (l *localFollow) forgetPast(p incarnation) {
	olds := slices.DeleteFunc(slices.Clone(l.past[p.pid]), func(o *pastProcess) bool { return o.p == p })
	if len(olds) == 0 {
		delete(l.past, p.pid)
		return
	}
	l.past[p.pid] = olds
}
