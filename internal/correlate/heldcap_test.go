package correlate

import (
	"testing"

	"git.buetow.org/iormesh/internal/schema"
	"git.buetow.org/iormesh/internal/types"
)

// connectUntraced feeds a client connect (pid 100, fd 6) whose peer no
// session traces, so the socket's conn id waits for its fuse window and
// every later event queues behind it (decision #66).
func connectUntraced(t *testing.T, c *Correlator) feeder {
	now := uint64(100)
	f := feeder{t, c, 100, 101, &now}
	f.handle(&types.FdEvent{EventType: types.ENTER_FD_EVENT, TraceId: types.SYS_ENTER_CONNECT,
		Time: f.tick(), Pid: 100, Tid: 101, Fd: 6})
	f.handle(tcp(f.tick(), 0xA, 100, 6, tcpClose, synSent, "127.0.0.1:0", srv))
	f.handle(tcp(f.tick(), 0xA, 100, 6, synSent, tcpEstablished, cli, srv))
	f.exit(types.SYS_EXIT_CONNECT, 0)
	return f
}

// TestHeldQueueBounded is the reproduction of task lt4: a burst of
// socket events behind a connection whose other end is untraced must not
// grow the queue with the burst. The bound is generous (a burst of
// 200 000 against a default far below it); before the cap the queue
// held every event of the fuse window.
func TestHeldQueueBounded(t *testing.T) {
	c, sink := newTest(t)
	f := connectUntraced(t, c)
	const burst, bound = 200_000, 150_000
	peak := 0
	for range burst {
		f.write(6, 1) // the clock moves 20 ns a call: far inside the window
		peak = max(peak, len(c.queue))
	}
	if peak > bound {
		t.Fatalf("queue peaked at %d events for a burst of %d, want <= %d", peak, burst, bound)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	if got := len(byKind(sink.events, schema.KindWrite)); got != burst {
		t.Fatalf("%d writes emitted, want all %d: early release must lose none", got, burst)
	}
}

// TestHeldCapReleasesEarlyAndCounts checks the cap's semantics with a
// small one: the oldest events leave at once, unresolved (their own conn
// id), in seq order, and every early release is counted.
func TestHeldCapReleasesEarlyAndCounts(t *testing.T) {
	sink := &memSink{t: t}
	c := New(Config{Host: Host{ID: "h1", Project: "p"}, Sink: sink, MaxHeld: 10,
		ProcInfo: func(pid uint32) (string, uint64) { return "proc", 1000 + uint64(pid) }})
	f := connectUntraced(t, c)
	for range 50 {
		f.write(6, 1)
		if len(c.queue) > 10 {
			t.Fatalf("queue holds %d events, cap 10", len(c.queue))
		}
	}
	if c.FuseCutShort() == 0 {
		t.Fatal("early releases were not counted")
	}
	var last uint64
	for _, e := range sink.events {
		if e.Seq != last+1 {
			t.Fatalf("seq %d after %d: order broken", e.Seq, last)
		}
		last = e.Seq
		if e.Event == schema.KindWrite && e.ConnID == "" {
			t.Fatalf("early-released write %+v has no conn id", e)
		}
	}
	if len(sink.events) == 0 {
		t.Fatal("nothing was released early")
	}
}
