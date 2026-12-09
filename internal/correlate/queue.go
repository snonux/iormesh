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
	c.queue.push(ev, sock)
}

// release emits queued events from the head while each is ready: not a
// socket event, or one whose conn id is known, or one whose fuse window
// has passed (it then becomes unresolved). force releases everything. A
// socket event still waiting for its fuse also leaves, unresolved and
// counted, while the queue holds more than cfg.MaxHeld events: a target
// with a connection to an untraced peer queued every later event for
// the whole window, 0.8 GB for a 0.5 s burst (task lt4, decision #66).
// Seq order is kept: the head leaves first, and so does everything
// behind it that is ready. An event the sink refused has left too, like
// those before it: the trace ends on a sink error.
func (c *Correlator) release(force bool) error {
	for c.queue.len() > 0 {
		q := c.queue.front()
		if q.sock != nil && q.sock.connID == "" {
			if !force && c.now < q.sock.deadline(c.cfg.FuseWindowNS) {
				if c.queue.len() <= c.cfg.MaxHeld {
					break
				}
				// Once per socket: resolveAlone gives it its conn id,
				// so its later events pass the check above.
				c.fuseCut++
			}
			c.resolverOf(q.sock).resolveAlone(q.sock)
		}
		err := c.emit(q)
		c.queue.pop()
		if err != nil {
			return err
		}
	}
	return nil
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
