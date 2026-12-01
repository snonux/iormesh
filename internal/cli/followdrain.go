package cli

import (
	"fmt"
	"time"

	"iormesh/internal/schema"
	"iormesh/internal/types"
)

// The end of a session that follows local peers has three parts, so its
// targets' last records are read although others keep the stream busy:
//
//  1. settling (settled): its targets have exited. It traces on until each
//     has ended and every record they made themselves was handled.
//  2. stopping (beginDrain): it stops tracing the followed processes, and
//     handles the records they made until then.
//  3. closing: only the targets' TCP sockets can still make records, on
//     their own. It handles those until none comes for quietFor.
//
// followedDrainMax bounds each of the first two, followedRestMax the
// last. Variables so tests need not wait that long.
var (
	followedDrainMax = 30 * time.Second
	followedRestMax  = 2 * time.Second
)

// drainState is how far the end of a session that follows has come.
type drainState struct {
	// asked and came count the marks asked for and those that have come.
	// At most one is on its way (askMark).
	asked, came int
	// endMark is the mark the current part waits for, 0 if it was not
	// asked for yet; endBy is when the part gives up, zero before the end.
	endMark int
	endBy   time.Time
	// gaveUp says the first part gave up, ending that the second has
	// begun, closing the third.
	gaveUp, ending, closing bool
}

// settling reports whether the end of a session that follows has begun.
func (s *session) settling() bool { return s.local != nil && !s.local.endBy.IsZero() }

// endMarkCame asks for the mark the current part of the end waits for, if
// need be, and reports whether it has come.
func (s *session) endMarkCame() (bool, error) {
	l := s.local
	if l.endMark == 0 {
		asked, err := s.askMark()
		if asked {
			l.endMark = l.asked
		}
		return false, err
	}
	return l.came >= l.endMark, nil
}

// settled reports whether the session, whose targets have exited (over),
// has handled every record they made themselves, except those the kernel
// dropped. It is false until each target, children included, has ended
// (target.ProcFS.Ended: exited is not enough) and a mark asked for after
// that has come. The kernel gives records their places in the order they
// are made and the reader keeps that order, so the mark comes after all
// of them. A target that only a queued record reveals starts this over:
// it is live, or its records may come after that mark (addPast). It says
// nothing about the targets' sockets. Without following there is nothing
// to wait for.
func (s *session) settled() (bool, error) {
	l := s.local
	if l == nil || l.ending {
		return true, nil
	}
	if l.endBy.IsZero() {
		l.endBy = time.Now().Add(followedDrainMax)
	}
	if !s.over() || !s.targetsEnded() {
		l.endMark = 0
		return false, nil
	}
	return s.endMarkCame()
}

// targetsEnded reports whether every past target has ended.
func (s *session) targetsEnded() bool {
	for _, olds := range s.local.past {
		for _, old := range olds {
			if old.ended || !s.isTarget(old.p.pid, old.p.start) {
				continue
			}
			if old.ended = processEnded(old.p.pid, old.p.start); !old.ended {
				return false
			}
		}
	}
	return true
}

// resumed notes that the session has a live target, so its next end
// starts its waiting over.
func (s *session) resumed() {
	if s.local != nil && !s.local.ending {
		s.local.endBy, s.local.endMark = time.Time{}, 0
	}
}

// readyToDrain reports whether the targets' own records were all handled
// (settled) or the session gives up waiting for them, which is possible
// loss (cutOff).
func (s *session) readyToDrain() (bool, error) {
	if s.local != nil && s.local.gaveUp {
		return true, nil
	}
	ok, err := s.settled()
	if ok || err != nil || time.Now().Before(s.local.endBy) {
		return ok, err
	}
	s.local.gaveUp = true
	why := "a target has not ended yet, so records of the targets may be missing"
	if s.local.endMark != 0 {
		why = "not all records were read, so records of the targets may be missing"
	}
	return true, s.cutOff(followedDrainMax, why)
}

// drainStep takes the end of the session one step further, and reports
// whether the drain is cut off here. Without following it does nothing.
func (s *session) drainStep() (cut bool, err error) {
	l := s.local
	if l == nil {
		return false, nil
	}
	if !l.ending {
		ready, err := s.readyToDrain()
		if !ready || err != nil {
			return false, err
		}
		return false, s.beginDrain()
	}
	late := !time.Now().Before(l.endBy)
	if l.closing {
		if !late {
			return false, nil
		}
		return true, s.cutOff(followedRestMax, "sockets of the targets still changed state; "+
			"their last state changes may be missing")
	}
	came, err := s.endMarkCame()
	switch {
	case err != nil:
		return false, err
	case came:
		l.closing, l.endBy = true, time.Now().Add(followedRestMax)
	case late:
		return true, s.cutOff(followedDrainMax, "not all records were read, so some of followed processes, "+
			"and state changes of the targets' sockets, may be missing")
	}
	return false, nil
}

// beginDrain starts the second part. The followed processes would keep the
// stream busy, so they are no longer traced, nor are the children they
// forked meanwhile (stopPeer), and nothing new is followed.
func (s *session) beginDrain() error {
	l := s.local
	l.ending, l.endMark, l.endBy = true, 0, time.Now().Add(followedDrainMax)
	for pid, start := range s.live {
		if err := s.stopPeer(pid, start); err != nil {
			return err
		}
	}
	_, err := s.endMarkCame()
	return err
}

// stopPeer stops tracing pid, traced since start, if the session is in
// its final drain and only follows it. Records it made before still come.
func (s *session) stopPeer(pid uint32, start uint64) error {
	if s.local == nil || !s.local.ending || s.isTarget(pid, start) {
		return nil
	}
	return s.tr.RemoveTarget(pid)
}

// waitsForQuiet reports whether the drain ends once it is quiet. Until
// then, quiet says nothing.
func (s *session) waitsForQuiet() bool { return s.local == nil || s.local.closing }

// keepsDraining reports whether batch breaks the quiet. Any does, without
// following. With it, only a state change of a target's socket does: the
// targets' own records were handled, and the followed processes' sockets
// may go on closing for long. The records name a socket's process by its
// pid only. One no longer known counts as a target, and one whose pid was
// reused counts as the new process; followedRestMax bounds what that
// costs. Ask before the batch is handled, which gives its records back.
func (s *session) keepsDraining(batch []any) bool {
	if s.local == nil {
		return true
	}
	for _, rec := range batch {
		if r, ok := rec.(*types.TcpStateEvent); ok {
			if p := s.whose(r.Pid, r.Time); s.isTarget(p.pid, p.start) {
				return true
			}
		}
	}
	return false
}

// socketClosing reports whether a TCP socket in state (the kernel's
// include/net/tcp_states.h) was closed by its process and waits for the
// other end or a timer: FIN_WAIT1, FIN_WAIT2, LAST_ACK or CLOSING. That
// can take minutes after the process has ended, so the end of a session
// does not wait for it.
func socketClosing(state int32) bool {
	return state == 4 || state == 5 || state == 9 || state == 11
}

// drainEnd is why a drain that was cut off ended, or failed with err.
func drainEnd(err error) (string, error) {
	if err != nil {
		return schema.EndError, err
	}
	return schema.EndTargetsExited, nil
}

// cutOff gives up waiting after d. Nobody knows how many records are
// missing, if any, so the trace gets a drop event, and stderr says which
// they may be.
func (s *session) cutOff(d time.Duration, which string) error {
	_, _ = fmt.Fprintf(s.log, "iormesh: the final drain was cut off after %v: %s\n", d, which)
	return s.c.RecordCutOff()
}
