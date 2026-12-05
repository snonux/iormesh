package correlate

import (
	"errors"
	"fmt"
	"slices"

	"git.buetow.org/iormesh/internal/agentspool"
)

// Handing a ring over (decision #58, task rq4). A ring has one reader
// (decision #45), and the agent keeps the spool of its first load, so a
// JVM that one session follows and another traces as a target would give
// the target's session no Java data while the follower reads. The session
// decides when to hand a ring over (cli, on the other session's
// target_map entry); the join does it: it reads the ring once more, gives
// its lock up without unlinking it (agentspool.Ring.Give), and decides the
// JVM's later events at once as none, counted (JavaStats.HandedOver), as
// no bracket of theirs will come. Retake takes it back once nobody asks.

// RingProc names a ring the join holds by its process, and whether it is
// handed over.
type RingProc struct {
	PID      uint32
	Start    uint64 // the process's start, /proc's, ns
	Released bool
}

// Rings lists the rings the join reads or has handed over, by pid.
func (j *JavaJoin) Rings() []RingProc {
	out := make([]RingProc, 0, len(j.jvms))
	for _, v := range j.jvms {
		out = append(out, RingProc{PID: v.pid, Start: v.start, Released: v.released})
	}
	slices.SortFunc(out, func(a, b RingProc) int { return int(a.PID) - int(b.PID) })
	return out
}

// Release hands the ring of process pid, started at start, over: it is
// read once more and given up. ok says it was the join's to give; a ring
// of another incarnation, or one handed over already, is left alone. With
// ok, the ring is handed over even when err is set: err is that last
// read's error, fatal as Poll's is (a table error), or the give-up's.
func (j *JavaJoin) Release(pid uint32, start uint64) (ok bool, err error) {
	v := j.jvms[pid]
	if v == nil || v.start != start || v.released {
		return false, nil
	}
	err = j.drain(v)
	v.released = true
	if gerr := v.ring.Give(); gerr != nil {
		err = errors.Join(err, fmt.Errorf("java ring, pid %d: hand over: %w", pid, gerr))
	}
	return true, err
}

// Retake takes a handed-over ring of process pid, started at start, back:
// ok says it is read again from the next poll. A ring another session
// still reads (agentspool.ErrBusy) waits: ok false, no error. A ring
// that fails its checks now is closed and named, as accept does.
func (j *JavaJoin) Retake(pid uint32, start uint64) (ok bool, err error) {
	v := j.jvms[pid]
	if v == nil || v.start != start || !v.released {
		return false, nil
	}
	err = v.ring.Take()
	switch {
	case errors.Is(err, agentspool.ErrBusy):
		return false, nil
	case err != nil:
		j.closeRing(v, false)
		delete(j.jvms, pid)
		j.warn(fmt.Errorf("java ring, pid %d: not read again: %w", pid, err))
		return false, nil
	}
	j.taken(v)
	v.released = false
	return true, nil
}
