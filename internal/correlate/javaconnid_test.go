package correlate

import (
	"reflect"
	"testing"

	"git.buetow.org/iormesh/internal/agentspool"
	"git.buetow.org/iormesh/internal/schema"
)

// The tests of req_seq by the agent's per-connection id (task 9u4,
// decisions.md #70): a connection open before the session is numbered by
// the id its records carry, when the ring has held every request of the
// JVM, and the requests from before the session take their ordinals too.

// idCase is one history of connection c1, open at the session's start,
// between a client (jvmPID) and a server (peerPID) whose records carry
// connection ids. The client's connection object has id 1 in its ring.
type idCase struct {
	cliStart, srvStart bool // the ring's AtStart
	srvRead            bool // an earlier session read the server's ring
	// reuse: before the client's connection another client process
	// held the same port and sent the server /x and /y on a connection
	// object the server's agent numbered 1; the server's id for c1 is
	// then 2.
	reuse bool
	// noIDs: the records carry none (an agent of ring version 8).
	noIDs bool
	// exchanges is the exchange count of request /b (0: one).
	exchanges uint32
	// wantCli, wantSrv are the ordinals in request order of the
	// session's own events (/c and /d).
	wantCli, wantSrv []uint32
}

func idCases() map[string]idCase {
	return map[string]idCase{
		"both at start": {cliStart: true, srvStart: true,
			wantCli: []uint32{3, 4}, wantSrv: []uint32{3, 4}},
		// The server counted another client's /x and /y on the same
		// four-tuple before: they are another connection object's.
		"port reused, other server connection earlier": {cliStart: true, srvStart: true,
			reuse: true, wantCli: []uint32{3, 4}, wantSrv: []uint32{3, 4}},
		// Each end numbers by its own ring: one that was loaded late
		// gives none, the other still does.
		"server attached late": {cliStart: true,
			wantCli: []uint32{3, 4}, wantSrv: []uint32{0, 0}},
		"client attached late": {srvStart: true,
			wantCli: []uint32{0, 0}, wantSrv: []uint32{3, 4}},
		"server read before": {cliStart: true, srvStart: true, srvRead: true,
			wantCli: []uint32{3, 4}, wantSrv: []uint32{0, 0}},
		// An agent of ring version 8 writes no id: the strict rule.
		"no ids": {cliStart: true, srvStart: true, noIDs: true,
			wantCli: []uint32{0, 0}, wantSrv: []uint32{0, 0}},
		// A request that took two exchanges (a redirect) before the
		// session stops the count on that connection: no ordinal after.
		"redirect before the session": {cliStart: true, srvStart: true, exchanges: 2,
			wantCli: []uint32{0, 0}, wantSrv: []uint32{0, 0}},
	}
}

// TestJavaJoinHTTPOpenConnectionByID: a connection open before the
// session is numbered by the connection id its requests carry, in rings
// loaded at the JVM's start and read by no one else; no (conn_id,
// req_seq) ever names two paths.
func TestJavaJoinHTTPOpenConnectionByID(t *testing.T) {
	for name, c := range idCases() {
		t.Run(name, func(t *testing.T) {
			cli, srv := c.run(t)
			if !reflect.DeepEqual(cli, c.wantCli) || !reflect.DeepEqual(srv, c.wantSrv) {
				t.Errorf("req_seq client %v, server %v; want %v, %v", cli, srv, c.wantCli,
					c.wantSrv)
			}
		})
	}
}

func (c idCase) run(t *testing.T) (cli, srv []uint32) {
	t.Helper()
	jt := newJoinTest(t)
	at := jt.now + 10_000_000
	id := func(r agentspool.HTTP, conn uint64) agentspool.HTTP {
		if !c.noIDs {
			r.ConnID = conn
		}
		return r
	}
	srvID := uint64(1)
	var cliRecs, srvRecs []agentspool.Record
	if c.reuse {
		srvID = 2
		for i, p := range []string{"/x", "/y"} {
			s := id(jt.request(at-9_000_000+uint64(i)*1_000_000, p, srvEnd, cliEnd), 1)
			s.Server = true
			srvRecs = append(srvRecs, s)
		}
	}
	for i, p := range []string{"/a", "/b", "/c", "/d"} {
		done := at - 2_000_000 + uint64(i)*1_000_000 // /a, /b before the session
		if i >= 2 {
			done = at + 10_000_000 + uint64(i)*1_000_000
		}
		s := id(jt.request(done-100, p, srvEnd, cliEnd), srvID)
		s.Server = true
		q := id(jt.request(done, p, cliEnd, srvEnd), 1)
		if p == "/b" && c.exchanges > 0 {
			s.Exchanges, q.Exchanges = c.exchanges, c.exchanges
		}
		srvRecs = append(srvRecs, s)
		cliRecs = append(cliRecs, q)
	}
	cr := jt.ring(append(cliRecs, jt.watermark(at+40_000_000))...)
	sr := jt.ring(append(srvRecs, jt.watermark(at+40_000_000))...)
	cr.hdr.AtStart, sr.hdr.AtStart = c.cliStart, c.srvStart
	sr.hdr.PID, sr.others = peerPID, c.srvRead
	jt.j.TracedFrom(jvmPID, jvmStart, jt.mono(at))
	jt.j.TracedFrom(peerPID, jvmStart, jt.mono(at))
	jt.now = at
	jt.unmarked(jvmPID, mainTID, "write", at+1000)
	jt.unmarked(peerPID, mainTID, "write", at+1000)
	jt.sockOf(jvmPID, at+5_000_000, "c1", cliEnd, srvEnd, schema.SockSnapshotInitialClient)
	jt.sockOf(peerPID, at+5_000_000, "c1", srvEnd, cliEnd, schema.SockSnapshotInitialServer)
	jt.event(999, 1000, "write", at+60_000_000)
	jt.close()
	return endSeqs(t, jt.sink.events)
}

// TestIDCountersPurgedAndBounded: a counter goes with the kernel
// connection it was tied to when that connection's close is purged, and
// the counters stop at their bound for good — a counter started late
// would pair wrongly — while the earlier ones keep counting.
func TestIDCountersPurgedAndBounded(t *testing.T) {
	jt := newJoinTest(t)
	v := newJVM(&fakeRing{}, jvmPID, jvmStart, 0, 0)
	v.complete = true
	r := agentspool.HTTP{ConnID: 1, Version: "HTTP/1.1", Exchanges: 1}
	if got := jt.j.idSeq(v, "c1", r); got != 1 {
		t.Fatalf("first request of id 1: ordinal %d, want 1", got)
	}
	x := jt.j.conns
	x.closed = append(x.closed, closedConn{key: connKey{jvmPID, "c1"}, at: 10})
	x.keys[connKey{jvmPID, "c1"}] = nil
	x.purge(10+1000, 100)
	if len(x.idSeq) != 0 || x.ids != 0 || len(x.idsOf) != 0 {
		t.Errorf("counters after the purge: %v (%d), %v; want none", x.idSeq, x.ids, x.idsOf)
	}
	for i := uint64(1); i <= maxIDCounters; i++ {
		x.setID(idKey{v.ringKey(), 1000 + i}, 1)
	}
	if got := jt.j.idSeq(v, "c2", agentspool.HTTP{ConnID: 5, Version: "HTTP/1.1", Exchanges: 1}); got != 0 || !x.idFull {
		t.Errorf("past the bound: ordinal %d, full %v; want 0, true", got, x.idFull)
	}
	if got := jt.j.idSeq(v, "c3", agentspool.HTTP{ConnID: 1001, Version: "HTTP/1.1", Exchanges: 1}); got != 2 {
		t.Errorf("a counter already running: ordinal %d, want 2", got)
	}
}
