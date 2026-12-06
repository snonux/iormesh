package correlate

import (
	"reflect"
	"testing"

	"git.buetow.org/iormesh/internal/agentspool"
	"git.buetow.org/iormesh/internal/schema"
)

// The tests of whom a connection id's counter belongs to (task lu4, the
// review of 9u4; decisions.md #70): an id means something only inside
// its ring, so a later JVM under the same pid starts its counts anew,
// and nothing short of the ring's end resets them.

// oldClient is a client JVM loaded at its start whose ring holds /a and
// /b of connection object 1, from local to the server, both from before
// the session; the session has counted them (no event) when it returns.
func oldClient(t *testing.T, local string) (*joinTest, *fakeRing) {
	t.Helper()
	jt := newJoinTest(t)
	jt.atStart = true
	at := jt.now + 10_000_000
	a := jt.request(at-2_000_000, "/a", local, srvEnd)
	b := jt.request(at-1_000_000, "/b", local, srvEnd)
	a.ConnID, b.ConnID = 1, 1
	r := jt.ring(a, b, jt.watermark(at+1_000_000))
	r.id = agentspool.RingID{Dev: 1, Ino: 1}
	jt.j.TracedFrom(jvmPID, jvmStart, jt.mono(at))
	jt.now = at
	jt.unmarked(jvmPID, mainTID, "write", at+1000)
	jt.pollAt(at + defaultFuseWindowNS + defaultTimeout)
	if s := jt.j.Stats(); s.BeforeSession != 2 || s.HTTP != 0 {
		t.Fatalf("setup: stats %+v, want the two old requests counted, no event", s)
	}
	return jt, r
}

// later writes /c and /d of connection object 1 into r, on kernel
// connection conn (its tcp_state first; snapshot as sockOf's), ends the
// trace and returns the two requests' ordinals.
func (jt *joinTest) later(r *fakeRing, conn, snapshot string) []uint32 {
	jt.t.Helper()
	at := jt.now + 10_000_000
	jt.sockOf(jvmPID, at, conn, cliEnd, srvEnd, snapshot)
	c := jt.request(at+1_000_000, "/c", cliEnd, srvEnd)
	d := jt.request(at+2_000_000, "/d", cliEnd, srvEnd)
	c.ConnID, d.ConnID = 1, 1
	r.queue = append(r.queue, c, d, jt.watermark(at+40_000_000))
	jt.now = at
	jt.event(999, 1000, "write", at+60_000_000)
	jt.close()
	cli, _ := endSeqs(jt.t, jt.sink.events)
	return cli
}

// restart puts a second JVM under the pid: another incarnation, loaded
// at its start, born inside the session, its ring found and accepted.
func (jt *joinTest) restart() *fakeRing {
	jt.t.Helper()
	jt.inc = jvmStart + 1
	jt.j.cfg.ProcInfo = func(uint32) (string, uint64) { return "java", jt.inc }
	r := jt.ring()
	r.id = agentspool.RingID{Dev: 1, Ino: 2}
	jt.pollAt(jt.now + 1)
	jt.attach(jvmPID, jt.inc)
	if v := jt.j.jvms[jvmPID]; v == nil || v.start != jt.inc || !v.complete {
		jt.t.Fatalf("setup: the new JVM's ring was not accepted: %+v", v)
	}
	return r
}

// TestJavaJoinHTTPConnIDsPerIncarnation: a second JVM under the pid of
// one whose ring the session read numbers its connection objects from 1
// again, and its requests on object 1 are the first of their connection,
// not the dead JVM's object 1 continued (found by the review of 9u4:
// the counters were kept per pid and never dropped). Both ends of the
// first ring are tried: the new ring found while the old one is still
// read (accept closes it), and after the old JVM was retired.
func TestJavaJoinHTTPConnIDsPerIncarnation(t *testing.T) {
	for name, retired := range map[string]bool{"old ring replaced": false, "old ring retired": true} {
		t.Run(name, func(t *testing.T) {
			// The dead JVM's connection is long closed, and no kernel
			// connection of the session ties its counter to a close.
			jt, old := oldClient(t, "127.0.0.1:39999")
			if retired {
				jt.j.Exited(jvmPID, jt.now)
				jt.pollAt(jt.now + defaultFuseWindowNS + defaultTimeout + 1)
				if jt.j.jvms[jvmPID] != nil {
					t.Fatal("setup: the exited JVM was not retired")
				}
			}
			got := jt.later(jt.restart(), "c9", "")
			if !old.closed {
				t.Error("the first JVM's ring was not closed")
			}
			if want := []uint32{1, 2}; !reflect.DeepEqual(got, want) {
				t.Errorf("req_seq of the new JVM's requests %v, want %v", got, want)
			}
			if n := jt.j.conns.ids; n != 1 || len(jt.j.conns.idSeq) != 1 {
				t.Errorf("%d counters of %d rings kept, want the new JVM's one", n,
					len(jt.j.conns.idSeq))
			}
		})
	}
}

// TestJavaJoinHTTPConnIDsKeptInIncarnation is the other side: what
// happens to a ring during its JVM's life does not reset a counter. The
// ring is read at many polls, its file is found in the spool again, and
// it is handed over to another session and taken back unread: each time
// /c and /d are the third and fourth request of connection object 1. A
// ring another session did read during the handover is no longer
// complete (taken), and its connection, open before the session, is
// numbered no more.
func TestJavaJoinHTTPConnIDsKeptInIncarnation(t *testing.T) {
	handover := func(others bool) func(*joinTest, *fakeRing) {
		return func(jt *joinTest, r *fakeRing) {
			if ok, err := jt.j.Release(jvmPID, jvmStart); !ok || err != nil {
				jt.t.Fatalf("release: %v, %v", ok, err)
			}
			r.others = others
			if ok, err := jt.j.Retake(jvmPID, jvmStart); !ok || err != nil {
				jt.t.Fatalf("retake: %v, %v", ok, err)
			}
		}
	}
	for name, c := range map[string]struct {
		between func(*joinTest, *fakeRing)
		want    []uint32
	}{
		"read again": {func(jt *joinTest, _ *fakeRing) {
			jt.pollAt(jt.now + 1)
			jt.pollAt(jt.now + defaultScanEvery)
		}, []uint32{3, 4}},
		"found in the spool again": {func(jt *joinTest, r *fakeRing) {
			again := jt.ring()
			again.id = r.id
			jt.pollAt(jt.now + defaultScanEvery)
			if !again.closed || r.closed {
				jt.t.Fatalf("setup: second open closed %v, first %v", again.closed, r.closed)
			}
		}, []uint32{3, 4}},
		"handed over and taken back":        {handover(false), []uint32{3, 4}},
		"read by another session meanwhile": {handover(true), []uint32{0, 0}},
	} {
		t.Run(name, func(t *testing.T) {
			jt, r := oldClient(t, cliEnd)
			c.between(jt, r)
			got := jt.later(r, "c1", schema.SockSnapshotInitialClient)
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("req_seq %v, want %v", got, c.want)
			}
		})
	}
}

// TestIDSeqPerRing is the review's reproduction at the counter itself: a
// JVM's object 1 that never met a kernel connection leaves its counter,
// and another incarnation's object 1 starts at 1 beside it.
func TestIDSeqPerRing(t *testing.T) {
	jt := newJoinTest(t)
	a := newJVM(&fakeRing{}, jvmPID, jvmStart, 0, 0)
	b := newJVM(&fakeRing{}, jvmPID, jvmStart+1, 0, 0)
	a.complete, b.complete = true, true
	r := agentspool.HTTP{ConnID: 1, Version: "HTTP/1.1", Exchanges: 1}
	if got := jt.j.idSeq(a, "", r); got != 0 {
		t.Fatalf("a request without a kernel connection: ordinal %d, want 0", got)
	}
	if got := jt.j.idSeq(b, "c9", r); got != 1 {
		t.Errorf("another incarnation's first request of id 1: ordinal %d, want 1", got)
	}
	if got := jt.j.idSeq(a, "c1", r); got != 2 {
		t.Errorf("the first incarnation's second request: ordinal %d, want 2", got)
	}
}

// TestIDSeqStops: the stops of the count by id inside the session, each
// on a connection that had numbered one request: the stopping request
// gets no ordinal, and neither does any later one of the connection
// object — while another object of the JVM keeps counting, unless the
// stop is the JVM's (a lost HTTP record, which may be of any connection).
func TestIDSeqStops(t *testing.T) {
	plain := agentspool.HTTP{ConnID: 1, Version: "HTTP/1.1", Exchanges: 1}
	stop := func(change func(*agentspool.HTTP)) agentspool.HTTP {
		r := plain
		change(&r)
		return r
	}
	for name, c := range map[string]struct {
		stop      agentspool.HTTP
		lost      agentspool.Losses // reported from the stop on
		wantOther uint32            // the next ordinal of object 2
	}{
		"HTTP/2":    {stop: stop(func(r *agentspool.HTTP) { r.Version = "HTTP/2.0" }), wantOther: 2},
		"unordered": {stop: stop(func(r *agentspool.HTTP) { r.Unordered = true }), wantOther: 2},
		"redirect":  {stop: stop(func(r *agentspool.HTTP) { r.Exchanges = 2 }), wantOther: 2},
		"a lost HTTP record": {stop: plain,
			lost: agentspool.Losses{DroppedHTTP: 1}},
	} {
		t.Run(name, func(t *testing.T) {
			jt := newJoinTest(t)
			ring := &lossyRing{fakeRing: &fakeRing{}}
			v := newJVM(ring, jvmPID, jvmStart, 0, 0)
			v.complete = true
			other := plain
			other.ConnID = 2
			if a, b := jt.j.idSeq(v, "c1", plain), jt.j.idSeq(v, "c2", other); a != 1 || b != 1 {
				t.Fatalf("before the stop: ordinals %d, %d; want 1, 1", a, b)
			}
			ring.losses = c.lost
			if got := jt.j.idSeq(v, "c1", c.stop); got != 0 {
				t.Errorf("the stopping request: ordinal %d, want 0", got)
			}
			if got := jt.j.idSeq(v, "c1", plain); got != 0 {
				t.Errorf("a request after the stop: ordinal %d, want 0", got)
			}
			if got := jt.j.idSeq(v, "c2", other); got != c.wantOther {
				t.Errorf("another connection object: ordinal %d, want %d", got, c.wantOther)
			}
		})
	}
}

// TestIDCountersLeaveWithRing: a closed ring's counters stay while one
// of its records is still queued — it is numbered when it leaves the
// queue, and a counter dropped before would give it ordinal 1 — and go
// with the last one; a ring with nothing queued loses them at its close.
func TestIDCountersLeaveWithRing(t *testing.T) {
	jt := newJoinTest(t)
	v := newJVM(&fakeRing{}, jvmPID, jvmStart, 0, 0)
	v.complete = true
	r := agentspool.HTTP{ConnID: 1, Version: "HTTP/1.1", Exchanges: 1}
	if got := jt.j.idSeq(v, "c1", r); got != 1 {
		t.Fatalf("first request: ordinal %d, want 1", got)
	}
	v.from = 1000 // the queued record is from before the session: no event
	jt.j.addHTTP(v, r)
	jt.j.closeRing(v, false)
	if n := jt.j.conns.ids; n != 1 {
		t.Fatalf("%d counters after the close, a record still queued; want 1", n)
	}
	if err := jt.j.emitHTTP(); err != nil {
		t.Fatal(err)
	}
	x := jt.j.conns
	if x.ids != 0 || len(x.idSeq) != 0 {
		t.Errorf("counters after the closed ring's last record: %d, %v; want none", x.ids, x.idSeq)
	}
	w := newJVM(&fakeRing{}, jvmPID, jvmStart+1, 0, 0)
	w.complete = true
	jt.j.idSeq(w, "", r)
	jt.j.closeRing(w, false)
	if x.ids != 0 || len(x.idSeq) != 0 {
		t.Errorf("counters after the close of a ring with nothing queued: %d, %v", x.ids, x.idSeq)
	}
}
