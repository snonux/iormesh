package correlate

import (
	"testing"

	"git.buetow.org/iormesh/internal/schema"
	"git.buetow.org/iormesh/internal/types"
)

// TestExitBegunBeforeTracing (decision #63, task 2s4): the first record
// of a thread is the exit of a read that thread was blocked in when the
// session began - a server waiting for its next request. Its enter ran
// before any program was attached, so no session could have it: the exit
// is counted as a call begun before tracing, not as an unpaired exit,
// and makes no event. The thread's next read pairs as always.
func TestExitBegunBeforeTracing(t *testing.T) {
	c, sink := newTest(t)
	now := uint64(0)
	f := feeder{t, c, 10, 11, &now}
	f.exit(types.SYS_EXIT_READ, 4)
	f.read(3, 8)
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	if c.Unpaired() != 0 || c.BeforeTracing() != 1 {
		t.Fatalf("unpaired %d, begun before tracing %d; want 0 and 1", c.Unpaired(), c.BeforeTracing())
	}
	if reads := byKind(sink.events, schema.KindRead); len(reads) != 1 || reads[0].Ret != 8 {
		t.Fatalf("reads %+v, want the paired one alone", reads)
	}
}

// TestExitWithoutEnterAfterACall is #63's negative: once a thread has
// made a call in the session, an exit without its enter can no longer
// be one begun before tracing - its enter was lost (or another call's
// was pending) - so it stays an unpaired exit.
func TestExitWithoutEnterAfterACall(t *testing.T) {
	c, sink := newTest(t)
	now := uint64(0)
	f := feeder{t, c, 10, 11, &now}
	f.read(3, 8)
	f.exit(types.SYS_EXIT_READ, 4) // its enter lost
	f.write(3, 2)
	f.exit(types.SYS_EXIT_WRITE, 2) // its enter lost too
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	if c.Unpaired() != 2 || c.BeforeTracing() != 0 {
		t.Fatalf("unpaired %d, begun before tracing %d; want 2 and 0", c.Unpaired(), c.BeforeTracing())
	}
	if len(sink.events) != 2 {
		t.Fatalf("%d events, want the paired read and write", len(sink.events))
	}
}
