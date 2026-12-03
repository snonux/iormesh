package claims

import (
	"encoding/binary"
	"errors"
	"testing"
)

// traced is a target_map value whose word is state with time ns.
func traced(state, ns uint64) []byte {
	v := make([]byte, 16)
	binary.NativeEndian.PutUint64(v, state<<62|ns)
	return v
}

// TestTargeted (decision #58): a hand-over is asked for by a process's
// entry in another verified tracer's target_map, TRACED with the start of
// the very process asked about, or 0. An entry in its follow_map, a word
// of another process of the pid, a pending verdict or a word not
// activated yet asks for nothing; another build's entry asks unless it is
// withdrawn; the session's own maps never ask.
func TestTargeted(t *testing.T) {
	h := newFakeHost(t)
	h.process(1, 0, "tracer/iormesh", 10)
	tm, fm := h.tracer(100, true, 16, 0, 0)
	om, _ := h.tracer(110, false, 16, 0, 0)
	own := h.addMap(5, "target_map", 16384, false)
	h.holdMap(1, 5)
	const start = 60 * 10_000_000 // /proc's start of every asked process: 60 ticks
	tm.values[200] = traced(2, start+1234)
	fm.values[201] = traced(2, start)
	tm.values[202] = traced(2, start+10_000_000) // the pid's next process
	tm.values[203] = traced(3, start)            // PENDING
	tm.values[204] = traced(1, start)            // UNANN
	tm.values[205] = traced(2, 0)                // TRACED, start unknown
	om.values[210] = traced(1, 5)
	om.values[211] = traced(0, start)
	own.values[220] = traced(2, start)
	want := map[uint32]bool{200: true, 201: false, 202: false, 203: false, 204: false, 205: true,
		210: true, 211: false, 220: false, 230: false}
	for pid := range want {
		h.process(pid, 1, "other/sshd", 60)
	}
	s := h.scanner()
	round(t, s)
	for pid, w := range want {
		got, err := s.Targeted(pid, start)
		if err != nil {
			t.Fatalf("Targeted(%d): %v", pid, err)
		}
		if got != w {
			t.Errorf("pid %d: targeted %v, want %v", pid, got, w)
		}
	}
	if _, err := s.Targeted(999, start); !errors.Is(err, ErrGone) {
		t.Errorf("a gone process: %v, want ErrGone", err)
	}
}
