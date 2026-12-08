package correlate

import "git.buetow.org/iormesh/internal/schema"

// queued is an event waiting to be emitted. A socket event waits until its
// socket's conn id is known, and every event behind it waits too, so the
// sink sees seq order.
type queued struct {
	ev   schema.Event
	sock *sockState
}

// enqueue numbers ev and appends it. Seq is assigned here, in completion
// order, so it stays gap-free whatever the queue holds back. In a pod it
// also stamps the pod object (pod.go), the one place every event of the
// correlator passes while its process's state is current.
func (c *Correlator) enqueue(ev schema.Event, sock *sockState) {
	c.seq++
	ev.Seq = c.seq
	if c.hostPod != nil {
		ev.Pod = c.podOf(ev.PID, ev.PIDInc)
	}
	c.queue = append(c.queue, queued{ev: ev, sock: sock})
}

// release emits queued events from the head while each is ready: not a
// socket event, or one whose conn id is known, or one whose fuse window
// has passed (it then becomes unresolved). force releases everything. A
// socket event still waiting for its fuse also leaves, unresolved and
// counted, while the queue holds more than cfg.MaxHeld events: a target
// with a connection to an untraced peer queued every later event for
// the whole window, 0.8 GB for a 0.5 s burst (task lt4, decision #66).
// Seq order is kept: the head leaves first, and so does everything
// behind it that is ready.
func (c *Correlator) release(force bool) error {
	n := 0
	for ; n < len(c.queue); n++ {
		// By pointer: a queued event is ~400 bytes, and each copy of it
		// was a measurable share of the per-event budget (task ud4).
		q := &c.queue[n]
		if q.sock != nil && q.sock.connID == "" {
			if !force && c.now < q.sock.deadline(c.cfg.FuseWindowNS) {
				if len(c.queue)-n <= c.cfg.MaxHeld {
					break
				}
				// Once per socket: resolveAlone gives it its conn id,
				// so its later events pass the check above.
				c.fuseCut++
			}
			c.resolverOf(q.sock).resolveAlone(q.sock)
		}
		if err := c.emit(q); err != nil {
			c.queue = c.queue[n+1:]
			return err
		}
	}
	c.dequeue(n)
	return nil
}

// dequeue drops the first n queued events. The common case — every event
// released at once — rewinds the slice onto its own array instead of
// slicing it forward, so enqueue appends without reallocating per event
// (decision #25's budget); the released entries are cleared first, so the
// array holds no stale sockets or strings for the GC.
func (c *Correlator) dequeue(n int) {
	if n == len(c.queue) {
		clear(c.queue)
		c.queue = c.queue[:0]
		return
	}
	c.queue = c.queue[n:]
}

// emit hands q's event to the sink, completed in place: the entry is
// being released, and the sink borrows it only for the call.
func (c *Correlator) emit(q *queued) error {
	ev := &q.ev
	if q.sock != nil {
		ev.ConnID = q.sock.connID
		c.graph.connected(ev.PID, ev.PIDInc, q.sock.connID, q.sock.fused)
	}
	if ev.ConnID == "" {
		// tcp_seq names bytes of a connection; without one the merge
		// could match it to nothing (schema validateStreamSeq).
		ev.Args.TCPSeq = nil
	}
	return c.cfg.Sink.Event(ev)
}

// resolverOf is the table that pairs s: its own, or the TCP table.
func (c *Correlator) resolverOf(s *sockState) resolver {
	if s.table != nil {
		return s.table
	}
	return c.socks
}
