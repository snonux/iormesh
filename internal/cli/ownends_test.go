package cli

import (
	"testing"
	"time"

	"iormesh/internal/target"
	"iormesh/internal/types"
)

// inNS puts a record's socket into the network namespace ns.
func inNS(r *types.TcpStateEvent, ns uint32) *types.TcpStateEvent {
	r.Netns = ns
	return r
}

// connectRecord and acceptRecord are the two ends' first records of one
// connection, from port 40000 to port 8080.
func connectRecord(pid, ns uint32) *types.TcpStateEvent {
	return inNS(tcpRecord(pid, tcpSynSentRec, tcpEstablishedRec, 40000, 8080), ns)
}

func acceptRecord(pid, ns uint32) *types.TcpStateEvent {
	return inNS(tcpRecord(pid, types.TCP_STATE_SNAPSHOT, tcpEstablishedRec, 8080, 40000), ns)
}

// TestFollowSkipsOwnEnds: a connection whose two ends the session traces
// needs no lookup, whichever end comes first. Any doubt that it is one
// connection — another or an unknown namespace, an end that closed, or
// one seen too long ago — keeps the lookup.
func TestFollowSkipsOwnEnds(t *testing.T) {
	cases := []struct {
		name    string
		first   *types.TcpStateEvent
		between func(ft *followTest)
		second  *types.TcpStateEvent
		want    int
	}{
		{"connect first", connectRecord(10, 7), nil, acceptRecord(20, 7), 0},
		{"accept first", acceptRecord(20, 7), nil, connectRecord(10, 7), 0},
		{"another namespace", connectRecord(10, 7), nil, acceptRecord(20, 8), 2},
		{"unknown namespace", connectRecord(10, 0), nil, acceptRecord(20, 0), 2},
		{"the first end closed", connectRecord(10, 7), func(ft *followTest) {
			ft.handle(inNS(tcpRecord(10, tcpEstablishedRec, tcpCloseRec, 40000, 8080), 7))
		}, acceptRecord(20, 7), 2},
		{"long ago", connectRecord(10, 7), func(ft *followTest) {
			ft.s.local.now = func() time.Time { return time.Now().Add(2 * ownEndFor) }
		}, acceptRecord(20, 7), 2},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ft := newFollowTest(t, runConfig{})
			ft.up(20)
			ft.reveal(10, 20)
			ft.handle(c.first)
			if c.between != nil {
				c.between(ft)
			}
			ft.handle(c.second)
			if n := len(ft.s.local.finder.pending); n != c.want {
				t.Fatalf("%d lookups wait, want %d", n, c.want)
			}
		})
	}
}

// TestFollowOwnEndsLowerHops: a connection that needs no lookup still
// counts: its ends are linked, and a shorter path through it lets a peer
// the limit refused be followed.
func TestFollowOwnEndsLowerHops(t *testing.T) {
	ft := newFollowTest(t, runConfig{followHops: 2})
	ft.up(20, 30, 40)
	ft.reveal(10, 20)
	ft.reveal(20, 30)
	ft.reveal(30, 40)
	ft.wantAdded(20, 30)
	ft.handle(connectRecord(10, 7))
	ft.handle(acceptRecord(30, 7))
	if h, _ := ft.s.local.graph.traced(incarnation{30, 1}); h != 1 {
		t.Fatalf("pid 30 is at hop %d, want 1", h)
	}
	ft.wantAdded(20, 30, 40)
}

// TestFollowOwnEndsBounded: the ends remembered stay bounded.
func TestFollowOwnEndsBounded(t *testing.T) {
	ft := newFollowTest(t, runConfig{})
	for i := range uint32(maxOwnEnds + 10) {
		ft.handle(inNS(tcpRecord(10, tcpSynSentRec, tcpEstablishedRec, 1000+i, 8080), 7))
	}
	if n := len(ft.s.local.ends); n == 0 || n > maxOwnEnds {
		t.Fatalf("%d ends remembered, want 1 to %d", n, maxOwnEnds)
	}
}

// TestFollowGoneChild: a traced process's child that has exited before
// its fork record is handled, and a child of that one, still have their
// connections looked up, through the ancestor that lives, and reveal the
// peer. They are no process the session waits for, are forgotten after a
// while, and the pid's next process takes their place. A child of an
// unknown process has no one to be looked up through.
func TestFollowGoneChild(t *testing.T) {
	ft := newFollowTest(t, runConfig{})
	ft.up(20)
	for _, f := range [][2]uint32{{10, 11}, {11, 12}, {99, 13}} {
		ft.starts[f[1]] = 0 // gone
		rec := forkOf(f[0], f[1])
		rec.Time = 123456
		ft.handle(rec)
	}
	ft.handle(connectRecord(12, 7))
	ft.handle(connectRecord(13, 7))
	if n := len(ft.s.local.finder.pending); n != 1 {
		t.Fatalf("%d lookups wait, want pid 12's alone", n)
	}
	for q := range ft.s.local.finder.pending {
		if q.PID != 12 || q.NetNS != 7 || q.Kin[0].PID != 11 || q.Kin[1] != (target.Holder{PID: 10, StartNS: 1}) {
			t.Fatalf("query %+v, want pid 12 with ancestors 11 and 10", q)
		}
		if q.StartNS%uint64(time.Millisecond) == 0 {
			t.Fatalf("start %d may be a real process's", q.StartNS)
		}
		ft.result(target.PeerResult{Query: q, Holders: []target.Holder{{PID: 20, StartNS: 1}}})
	}
	ft.wantAdded(20)
	ft.wantLog(1, "following pid 20 (hop 1)")
	if ft.s.live[12] != 0 {
		t.Fatalf("the gone child counts as live since %d", ft.s.live[12])
	}

	ft.s.local.now = func() time.Time { return time.Now().Add(2 * exitedPeerFor) }
	if err := ft.s.retryPeers(); err != nil {
		t.Fatal(err)
	}
	if n := len(ft.s.local.gone); n != 0 {
		t.Fatalf("%d gone children are remembered for good", n)
	}
	ft.up(12)
	ft.starts[12] = 1
	ft.handle(forkOf(10, 12))
	if _, ok := ft.s.local.graph.traced(incarnation{12, 1}); !ok {
		t.Fatal("the pid's next process is not traced")
	}
}

// TestFollowQueryNamespace: a lookup names the record's namespace and the
// process's traced ancestors, nearest first, so it can still be answered
// when a short-lived child has gone.
func TestFollowQueryNamespace(t *testing.T) {
	ft := newFollowTest(t, runConfig{})
	ft.up(11, 12)
	ft.handle(forkOf(10, 11))
	ft.handle(forkOf(11, 12))
	ft.handle(connectRecord(12, 7))
	if n := len(ft.s.local.finder.pending); n != 1 {
		t.Fatalf("%d lookups wait, want 1", n)
	}
	for q := range ft.s.local.finder.pending {
		kin := [3]target.Holder{{PID: 11, StartNS: 1}, {PID: 10, StartNS: 1}}
		if q.NetNS != 7 || q.PID != 12 || q.Kin != kin {
			t.Fatalf("query %+v, want pid 12 in namespace 7 with ancestors %v", q, kin)
		}
	}
}
