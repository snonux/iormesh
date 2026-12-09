package correlate

import "git.buetow.org/iormesh/internal/schema"

// queueBlock is how many events one block of the held queue stores: 256
// entries of 544 bytes are 139 KB, so the queue's cap of 65 536 events
// (DefaultMaxHeld) is 257 blocks, and a queue that empties gives all but
// two of them back.
const queueBlock = 256

// heldQueue is the correlator's queue of events waiting to be emitted,
// oldest first: blocks of queueBlock entries, filled at the tail and
// emptied at the head, an entry never moved once it is stored.
//
// It was one slice grown by append. That is free while every event
// leaves at once, the common case, but a socket event waiting for its
// fuse holds everything behind it (release), and a slice of 544-byte
// entries past 256 of them grows by a quarter and copies all it holds
// each time: filling it to the cap of decision #66 allocated and copied
// about five times its final size (190 MB for 35 MB of events), into
// memory the kernel had to fault in, while the target's burst ran. The
// tracer then read the ring over three times slower than without the
// connection, the 16 MiB ring filled and a third of the burst's records
// were lost (task 2v4, docs/spikes/s3-overhead/following.md). The array
// also stayed as large for the rest of the session.
type heldQueue struct {
	// blocks holds the queued events; every block but the last is full.
	blocks [][]queued
	// head is the index of the oldest event in blocks[0]: the entries
	// before it have left.
	head int
	size int
	// spare is one emptied block kept for the next one needed, so a
	// queue whose length crosses a block's edge back and forth does not
	// allocate at every crossing.
	spare []queued
}

// len is how many events the queue holds.
func (q *heldQueue) len() int { return q.size }

// push stores an event at the tail.
func (q *heldQueue) push(ev schema.Event, sock *sockState) {
	last := len(q.blocks) - 1
	if last < 0 || len(q.blocks[last]) == queueBlock {
		q.blocks = append(q.blocks, q.newBlock())
		last++
	}
	q.blocks[last] = append(q.blocks[last], queued{ev: ev, sock: sock})
	q.size++
}

// newBlock is an empty block: the spare one, or a new one.
func (q *heldQueue) newBlock() []queued {
	if b := q.spare; b != nil {
		q.spare = nil
		return b
	}
	return make([]queued, 0, queueBlock)
}

// front is the oldest event, by pointer: an entry is 544 bytes, and each
// copy of one was a measurable share of the per-event budget (task ud4).
// The queue must not be empty. The pointer is good until pop.
func (q *heldQueue) front() *queued { return &q.blocks[0][q.head] }

// pop drops the oldest event. Its entry is cleared, so no block holds a
// stale socket or string for the GC. The common case, the only event
// leaving, rewinds the one block onto itself, so push stores the next
// event without allocating (decision #25's budget); a spent block that
// has a successor becomes the spare, in place of the one kept before.
func (q *heldQueue) pop() {
	b := q.blocks[0]
	b[q.head] = queued{}
	q.head++
	q.size--
	if q.head < len(b) {
		return
	}
	q.head = 0
	if len(q.blocks) == 1 {
		q.blocks[0] = b[:0]
		return
	}
	q.spare = b[:0]
	q.blocks[0] = nil
	q.blocks = q.blocks[1:]
}
