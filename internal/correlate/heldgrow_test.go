package correlate

import (
	"runtime"
	"testing"
	"unsafe"

	"git.buetow.org/iormesh/internal/schema"
	"git.buetow.org/iormesh/internal/types"
)

// heldFileWrites feeds n writes on a file fd of the feeder's process
// from two reused records, so the test side allocates nothing per call
// and what the correlator allocates is the held queue's.
func heldFileWrites(f feeder, n int) {
	enter := &types.FdEvent{EventType: types.ENTER_FD_EVENT, TraceId: types.SYS_ENTER_WRITE,
		Pid: f.pid, Tid: f.tid, Fd: 7}
	exit := &types.RetEvent{EventType: types.EXIT_RET_EVENT, TraceId: types.SYS_EXIT_WRITE,
		Pid: f.pid, Tid: f.tid, Ret: 1}
	for range n {
		enter.Time = f.tick()
		f.handle(enter)
		exit.Time = f.tick()
		f.handle(exit)
	}
}

// TestHeldQueueGrowsWithoutCopying is the reproduction of task 2v4: the
// events that wait behind a connection to an untraced peer must cost the
// memory they take once, not once per growth of the queue. The queue was
// one slice grown by append, which past 256 entries grows by a quarter
// and copies everything held each time: filling it to the cap of decision
// #66 allocated and copied about five times its final size (190 MB for
// 35 MB of events), all of it while the target's burst ran, and the
// tracer read the ring over three times slower than without the connection
// until the ring was full (docs/spikes/s3-overhead/following.md, "Where
// the hold-back's time went"). The bound is twice an entry's size for
// each held event; the copying queue took more than five times.
func TestHeldQueueGrowsWithoutCopying(t *testing.T) {
	c, sink := newTest(t)
	f := connectUntraced(t, c)
	const held = 60_000 // under DefaultMaxHeld: nothing leaves
	emitted := len(sink.events)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	heldFileWrites(f, held)
	runtime.ReadMemStats(&after)
	if got := len(sink.events) - emitted; got != 0 {
		t.Fatalf("%d events left the queue during the fill, want all %d held", got, held)
	}
	per := (after.TotalAlloc - before.TotalAlloc) / held
	if limit := 2 * uint64(unsafe.Sizeof(queued{})); per > limit {
		t.Fatalf("holding an event allocated %d bytes, want <= %d (an entry is %d): the queue copies what it holds as it grows",
			per, limit, unsafe.Sizeof(queued{}))
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	if got := len(sink.events) - emitted; got < held {
		t.Fatalf("%d events emitted after Close, want at least the %d held", got, held)
	}
}

// TestHeldQueueOrderAcrossBlocks drives the queue alone over several
// blocks: events leave in the order they came whatever the mix of push
// and pop, len counts them, the entry at the head does not move while
// others are pushed behind it, and a queue that emptied keeps only the
// block it fills next and one spare, not what a burst made it hold.
func TestHeldQueueOrderAcrossBlocks(t *testing.T) {
	var q heldQueue
	next, want := uint64(0), uint64(0)
	push := func(n int) {
		for range n {
			next++
			q.push(schema.Event{Seq: next}, nil)
		}
	}
	pop := func(n int) {
		t.Helper()
		for range n {
			want++
			if got := q.front().ev.Seq; got != want {
				t.Fatalf("seq %d at the head, want %d", got, want)
			}
			q.pop()
		}
	}
	push(1)
	head := q.front()
	push(3*queueBlock + 7)
	if q.front() != head {
		t.Fatal("the head's entry moved while the queue grew")
	}
	pop(queueBlock + 1) // into the second block
	push(2 * queueBlock)
	if got, want := q.len(), 4*queueBlock+7; got != want {
		t.Fatalf("len %d, want %d", got, want)
	}
	pop(q.len())
	if q.len() != 0 || len(q.blocks) != 1 || len(q.blocks[0]) != 0 || q.head != 0 {
		t.Fatalf("emptied queue: len %d, %d blocks, head %d; want one empty block", q.len(), len(q.blocks), q.head)
	}
	push(1) // the common case: one event in, one out, on the same block
	pop(1)
	if len(q.blocks) != 1 || cap(q.blocks[0]) != queueBlock {
		t.Fatalf("after one more event: %d blocks, cap %d", len(q.blocks), cap(q.blocks[0]))
	}
}
