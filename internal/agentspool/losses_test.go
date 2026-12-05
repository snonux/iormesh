package agentspool

import (
	"sync/atomic"
	"testing"
)

// The loss counters a session reports (decision #60, task zr4): the
// agent's header counters run for the ring's lifetime, and a session
// counts only the drops since the last reader emptied the ring.

// fillAndDrop writes brackets until the ring is full, then one more
// bracket and one HTTP record as long as a bracket, which the agent
// drops and counts.
func fillAndDrop(t *testing.T, w *testWriter) {
	t.Helper()
	for w.bracket(Bracket{Hook: 1}) {
	}
	if w.raw(typeHTTP, make([]byte, bracketLen-wordLen)) {
		t.Fatal("an HTTP record fit into a full ring")
	}
}

// TestLossesOfAnEarlierSession: the first session lags, the agent drops,
// and the session reads the ring empty and ends. A second session on the
// same ring lost nothing: neither its total nor its HTTP drops (which
// stop req_seq) may carry the first session's.
func TestLossesOfAnEarlierSession(t *testing.T) {
	path, w := newTestRing(t, testCap)
	first := openRing(t, path)
	fillAndDrop(t, w)
	drainAll(t, first)
	if l := first.Losses(); l.DroppedHTTP != 1 || l.DroppedBrackets != 1 {
		t.Fatalf("first session's losses %+v, want one bracket and one http", l)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	second := openRing(t, path)
	if !w.bracket(Bracket{Hook: 2}) || len(drainAll(t, second)) != 1 {
		t.Fatal("the second session did not read its record")
	}
	if l := second.Losses(); l != (Losses{}) {
		t.Errorf("second session's losses %+v, want none", l)
	}
}

// TestLossesOfTheGap: drops after the last reader emptied the ring belong
// to the next one, whose records they would have been among (records from
// before a session still take their req_seq, so its numbering is not
// sound): the second session counts them.
func TestLossesOfTheGap(t *testing.T) {
	path, w := newTestRing(t, testCap)
	first := openRing(t, path)
	fillAndDrop(t, w)
	drainAll(t, first)
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	fillAndDrop(t, w)
	second := openRing(t, path)
	drainAll(t, second)
	want := Losses{DroppedBrackets: 1, DroppedHTTP: 1, DroppedBytes: 2 * bracketLen}
	if l := second.Losses(); l != want {
		t.Errorf("second session's losses %+v, want the gap's %+v", l, want)
	}
}

// TestLossesOfAReaderThatStopsShort: a reader that ends without emptying
// the ring marks nothing, so the next one counts every drop: the records
// left behind and the dropped ones were in the same stretch.
func TestLossesOfAReaderThatStopsShort(t *testing.T) {
	path, w := newTestRing(t, testCap)
	first := openRing(t, path)
	fillAndDrop(t, w)
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	second := openRing(t, path)
	drainAll(t, second)
	if l := second.Losses(); l.DroppedHTTP != 1 || l.DroppedBrackets != 1 {
		t.Errorf("second session's losses %+v, want the bracket and the http", l)
	}
}

// TestLossesOfAHandover: a ring given up (decision #58) after a drain
// that emptied it is taken by the next session without the giver's drops.
func TestLossesOfAHandover(t *testing.T) {
	path, w := newTestRing(t, testCap)
	giver := openRing(t, path)
	fillAndDrop(t, w)
	drainAll(t, giver)
	if err := giver.Give(); err != nil {
		t.Fatal(err)
	}
	taker := openRing(t, path)
	drainAll(t, taker)
	if l := taker.Losses(); l != (Losses{}) {
		t.Errorf("taker's losses %+v, want none", l)
	}
	if l := giver.Losses(); l.DroppedHTTP != 1 {
		t.Errorf("giver's losses %+v, want its http drop kept", l)
	}
	if err := taker.Close(); err != nil {
		t.Fatal(err)
	}
	if err := giver.Take(); err != nil {
		t.Fatal(err)
	}
	if l := giver.Losses(); l.DroppedHTTP != 1 {
		t.Errorf("giver's losses after taking it back %+v, want its http drop kept", l)
	}
}

// TestLossesOfADrainShortOfTheHead: a drain stopped by a record reserved
// but not yet published did not reach the drops behind it, so it marks
// nothing and the next session counts them.
func TestLossesOfADrainShortOfTheHead(t *testing.T) {
	path, w := newTestRing(t, testCap)
	first := openRing(t, path)
	w.bracket(Bracket{Hook: 1})
	off := w.reserve(bracketLen, typeBracket)
	fillAndDrop(t, w)
	if got := drainAll(t, first); len(got) != 1 {
		t.Fatalf("first drain read %d records, want the one before the reserved", len(got))
	}
	w.publish(off, bracketLen, typeBracket)
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	second := openRing(t, path)
	drainAll(t, second)
	if l := second.Losses(); l.DroppedHTTP != 1 || l.DroppedBrackets != 1 {
		t.Errorf("second session's losses %+v, want the bracket and the http", l)
	}
}

// TestLossesMarkPastTheCounters: the traced user owns the file and may
// write the mark; one past the agent's counters is ignored, so every
// drop counts, as without a mark.
func TestLossesMarkPastTheCounters(t *testing.T) {
	path, w := newTestRing(t, testCap)
	atomic.AddUint64(w.ptr(offDropped+8*typeHTTP), 2)
	atomic.StoreUint64(w.ptr(offMark+8*typeHTTP), 5)
	if l := openRing(t, path).Losses(); l.DroppedHTTP != 2 {
		t.Errorf("losses %+v, want both http drops", l)
	}
}

// TestHeaderAtStart (task 0s4): the load word's bit 0 says the agent was
// loaded at the JVM's start; an older agent's zero says not, and the
// reserved bits say nothing.
func TestHeaderAtStart(t *testing.T) {
	for word, want := range map[uint64]bool{0: false, 1: true, 2: false, 3: true} {
		path, w := newTestRing(t, testCap)
		atomic.StoreUint64(w.ptr(offLoaded), word)
		if got := openRing(t, path).Header().AtStart; got != want {
			t.Errorf("load word %d: AtStart %v, want %v", word, got, want)
		}
	}
}

// TestReadByOthers (task 0s4): a reader learns whether someone else
// consumed records before its Take — a tail past 0 at the first, one
// moved since its Give at a later Take — and not when only it read.
func TestReadByOthers(t *testing.T) {
	path, w := newTestRing(t, testCap)
	first := openRing(t, path)
	if first.ReadByOthers() {
		t.Error("the first reader of an unread ring says others read it")
	}
	w.bracket(Bracket{Hook: 1})
	drainAll(t, first)
	retake := func() {
		t.Helper()
		if err := first.Give(); err != nil {
			t.Fatal(err)
		}
		if err := first.Take(); err != nil {
			t.Fatal(err)
		}
	}
	retake()
	if first.ReadByOthers() {
		t.Error("taken back with nobody reading between, it says others read it")
	}
	if err := first.Give(); err != nil {
		t.Fatal(err)
	}
	second := openRing(t, path)
	if !second.ReadByOthers() {
		t.Error("a second reader of a read ring says nobody read it")
	}
	w.bracket(Bracket{Hook: 2})
	drainAll(t, second)
	if err := second.Close(); err != nil {
		t.Fatal(err)
	}
	if err := first.Take(); err != nil {
		t.Fatal(err)
	}
	if !first.ReadByOthers() {
		t.Error("taken back after another read it, it says nobody did")
	}
	retake()
	if first.ReadByOthers() {
		t.Error("taken back again with nobody between, it still says others read it")
	}
}
