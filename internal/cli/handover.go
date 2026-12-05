package cli

import (
	"errors"
	"fmt"

	"git.buetow.org/iormesh/internal/claims"
	"git.buetow.org/iormesh/internal/correlate"
	"git.buetow.org/iormesh/internal/types"
)

// Handing a followed JVM's ring over (decision #58, task rq4). A session
// that follows a JVM may read its agent ring; when another live session
// traces that JVM as a target, the ring is that session's to read: the
// follower gives it up (correlate.JavaJoin.Release) and takes it back once
// nobody asks any more (Retake). The request is the other session's
// target_map entry, read through the claims (claims.Scanner.Targeted):
// root-only state, gone with that session. Only a ring of a process this
// session follows yields; a target of any kind keeps its ring, as
// overlapping explicit sessions always have (decision #45). A session that
// cannot look keeps its rings and says so once.

// ringHolder is what the hand-over needs of the Java join; *JavaJoin
// implements it.
type ringHolder interface {
	Rings() []correlate.RingProc
	Release(pid uint32, start uint64) (bool, error)
	Retake(pid uint32, start uint64) (bool, error)
}

// handRings is the join whose rings the hand-over looks at, nil without
// one; a variable so tests hand in a fake.
var handRings = func(s *session) ringHolder {
	if s.java == nil || s.java.join == nil {
		return nil
	}
	return s.java.join
}

// handOver runs on every tick of a following session (retryPeers): each
// ring of a followed process another session targets is handed over, and
// each handed over that nobody targets any more is taken back.
func (s *session) handOver() {
	l := s.local
	if l == nil || l.claims == nil {
		return
	}
	j := handRings(s)
	if j == nil {
		return
	}
	var due []correlate.RingProc
	for _, r := range j.Rings() {
		if r.Released || s.followedOnly(incarnation{r.PID, r.Start}) {
			due = append(due, r)
		}
	}
	if len(due) == 0 {
		return
	}
	if err := l.claims.Round(); err != nil {
		s.handFailed(err)
		return
	}
	for _, r := range due {
		if err := s.handOne(j, r); err != nil {
			s.handFailed(err)
			return
		}
	}
	s.handWorks()
}

// handOne hands one ring over, or takes it back. A process that has
// exited is left to the join's retirement.
func (s *session) handOne(j ringHolder, r correlate.RingProc) error {
	asked, err := s.local.claims.Targeted(r.PID, r.Start)
	switch {
	case errors.Is(err, claims.ErrGone):
		return nil
	case err != nil:
		return err
	case asked && !r.Released:
		ok, err := j.Release(r.PID, r.Start)
		if ok {
			_, _ = fmt.Fprintf(s.log, "iormesh: java ring of pid %d handed over to the session that "+
				"traces it as a target (decision #58)\n", r.PID)
		}
		return err
	case !asked && r.Released:
		ok, err := j.Retake(r.PID, r.Start)
		if ok {
			_, _ = fmt.Fprintf(s.log, "iormesh: java ring of pid %d read again: no other session "+
				"targets it\n", r.PID)
		}
		return err
	}
	return nil
}

// followedOnly says whether this session traces p only as followed: its
// class in the kernel is followed and the session has not made it a
// target (decision #48, #52).
func (s *session) followedOnly(p incarnation) bool {
	g := s.local.graph
	return g.gives(p, types.ClassFollowed) && !g.gives(p, types.ClassTarget)
}

// handFailed says once that the followed JVMs' rings are kept because the
// session cannot see what the other sessions trace; handWorks says once
// that it can again.
func (s *session) handFailed(err error) {
	if s.local.handDown {
		return
	}
	s.local.handDown = true
	_, _ = fmt.Fprintf(s.log, "iormesh: java rings of followed processes kept for now: %v (decision #58)\n",
		err)
}

func (s *session) handWorks() {
	if !s.local.handDown {
		return
	}
	s.local.handDown = false
	_, _ = fmt.Fprintf(s.log, "iormesh: java rings of followed processes handed over on request again\n")
}
