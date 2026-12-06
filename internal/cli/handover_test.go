package cli

import (
	"errors"
	"slices"
	"testing"

	"git.buetow.org/iormesh/internal/correlate"
)

// fakeHolder is a Java join's rings for the hand-over: it records what
// was released and taken back.
type fakeHolder struct {
	rings    []correlate.RingProc
	released []uint32
	retaken  []uint32
	busy     bool // Retake finds the ring still read by the other session
	// releaseErr is Release's error after it handed the ring over: its
	// last read's table error, say.
	releaseErr error
	// sig gets a token on every Release (never blocking), for tests that
	// run a drain in a goroutine and wait for its hand-over.
	sig chan struct{}
}

func (h *fakeHolder) Rings() []correlate.RingProc { return slices.Clone(h.rings) }

func (h *fakeHolder) set(pid uint32, released bool) {
	for i := range h.rings {
		if h.rings[i].PID == pid {
			h.rings[i].Released = released
		}
	}
}

func (h *fakeHolder) Release(pid uint32, _ uint64) (bool, error) {
	h.released = append(h.released, pid)
	h.set(pid, true)
	select {
	case h.sig <- struct{}{}:
	default:
	}
	return true, h.releaseErr
}

func (h *fakeHolder) Retake(pid uint32, _ uint64) (bool, error) {
	if h.busy {
		return false, nil
	}
	h.retaken = append(h.retaken, pid)
	h.set(pid, false)
	return true, nil
}

// handoverTest is a following session that traces target 10 and follows
// 20, both JVMs whose rings its join reads.
func handoverTest(t *testing.T) (*followTest, *fakeClaims, *fakeHolder) {
	ft, fc := newClaimsTest(t)
	ft.up(20)
	ft.reveal(10, 20)
	ft.wantAdded(20)
	fc.targeted = map[uint32]bool{}
	h := &fakeHolder{sig: make(chan struct{}, 16), rings: []correlate.RingProc{{PID: 10, Start: ft.start(10)}, {PID: 20, Start: ft.start(20)}}}
	old := handRings
	handRings = func(*session) ringHolder { return h }
	t.Cleanup(func() { handRings = old })
	return ft, fc, h
}

// TestHandoverFollowedOnly (decision #58): a followed JVM's ring goes to the
// session that targets it, once, and is named once; the session's own
// target keeps its ring whoever else targets it.
func TestHandoverFollowedOnly(t *testing.T) {
	ft, fc, h := handoverTest(t)
	ft.retry()
	if len(h.released) != 0 {
		t.Fatalf("released %v with no request", h.released)
	}
	fc.targeted[10], fc.targeted[20] = true, true
	ft.retry()
	ft.retry()
	if !slices.Equal(h.released, []uint32{20}) {
		t.Fatalf("released %v, want the followed 20 once, never the target 10", h.released)
	}
	ft.wantLog(1, "java ring of pid 20 handed over")
}

// TestHandoverBack: once nobody targets it, the ring is taken back; while
// the other session still reads it, the retake waits.
func TestHandoverBack(t *testing.T) {
	ft, fc, h := handoverTest(t)
	fc.targeted[20] = true
	ft.retry()
	fc.targeted[20] = false
	h.busy = true
	ft.retry()
	if len(h.retaken) != 0 {
		t.Fatalf("retaken %v while the ring is busy", h.retaken)
	}
	h.busy = false
	ft.retry()
	if !slices.Equal(h.retaken, []uint32{20}) {
		t.Fatalf("retaken %v, want 20", h.retaken)
	}
	ft.wantLog(1, "java ring of pid 20 read again")
}

// TestHandoverFailedLookKeeps: a session that cannot see the other
// sessions keeps its rings and says so once; once it can, it hands over.
func TestHandoverFailedLookKeeps(t *testing.T) {
	ft, fc, h := handoverTest(t)
	fc.targeted[20] = true
	fc.targetErr = errors.New("map 7 has no holder")
	ft.retry()
	ft.retry()
	if len(h.released) != 0 {
		t.Fatalf("released %v without a look", h.released)
	}
	ft.wantLog(1, "java rings of followed processes kept for now: map 7 has no holder")
	fc.targetErr = nil
	ft.retry()
	if !slices.Equal(h.released, []uint32{20}) {
		t.Fatalf("released %v, want 20 once the look works", h.released)
	}
	ft.wantLog(1, "handed over on request again")
}

// TestHandoverReleaseErrorEnds (task wq4): an error of a Release that
// handed the ring over (its last read's table error, which poll treats as
// fatal) ends the trace as poll's would; the session does not claim it
// kept its rings.
func TestHandoverReleaseErrorEnds(t *testing.T) {
	ft, fc, h := handoverTest(t)
	fc.targeted[20] = true
	h.releaseErr = errors.New("java table broken")
	if err := ft.s.retryPeers(); err == nil || err.Error() != "java table broken" {
		t.Fatalf("retryPeers = %v, want the release's error", err)
	}
	ft.wantLog(1, "java ring of pid 20 handed over")
	ft.wantLog(0, "kept for now")
}
