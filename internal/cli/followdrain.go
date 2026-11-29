package cli

import (
	"fmt"
	"time"
)

// followedDrainMax is the last resort of the final drain of a session
// that follows local peers (drainQuiet): far longer than the records in
// flight take. A variable so tests need not wait that long.
var followedDrainMax = 30 * time.Second

// beginDrain starts the final drain of a session that follows local
// peers: its targets have exited (over). The followed processes would
// keep the stream busy, so they are no longer traced, nor are the
// children they forked meanwhile (stopPeer), and nothing new is
// followed. Then it asks for a mark behind the targets' last records
// (bpf.Tracer.MarkDrain). Without following there is nothing to do.
func (s *session) beginDrain() error {
	if s.local == nil {
		return nil
	}
	s.local.ending = true
	for pid, start := range s.live {
		if err := s.stopPeer(pid, start); err != nil {
			return err
		}
	}
	return s.tr.MarkDrain()
}

// stopPeer stops tracing pid, traced since start, if the session is in
// its final drain and only follows it. Records it made before still come.
func (s *session) stopPeer(pid uint32, start uint64) error {
	if s.local == nil || !s.local.ending || s.isTarget(pid, start) {
		return nil
	}
	return s.tr.RemoveTarget(pid)
}

// drained reports whether the final drain has all the targets' records.
func (s *session) drained() bool { return s.local == nil || s.local.marked }

// cutOff gives up on the final drain: records were still arriving, or the
// mark never came. However many are not handled, they are lost, so the
// trace gets a drop event and stderr says which ones they may be.
func (s *session) cutOff() error {
	which := "the targets' last records may be among them"
	if s.drained() {
		which = "the targets' records are complete"
	}
	_, _ = fmt.Fprintf(s.log, "iormesh: the final drain was cut off after %v; records are lost, and %s\n",
		followedDrainMax, which)
	return s.c.RecordCutOff()
}
