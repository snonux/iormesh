package cli

import (
	"fmt"
	"slices"
)

// The seeding of the sockets that the processes a session takes on hold
// already (decision #35), once per round of the trace loop and beside it
// (decision #54, task mq4). A round is one turn of the loop: one batch of
// records, one collection of finished lookups or one tick. Each take-on
// only asks (askSeeding); at the end of the round (endRound) one seeding
// starts for every take-on asked so far, on a goroutine of its own, unless
// one runs already. Then the round's requests wait, and all that wait
// share the one seeding that starts as soon as the running one has ended
// (seedEnded): at most one runs and at most one waits. The loop itself
// waits only in flushSeeding: at the session's start, before the drain
// switch and at its end.
//
// A pass walks the whole host's file table (bpf.Tracer.SeedSockets), a few
// to some ten milliseconds on a laptop (TestSeedPassCost), which the loop
// spent before #54 on every take-on, reading no record meanwhile.

// seeding is the session's state of it. Only the session's goroutine
// touches it; the goroutine of a pass only calls the tracer's SeedSockets
// and sends its result.
type seeding struct {
	// asked says a take-on needs a seeding that has not started yet, and
	// queued holds the lines of the followed peers and the port's new
	// owners among them (task 4s4), and the owner line of a peer that
	// became the owner behind its peer line (sayBehind, task 7t4).
	asked  bool
	queued []takenPeer
	// running says a pass runs, covered are the lines it prints when it
	// has ended, and done receives its result.
	running bool
	covered []takenPeer
	done    chan error
}

func newSeeding() *seeding { return &seeding{done: make(chan error, 1)} }

// askSeeding notes that a take-on of this round needs a seeding: its peers
// and new owners get their lines once a seeding that begins after now has
// ended.
func (s *session) askSeeding(peers ...takenPeer) {
	s.seeds.asked = true
	s.seeds.queued = append(s.seeds.queued, peers...)
}

// sayBehind gives t, a followed peer that became the port's owner
// (moveHolder, task 7t4), its owner line once the seeding its peer line
// waits for has ended: it joins that line, queued or covered by the
// running pass, after it, with the form of that pass's result. It adds no
// seeding. If the peer's line is out already, so was its seeding, and the
// owner line comes at once.
func (s *session) sayBehind(t takenPeer) {
	sd := s.seeds
	for _, lines := range []*[]takenPeer{&sd.covered, &sd.queued} {
		if slices.ContainsFunc(*lines, func(w takenPeer) bool { return w.p == t.p }) {
			*lines = append(*lines, t)
			return
		}
	}
	s.sayFollowing(t, true)
}

// endRound ends a round of the trace loop: if a take-on asked for a
// seeding and none runs, one starts now for all of them.
func (s *session) endRound() {
	if s.seeds.asked && !s.seeds.running {
		s.startSeeding()
	}
}

// startSeeding starts a pass for every request made so far.
func (s *session) startSeeding() {
	sd, tr := s.seeds, s.tr
	sd.asked, sd.running = false, true
	sd.covered, sd.queued = sd.queued, nil
	go func() { sd.done <- tr.SeedSockets() }()
}

// seedDone receives the result of the running pass; nil if none runs, so
// a select on it waits for nothing then.
func (s *session) seedDone() <-chan error {
	if !s.seeds.running {
		return nil
	}
	return s.seeds.done
}

// seedEnded takes the result err of the pass that ran. A failure costs
// only the connections opened before their process was taken on, so it is
// said on stderr and the session goes on. Each peer or owner it covered
// gets its line (sayFollowing), the plain one if it worked. A seeding that
// waited starts now.
func (s *session) seedEnded(err error) {
	sd := s.seeds
	sd.running = false
	if err != nil {
		_, _ = fmt.Fprintf(s.log, "iormesh: connections opened before the session stay unseen: %v\n", err)
	}
	for _, t := range sd.covered {
		s.sayFollowing(t, err == nil)
	}
	sd.covered = nil
	if sd.asked {
		s.startSeeding()
	}
}

// flushSeeding waits for the running pass and runs the one that waits, so
// every take-on so far has its seeding and its line: at most two passes.
func (s *session) flushSeeding() {
	s.endRound()
	for s.seeds.running {
		s.seedEnded(<-s.seeds.done)
	}
}
