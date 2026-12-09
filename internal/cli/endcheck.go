package cli

import (
	"fmt"
	"time"

	"git.buetow.org/iormesh/internal/bpf"
	"git.buetow.org/iormesh/internal/types"
)

// Decision #57: a target's child whose fork record a full ring lost is
// traced by the kernel, but the session learns of it only at its
// activation record (#52), which it may not make before the session would
// end. So before a PID or port session ends, it runs the activation pass,
// asks for a mark, and once the mark has come asks over() again: every
// target the kernel traces has shown itself by then. Only then does it read
// the kernel's maps (bpf.Tracer.Words) for words it cannot place, which
// only ask for another round, at most endCheckRounds, and are then named
// and counted: that read is out of the ring's order and its starts are
// /proc's rounded ones, so it never keeps a session open.

// endCheckRounds bounds the rounds of one end check.
const endCheckRounds = 3

// endCheckNow is the clock the end check's bound is set and read by. A
// variable so a test can step it: with the real clock and a bound short
// enough to wait for, a loaded host spent the whole bound inside the
// check's first step, between setting it and reading it (the pass and the
// mark request lie between), and the step said the end (task 9v4).
var endCheckNow = time.Now

// endCheck is how far the end check of the session's current end has come.
// The zero value is a check not begun; ended resets it whenever something
// runs again.
type endCheck struct {
	// rounds counts the rounds begun, mark is the mark the current one
	// waits for (session.marks): the first asked after its pass, by the
	// check or anyone else; 0 before the round began.
	rounds, mark int
	// by is when the wait for the marks gives up, done that the check has
	// said the end.
	by   time.Time
	done bool
}

// lostTargets is what the end checks and the activation records found of
// targets the session had not seen (decision #57).
type lostTargets struct {
	// noFork counts the target-class activation records of processes the
	// session did not know: their fork record was lost.
	noFork uint64
	// named are the pids named on stderr as unknown at an end, lines how
	// many lines that took (maxRefusalLines, then one more).
	named map[uint32]bool
	lines int
}

// endChecked runs the end check one step further and reports whether it
// has said the end. The first step begins a round (checkRound); a round's
// verdict waits for its mark, at most followedDrainMax for the whole check,
// also while the mark could not be asked yet, after which the wait is cut
// off as #45's drain parts are. When the mark has come and ended found
// nothing running, the maps decide (checkMaps).
func (s *session) endChecked() (bool, error) {
	c := &s.check
	switch {
	case c.done:
		return true, nil
	case c.by.IsZero():
		c.by = endCheckNow().Add(followedDrainMax)
	}
	if c.mark == 0 {
		s.checkRound()
	}
	if s.marks.asked < c.mark {
		if _, err := s.askMark(); err != nil {
			return false, err
		}
	}
	if s.marks.came < c.mark {
		if endCheckNow().Before(c.by) {
			return false, nil
		}
		// Said apart from the drain's cut-off (cutOff), which a session that
		// does not follow has none of; the drop event is the same.
		c.done = true
		_, _ = fmt.Fprintf(s.log, "iormesh: the end check was cut off after %v: its mark did not come, so a "+
			"target's descendant whose fork record was lost may be untraced (decision #57)\n", followedDrainMax)
		return true, s.c.RecordCutOff()
	}
	return s.checkMaps()
}

// checkRound begins a round of the end check: the activation pass, and the
// mark the round waits for is the next one asked, by the check (endChecked)
// or by anyone else, as every mark asked after the pass is behind every
// record it made, and behind the activation record of every word it found
// traced, which are reserved before the word's exchange (decision #51). A
// mark on its way already was asked before the pass and does not count:
// had the round asked its own and, finding one on its way, begun again at
// the next step, a session that follows, whose checkPast asks a mark every
// tick while a busy followed server's children end, never got its turn
// (TestFollowLocalDrainSwitch). A failed pass is named once, as passFor
// names one; the mark and the maps still decide.
func (s *session) checkRound() {
	if err := s.tr.ActivationPass(); err != nil && !s.passFailed {
		s.passFailed = true
		_, _ = fmt.Fprintf(s.log, "iormesh: activation pass: %v\n", err)
	}
	s.check.rounds++
	s.check.mark = s.marks.asked + 1
}

// checkMaps is the end check's look at the maps once a round's mark has
// come: a process waiting after a refusal that passes no target word leaves
// the live set (settleUnsure), and a target word of a running process the
// session cannot place begins another round, at most endCheckRounds in all,
// after which each such process is named and the check says the end. A
// failed read is named and decides nothing: it lets no unsure process go,
// as its empty result would look like maps without a word for it, and
// finds no unknown word, so the check says the end as its pass and mark
// allow (review round 1 of task pq4: it dropped every unsure process).
// The check is then done: a PID or port session whose only targets left
// are unsure processes waits until they exit (over, /proc), as before #57.
func (s *session) checkMaps() (bool, error) {
	c := &s.check
	words, err := s.tr.Words()
	if err != nil {
		_, _ = fmt.Fprintf(s.log, "iormesh: the end check could not read the kernel's maps: %v\n", err)
	} else {
		s.settleUnsure(words)
	}
	unknown, _ := s.unknownWords(words)
	if len(unknown) > 0 && c.rounds < endCheckRounds {
		c.mark = 0
		return s.endChecked() // the next round, with its pass and mark
	}
	c.done = true
	s.nameUnknown(unknown)
	return true, nil
}

// onlyUnsureLeft reports whether the only targets that keep a PID or port
// session going wait for their pid's next record after a refusal of their
// target word (refusedLive, unsure). Called after over().
func (s *session) onlyUnsureLeft() bool {
	if len(s.unsure) == 0 || s.pattern != "" {
		return false
	}
	for pid, start := range s.live {
		if !s.isTarget(pid, start) {
			continue
		}
		if refused, ok := s.unsure[pid]; !ok || start != refused-refused%startTick {
			return false
		}
	}
	return true
}

// settleUnsure takes each process that waits after a refusal (unsure) out
// of the live set if words has no target word it passes: the kernel no
// longer traces it as a target, whatever it follows it as, so it must not
// keep the session open. One that passes one (taken on again) stays.
func (s *session) settleUnsure(words []bpf.Word) {
	for pid := range s.unsure {
		start := s.live[pid]
		if passesWord(words, pid, start, types.ClassTarget) {
			continue
		}
		delete(s.unsure, pid)
		s.exited(pid, start)
		delete(s.live, pid)
	}
}

// passesWord reports whether pid's process, whose /proc start is start,
// can be the process of a live word of class in words: a TRACED word of its
// start's tick, or an UNANN word it started at or before.
func passesWord(words []bpf.Word, pid uint32, start uint64, class types.Class) bool {
	for _, w := range words {
		if w.Pid == pid && w.Class == class && wordOf(w, start) {
			return true
		}
	}
	return false
}

// wordOf reports whether w can be the word of a process whose /proc start
// is start (not 0): a TRACED word with an exact start of that tick, or an
// UNANN word whose bound it started at or before. A TRACED word of start 0
// (a kernel without exact starts) can be nobody's for sure.
func wordOf(w bpf.Word, start uint64) bool {
	if w.Traced() {
		return w.Time != 0 && w.Time-w.Time%startTick == start
	}
	return start <= w.Time
}

// unknownWords returns the live words of words, by class, of running
// processes the session cannot place: no process of the session, live or
// followed, has their pid and /proc start. A word whose pid has no
// running process, or one that started after it (a stale word, a
// stranger), is nobody's the session misses. A TRACED word whose exact
// start's tick is the session's live process of the pid is placed first,
// without a look at /proc: a pattern session's target_map holds mostly
// those at its end (review round 1 of task pq4). Only that one: an UNANN
// word's bound is after the start of every process of the pid that may
// activate it, also of a later one, so a stale live entry (its exit record
// lost) would place a later process's word and hide a lost fork's child
// (review round 2); an UNANN word always gets the look at /proc.
func (s *session) unknownWords(words []bpf.Word) (targets, followed []bpf.Word) {
	for _, w := range words {
		if live, ok := s.live[w.Pid]; ok && live != 0 && w.Traced() && wordOf(w, live) {
			continue
		}
		start := processStart(w.Pid)
		if start == 0 || !wordOf(w, start) || !processAlive(w.Pid, start) || s.knows(w.Pid, start) {
			continue
		}
		if w.Class == types.ClassTarget {
			targets = append(targets, w)
		} else {
			followed = append(followed, w)
		}
	}
	return targets, followed
}

// knows reports whether the session has pid's process that started at
// start: live, or in the follow graph.
func (s *session) knows(pid uint32, start uint64) bool {
	if live, ok := s.live[pid]; ok && live == start {
		return true
	}
	if s.local == nil {
		return false
	}
	_, traced := s.local.graph.traced(incarnation{pid, start})
	return traced
}

// nameUnknown names on stderr each process of ws, target words the session
// cannot place, once per pid and in at most maxRefusalLines lines, then one
// line that more follow.
func (s *session) nameUnknown(ws []bpf.Word) {
	l := &s.lost
	for _, w := range ws {
		if l.named[w.Pid] {
			continue
		}
		if l.named == nil {
			l.named = map[uint32]bool{}
		}
		l.named[w.Pid] = true
		switch l.lines++; {
		case l.lines == maxRefusalLines+1:
			_, _ = fmt.Fprintf(s.log, "iormesh: more processes in the kernel's targets are unknown to the session; "+
				"the summary counts them\n")
		case l.lines <= maxRefusalLines:
			state := "traced"
			if w.Unann() {
				state = "not traced yet"
			}
			_, _ = fmt.Fprintf(s.log, "iormesh: pid %d is in the kernel's targets (%s) but unknown to the session: "+
				"a target's descendant whose fork record was lost; its records may be missing (decision #57)\n",
				w.Pid, state)
		}
	}
}

// foundNoFork notes the activation record of the target class of pid's
// process, which the session did not know (activatedTarget): a target's
// child whose fork record was lost. had says the live set had the pid with
// an unknown start (0), whose fork record came while /proc could not tell
// its start: that one is not counted. One line names the first.
func (s *session) foundNoFork(pid uint32, had bool) {
	if had {
		return
	}
	if s.lost.noFork++; s.lost.noFork == 1 {
		_, _ = fmt.Fprintf(s.log, "iormesh: pid %d, a target's descendant whose fork record was lost, joins the "+
			"session at its activation record (decision #57); the summary counts such processes\n", pid)
	}
}

// lostText is the summary's part about decision #57, each figure only when
// it is not zero: the targets found by their activation record alone, and
// the target and followed words of running processes the session cannot
// place at the end, read once more now (the kernel's maps die with the
// tracer). The unknown targets not named yet are named here.
func (s *session) lostText() string {
	text := ""
	if s.lost.noFork > 0 {
		text += fmt.Sprintf(", targets found without their fork record %d", s.lost.noFork)
	}
	words, err := s.tr.Words()
	if err != nil {
		return text
	}
	targets, followed := s.unknownWords(words)
	s.nameUnknown(targets)
	if len(targets) > 0 {
		text += fmt.Sprintf(", targets not known at the end %d", len(targets))
	}
	if len(followed) > 0 {
		text += fmt.Sprintf(", followed processes not known at the end %d", len(followed))
	}
	return text
}
