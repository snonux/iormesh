package claims

import (
	"encoding/binary"
	"fmt"
)

// A hand-over request (decision #58, task rq4). A session that follows a
// JVM and reads its agent ring gives the ring up when another live
// session traces that JVM as a target. The request is that session's
// target_map entry, read through the same verified copies the claims are
// (decision #55): root-only state that ends with the session, kill -9
// included. Nothing is written for it.

// stateTraced is maps.h's IORMESH_STATE_TRACED; timeMask its time bits.
const (
	stateTraced = 2
	timeMask    = 1<<62 - 1
)

// tickNS is one USER_HZ tick: /proc shows a start rounded down to it, the
// kernel's word holds it exact. Both are on the raw boot clock (the
// caller's start is target.ProcFS.Stat's). A tracer in a time namespace
// whose boottime offset is no multiple of the tick has starts that are
// no tick multiples; asks then misses the request of a process whose
// /proc start the fraction moved into the tick before the exact one's
// (some processes, not all): a kept limit (decision #68).
const tickNS = 10_000_000

// Targeted reports whether another verified tracer has pid, whose start
// /proc shows as start (ns), as a target: an entry in its target_map. For
// a tracer of the session's own build the entry's word must be TRACED
// with that process's start (rounded down to /proc's tick) or 0, unknown:
// a word of an earlier process of the pid (a lost exit record), a pending
// verdict or a take-on not activated yet asks for nothing. Another
// build's entry asks unless its word is withdrawn (NONE). follow_map
// entries never ask: two followers never take a ring from each other.
// The session's own maps never ask. ErrGone: the process has exited; any
// other error is ErrCannotLook. Call Round first to know new tracers.
func (s *Scanner) Targeted(pid uint32, start uint64) (bool, error) {
	st, err := s.proc.readStatus(pid)
	if gone(err) {
		return false, fmt.Errorf("pid %d: %w", pid, ErrGone)
	}
	if err != nil {
		return false, fmt.Errorf("%w: pid %d: %v", ErrCannotLook, pid, err)
	}
	for tpid, t := range s.tracers {
		if tpid == s.self {
			continue
		}
		key, ok, err := s.keyIn(t, pid, st.nstgid)
		if err != nil || !ok {
			if err != nil {
				return false, err
			}
			continue
		}
		asked, err := targetIn(t, key, start)
		if asked || err != nil {
			return asked, err
		}
	}
	return false, nil
}

// targetIn says whether t's target_map has an entry for key that asks
// for the ring of the process started at start.
func targetIn(t *tracer, key uint32, start uint64) (bool, error) {
	for _, m := range t.maps {
		if m.Info().MapName() != "target_map" {
			continue
		}
		v, ok, err := m.Lookup(key)
		if err != nil {
			return false, fmt.Errorf("%w: map of tracer %d: %v", ErrCannotLook, t.pid, err)
		}
		if ok && asks(t, v, start) {
			return true, nil
		}
	}
	return false, nil
}

// asks reads one target_map value (maps.h: the word's state in its top two
// bits, its time below).
func asks(t *tracer, value []byte, start uint64) bool {
	if len(value) < 8 {
		return !t.same
	}
	w := binary.NativeEndian.Uint64(value)
	state, at := w>>62, w&timeMask
	if !t.same {
		return state != 0
	}
	return state == stateTraced && (at == 0 || at/tickNS == start/tickNS)
}
