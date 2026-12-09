package correlate

import (
	"testing"

	"git.buetow.org/iormesh/internal/schema"
	"git.buetow.org/iormesh/internal/types"
)

// connectUntraced feeds a client connect (pid 100, fd 6) whose peer no
// session traces, so the socket's conn id waits for its fuse window and
// every later event queues behind it (decision #66).
func connectUntraced(t testing.TB, c *Correlator) feeder {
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
		peak = max(peak, c.queue.len())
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
// id), in seq order, and the socket whose fuse window was cut short is
// counted once, not once per event of it: its first early release gives
// it its conn id, so its later events are no longer waiting.
func TestHeldCapReleasesEarlyAndCounts(t *testing.T) {
	sink := &memSink{t: t}
	c := New(Config{Host: Host{ID: "h1", Project: "p"}, Sink: sink, MaxHeld: 10,
		ProcInfo: func(pid uint32) (string, uint64) { return "proc", 1000 + uint64(pid) }})
	f := connectUntraced(t, c)
	for range 50 {
		f.write(6, 1)
		if c.queue.len() > 10 {
			t.Fatalf("queue holds %d events, cap 10", c.queue.len())
		}
	}
	if got := c.FuseCutShort(); got != 1 {
		t.Fatalf("fuse windows cut short %d, want 1: one socket left early, whatever its events", got)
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

// cutThenEstablish feeds a slow client connect (pid 100, fd 6): its
// SYN_SENT record, then cut, which must make that record leave the queue
// unresolved before the connection is established (the cap of decision
// #66, or the fuse window itself), then the client's ESTABLISHED record
// and the traced server's accept (pid 200, fd 7) in the given order, and
// one write on each end.
func cutThenEstablish(t *testing.T, c *Correlator, sink *memSink, cut func(feeder), peerFirst bool) {
	now := uint64(100)
	client, other, server := feeder{t, c, 100, 101, &now}, feeder{t, c, 100, 102, &now}, feeder{t, c, 200, 201, &now}
	client.handle(&types.FdEvent{EventType: types.ENTER_FD_EVENT, TraceId: types.SYS_ENTER_CONNECT,
		Time: client.tick(), Pid: 100, Tid: 101, Fd: 6})
	client.handle(tcp(client.tick(), 0xA, 100, 6, tcpClose, synSent, "127.0.0.1:0", srv))
	cut(other)
	if len(sink.events) == 0 || sink.events[0].ConnID == "" {
		t.Fatalf("the SYN_SENT record was not released alone before the establish: %+v", sink.events)
	}
	establish := func() {
		client.handle(tcp(client.tick(), 0xA, 100, 6, synSent, tcpEstablished, cli, srv))
		client.exit(types.SYS_EXIT_CONNECT, 0)
	}
	accept := func() {
		server.handle(&types.AcceptEvent{EventType: types.ENTER_ACCEPT_EVENT, TraceId: types.SYS_ENTER_ACCEPT,
			Time: server.tick(), Pid: 200, Tid: 201, Fd: 3})
		server.handle(tcp(server.tick(), 0xB, 200, 7, types.TCP_STATE_SNAPSHOT, tcpEstablished, srv, cli))
		server.handle(&types.AcceptEvent{EventType: types.EXIT_ACCEPT_EVENT, TraceId: types.SYS_EXIT_ACCEPT,
			Time: server.tick(), Pid: 200, Tid: 201, Fd: -1, Ret: 7})
	}
	if peerFirst {
		accept()
		establish()
	} else {
		establish()
		accept()
	}
	client.write(6, 5)
	server.write(7, 5)
}

// TestSocketCutBeforeEstablishedKeepsOneConnID (review of task lt4): a
// socket whose first record left the queue alone before the connection
// was established has its conn id, and establishing later must neither
// replace it with a fused one (one socket's events under two conn ids,
// which the graph and the merge take for two connections) nor leave the
// socket in the table's waiting map, where nothing would ever remove it.
// The fuse window always had this path (a connect slower than 5 s); the
// cap of decision #66 reaches it sooner, so both are checked, with the
// other end established before and after.
func TestSocketCutBeforeEstablishedKeepsOneConnID(t *testing.T) {
	byCap := func(f feeder) { // more held events than MaxHeld (10)
		for range 20 {
			f.open("/tmp/x", 0, -2)
		}
	}
	byWindow := func(f feeder) { // the next record comes after the window
		*f.now += 6_000_000_000
		f.open("/tmp/x", 0, -2)
	}
	for _, tc := range []struct {
		name      string
		cut       func(feeder)
		peerFirst bool
	}{{"cap, peer first", byCap, true}, {"cap, peer second", byCap, false},
		{"window, peer first", byWindow, true}, {"window, peer second", byWindow, false}} {
		t.Run(tc.name, func(t *testing.T) {
			sink := &memSink{t: t}
			c := New(Config{Host: Host{ID: "h1", Project: "p"}, Sink: sink, MaxHeld: 10,
				ProcInfo: func(pid uint32) (string, uint64) { return "proc", 1000 + uint64(pid) }})
			cutThenEstablish(t, c, sink, tc.cut, tc.peerFirst)
			if err := c.Close(); err != nil {
				t.Fatal(err)
			}
			ids := map[string]int{}
			for _, e := range sink.events {
				if e.PID == 100 && e.ConnID != "" {
					ids[e.ConnID]++
				}
			}
			if len(ids) != 1 {
				t.Errorf("the client socket's events carry %d conn ids %v, want 1", len(ids), ids)
			}
			if n := len(c.socks.waiting); n != 0 {
				t.Errorf("%d sockets left waiting for a fuse after Close, want 0", n)
			}
		})
	}
}
