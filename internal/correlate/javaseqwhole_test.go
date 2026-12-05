package correlate

import (
	"fmt"
	"reflect"
	"testing"

	"git.buetow.org/iormesh/internal/agentspool"
	"git.buetow.org/iormesh/internal/schema"
)

// The tests of req_seq across two JVMs whose rings tell different
// stretches of one connection's history (task 0s4): a server whose ring
// an earlier session read, or whose agent a later session loaded, holds
// fewer of the connection's requests than its client, so counting each
// end from its first record pairs the wrong requests.

// peerPID is the server JVM of these tests; jvmPID is the client.
const peerPID = 88

// The connection's ends: the client's port 40000, the server's 8080.
const (
	cliEnd = "127.0.0.1:40000"
	srvEnd = "127.0.0.1:8080"
)

// wholeCase is one history of the connection c1 between the client JVM
// (jvmPID) and the server JVM (peerPID).
type wholeCase struct {
	// snapshot: c1 was open when the session began (its tcp_state is an
	// initial snapshot); else the session sees it established at at.
	snapshot bool
	// takeAt is how long after at the session takes the rings (its
	// clock at their first event); 0: before at.
	takeAt uint64
	// srvCreated is how long after at the server's agent created its
	// ring; 0: before at.
	srvCreated uint64
	// srvRead: an earlier session read the server's ring (its tail was
	// past 0 at the take).
	srvRead bool
	// srvFrom is the first of the client's four requests whose server
	// record the server's ring still holds (0: all of them).
	srvFrom int
	// wantCli and wantSrv are the ends' ordinals, in request order.
	wantCli, wantSrv []uint32
}

func wholeCases() map[string]wholeCase {
	return map[string]wholeCase{
		// Works today and stays: both rings whole since before c1.
		"both whole": {wantCli: []uint32{1, 2, 3, 4}, wantSrv: []uint32{1, 2, 3, 4}},
		// An earlier session read the server's ring up to /c: c1's first
		// two requests are gone from it.
		"server read before, open connection": {snapshot: true, srvRead: true, srvFrom: 2,
			wantCli: []uint32{0, 0, 0, 0}, wantSrv: []uint32{0, 0}},
		"server read before, connection before the take": {takeAt: 500, srvRead: true,
			srvFrom: 2, wantCli: []uint32{1, 2, 3, 4}, wantSrv: []uint32{0, 0}},
		// Read before, but c1 began after this session took the ring:
		// all of c1 is in it.
		"server read before, connection after the take": {srvRead: true,
			wantCli: []uint32{1, 2, 3, 4}, wantSrv: []uint32{1, 2, 3, 4}},
		// The server's agent came after c1's first two requests.
		"server agent loaded later": {srvCreated: 2500, srvFrom: 2,
			wantCli: []uint32{1, 2, 3, 4}, wantSrv: []uint32{0, 0}},
		// A connection open when the session began has no known start:
		// no ring can be shown to hold all of it.
		"open connection, rings whole": {snapshot: true,
			wantCli: []uint32{0, 0, 0, 0}, wantSrv: []uint32{0, 0, 0, 0}},
	}
}

// TestJavaJoinHTTPEndsWholeOnly: an end numbers a connection only when
// its ring holds every request the connection carried, and no two
// requests of different paths ever pair by (conn_id, req_seq).
func TestJavaJoinHTTPEndsWholeOnly(t *testing.T) {
	for name, c := range wholeCases() {
		t.Run(name, func(t *testing.T) {
			cli, srv := c.run(t)
			if !reflect.DeepEqual(cli, c.wantCli) || !reflect.DeepEqual(srv, c.wantSrv) {
				t.Errorf("req_seq client %v, server %v; want %v, %v", cli, srv, c.wantCli,
					c.wantSrv)
			}
		})
	}
}

// run traces the case and returns each end's ordinals, failing on a
// wrong pair.
func (c wholeCase) run(t *testing.T) (cli, srv []uint32) {
	t.Helper()
	jt := newJoinTest(t)
	at := jt.now + 10_000
	paths := []string{"/a", "/b", "/c", "/d"}
	var cliRecs, srvRecs []agentspool.Record
	for i, p := range paths {
		done := at + 1000 + uint64(i)*1000
		if i >= c.srvFrom {
			s := jt.request(done-100, p, srvEnd, cliEnd)
			s.Server = true
			srvRecs = append(srvRecs, s)
		}
		cliRecs = append(cliRecs, jt.request(done, p, cliEnd, srvEnd))
	}
	jt.ring(append(cliRecs, jt.watermark(at+20_000_000))...)
	sr := jt.ring(append(srvRecs, jt.watermark(at+20_000_000))...)
	sr.hdr.PID, sr.others = peerPID, c.srvRead
	if c.srvCreated != 0 {
		sr.hdr.CreatedMono = jt.mono(at + c.srvCreated)
	}
	if c.takeAt != 0 {
		jt.now = at + c.takeAt
	}
	snap := ""
	if c.snapshot {
		snap = schema.SockSnapshotInitialClient
	}
	jt.sockOf(jvmPID, at, "c1", cliEnd, srvEnd, snap)
	if c.snapshot {
		snap = schema.SockSnapshotInitialServer
	}
	jt.sockOf(peerPID, at, "c1", srvEnd, cliEnd, snap)
	jt.event(999, 1000, "write", at+30_000_000)
	jt.close()
	return endSeqs(t, jt.sink.events)
}

// startCase is one history of connection c1, open before the session,
// between a client (jvmPID) and a server (peerPID) whose agents may have
// been loaded at their JVM's start (owner's decision on task 0s4).
type startCase struct {
	cliStart, srvStart bool // the ring's AtStart
	srvRead            bool // an earlier session read the server's ring
	// oldEnds edits the ends of the client's old records (nil: as the
	// request's).
	oldEnds func(r *agentspool.HTTP)
	// oldEdit edits the server's second old record.
	oldEdit          func(r *agentspool.HTTP)
	wantCli, wantSrv []uint32
}

func startCases() map[string]startCase {
	partial := func(r *agentspool.HTTP) { r.Local = ""; r.Remote = "" }
	return map[string]startCase{
		// Both rings hold c1 since their JVM's start: each end counts its
		// two old requests, which take their ordinals without events.
		"both at start": {cliStart: true, srvStart: true,
			wantCli: []uint32{3, 4}, wantSrv: []uint32{3, 4}},
		"server attached late": {cliStart: true,
			wantCli: []uint32{3, 4}, wantSrv: []uint32{0, 0}},
		"server read before": {cliStart: true, srvStart: true, srvRead: true,
			wantCli: []uint32{3, 4}, wantSrv: []uint32{0, 0}},
		// An old record that names no end may have been c1's: the count
		// is not sure, so the end numbers none of c1's.
		"old record without ends": {cliStart: true, srvStart: true, oldEnds: partial,
			wantCli: []uint32{0, 0}, wantSrv: []uint32{3, 4}},
		// An old record of another connection does not count on c1.
		"old record elsewhere": {cliStart: true, srvStart: true,
			oldEnds: func(r *agentspool.HTTP) { r.Local = "127.0.0.1:40009" },
			wantCli: []uint32{1, 2}, wantSrv: []uint32{3, 4}},
		// An old request retried by its library stops c1's count.
		"old retry": {cliStart: true, srvStart: true,
			oldEdit: func(r *agentspool.HTTP) { r.Unordered = true },
			wantCli: []uint32{3, 4}, wantSrv: []uint32{0, 0}},
	}
}

// TestJavaJoinHTTPOpenConnectionFromStart: a connection open before the
// session keeps req_seq on an end whose agent was loaded at its JVM's
// start and whose ring no other reader consumed — its old requests,
// read before the snapshot that names the connection, take their
// ordinals — and on no other end.
func TestJavaJoinHTTPOpenConnectionFromStart(t *testing.T) {
	for name, c := range startCases() {
		t.Run(name, func(t *testing.T) {
			cli, srv := c.run(t)
			if !reflect.DeepEqual(cli, c.wantCli) || !reflect.DeepEqual(srv, c.wantSrv) {
				t.Errorf("req_seq client %v, server %v; want %v, %v", cli, srv, c.wantCli,
					c.wantSrv)
			}
		})
	}
}

func (c startCase) run(t *testing.T) (cli, srv []uint32) {
	t.Helper()
	jt := newJoinTest(t)
	at := jt.now + 10_000_000
	var cliRecs, srvRecs []agentspool.Record
	for i, p := range []string{"/a", "/b", "/c", "/d"} {
		done := at - 2_000_000 + uint64(i)*1_000_000 // /a, /b before the session
		if i >= 2 {
			done = at + 10_000_000 + uint64(i)*1_000_000
		}
		s := jt.request(done-100, p, srvEnd, cliEnd)
		s.Server = true
		k := jt.request(done, p, cliEnd, srvEnd)
		if i < 2 && c.oldEnds != nil {
			c.oldEnds(&k)
		}
		if i == 1 && c.oldEdit != nil {
			c.oldEdit(&s)
		}
		srvRecs, cliRecs = append(srvRecs, s), append(cliRecs, k)
	}
	cr := jt.ring(append(cliRecs, jt.watermark(at+40_000_000))...)
	sr := jt.ring(append(srvRecs, jt.watermark(at+40_000_000))...)
	cr.hdr.AtStart, sr.hdr.AtStart = c.cliStart, c.srvStart
	sr.hdr.PID, sr.others = peerPID, c.srvRead
	jt.j.TracedFrom(jvmPID, jvmStart, jt.mono(at))
	jt.j.TracedFrom(peerPID, jvmStart, jt.mono(at))
	jt.now = at
	// The session's first syscalls come before the seeding's snapshots:
	// the old records go out (Grace after them) before c1 is known.
	jt.unmarked(jvmPID, mainTID, "write", at+1000)
	jt.unmarked(peerPID, mainTID, "write", at+1000)
	jt.sockOf(jvmPID, at+5_000_000, "c1", cliEnd, srvEnd, schema.SockSnapshotInitialClient)
	jt.sockOf(peerPID, at+5_000_000, "c1", srvEnd, cliEnd, schema.SockSnapshotInitialServer)
	jt.event(999, 1000, "write", at+60_000_000)
	jt.close()
	return endSeqs(t, jt.sink.events)
}

// TestJavaJoinHTTPOpenLoopbackFromStart: a same-JVM loopback connection
// open before the session has both ends in one process and one conn_id;
// each end starts from its own side's old requests only.
func TestJavaJoinHTTPOpenLoopbackFromStart(t *testing.T) {
	jt := newJoinTest(t)
	jt.atStart = true
	at := jt.now + 10_000_000
	var recs []agentspool.Record
	for i, done := range []uint64{at - 2_000_000, at - 1_000_000, at + 20_000_000} {
		p := fmt.Sprint("/", i)
		s := jt.request(done-100, p, srvEnd, cliEnd)
		s.Server = true
		recs = append(recs, s)
		if i != 1 { // the client's old request before /1 is elsewhere
			recs = append(recs, jt.request(done, p, cliEnd, srvEnd))
		}
	}
	jt.ring(append(recs, jt.watermark(at+40_000_000))...)
	jt.from(at)
	jt.now = at
	jt.unmarked(jvmPID, mainTID, "write", at+1000)
	jt.sockOf(jvmPID, at+5_000_000, "c1", cliEnd, srvEnd, schema.SockSnapshotInitialClient)
	jt.sockOf(jvmPID, at+5_000_000, "c1", srvEnd, cliEnd, schema.SockSnapshotInitialServer)
	jt.event(999, 1000, "write", at+60_000_000)
	jt.close()
	var got []uint32
	for _, e := range jt.sink.events {
		if e.Event == schema.KindHTTP {
			got = append(got, e.HTTP.ReqSeq)
		}
	}
	if !reflect.DeepEqual(got, []uint32{3, 2}) {
		t.Errorf("req_seq server, client = %v, want 3 2", got)
	}
}

// TestJavaRetakeAfterOthersRead: a ring handed over (decision #58) and
// read by the other session meanwhile lacks that stretch of the
// connections already open when it is taken back, so only those begun
// after the retake are numbered; one handed back unread stays whole.
func TestJavaRetakeAfterOthersRead(t *testing.T) {
	for name, others := range map[string]bool{"read meanwhile": true, "unread": false} {
		t.Run(name, func(t *testing.T) {
			jt := newJoinTest(t)
			at := jt.now + 1000
			r := jt.ring(jt.watermark(at))
			jt.sockOf(jvmPID, at, "c1", cliEnd, srvEnd, "")
			if ok, err := jt.j.Release(jvmPID, jvmStart); !ok || err != nil {
				t.Fatalf("release: %v, %v", ok, err)
			}
			r.others, jt.now = others, at+5000
			if ok, err := jt.j.Retake(jvmPID, jvmStart); !ok || err != nil {
				t.Fatalf("retake: %v, %v", ok, err)
			}
			const later = "127.0.0.1:40001"
			jt.sockOf(jvmPID, at+7000, "c2", later, srvEnd, "")
			r.queue = append(r.queue, jt.request(at+6000, "/old", cliEnd, srvEnd),
				jt.request(at+8000, "/new", later, srvEnd), jt.watermark(at+20_000_000))
			jt.event(999, 1000, "write", at+30_000_000)
			jt.close()
			want := []uint32{0, 1}
			if !others {
				want = []uint32{1, 1}
			}
			if cli, _ := endSeqs(t, jt.sink.events); !reflect.DeepEqual(cli, want) {
				t.Errorf("req_seq /old, /new = %v, want %v", cli, want)
			}
		})
	}
}

// endSeqs is each end's ordinals in stream order; it fails when one
// (conn_id, req_seq) names requests of different paths.
func endSeqs(t *testing.T, events []schema.Event) (cli, srv []uint32) {
	t.Helper()
	paired := map[string]string{}
	for _, e := range events {
		if e.Event != schema.KindHTTP {
			continue
		}
		if e.PID == peerPID {
			srv = append(srv, e.HTTP.ReqSeq)
		} else {
			cli = append(cli, e.HTTP.ReqSeq)
		}
		if e.HTTP.ReqSeq == 0 {
			continue
		}
		k := fmt.Sprintf("%s/%d", e.ConnID, e.HTTP.ReqSeq)
		if p, ok := paired[k]; ok && p != e.HTTP.Path {
			t.Errorf("(conn_id, req_seq) %s pairs %s with %s", k, p, e.HTTP.Path)
		}
		paired[k] = e.HTTP.Path
	}
	return cli, srv
}

// sockOf sends pid's tcp_state of connection conn (ESTABLISHED) at boot
// time at, with its ends; snapshot names an initial snapshot ("" for a
// transition the session saw).
func (jt *joinTest) sockOf(pid uint32, at uint64, conn, local, remote, snapshot string) {
	jt.t.Helper()
	jt.seq++
	l, r := parseEnd(local), parseEnd(remote)
	la, ra := l.Addr().String(), r.Addr().String()
	lp, rp, state := l.Port(), r.Port(), "ESTABLISHED"
	ev := schema.Event{SchemaVersion: schema.Version, Project: "p", Seq: jt.seq, BootNS: at,
		WallNS: at + 7, HostID: "h", PID: pid, PIDInc: jvmStart, TID: mainTID, Comm: "java",
		Event: schema.KindTCPState, FD: 5, ConnID: conn, Attribution: schema.AttributionNone}
	ev.Args.LocalAddr, ev.Args.LocalPort = &la, &lp
	ev.Args.RemoteAddr, ev.Args.RemotePort = &ra, &rp
	ev.Args.SockState = &state
	if snapshot != "" {
		ev.Args.SockSnapshot = &snapshot
	}
	if err := jt.j.Event(&ev); err != nil {
		jt.t.Fatal(err)
	}
}

// TestConnIndexBorn: the index notes a connection's start only from the
// first event it keys the connection by, and only when that event is a
// start: a connect, an accept, or a handshake or ESTABLISHED transition
// the session saw; not a later transition seen first (the connection
// was open before), not an initial snapshot, not a state-less record.
func TestConnIndexBorn(t *testing.T) {
	str := func(s string) *string { return &s }
	tcp := func(state, snapshot *string) schema.Event {
		return endsEvent(schema.KindTCPState, state, snapshot)
	}
	for name, c := range map[string]struct {
		evs  []schema.Event
		born bool
	}{
		"connect":          {[]schema.Event{endsEvent(schema.KindConnect, nil, nil)}, true},
		"accept":           {[]schema.Event{endsEvent(schema.KindAccept, nil, nil)}, true},
		"syn_sent":         {[]schema.Event{tcp(str("SYN_SENT"), nil)}, true},
		"new_syn_recv":     {[]schema.Event{tcp(str("NEW_SYN_RECV"), nil)}, true},
		"close_wait first": {[]schema.Event{tcp(str("CLOSE_WAIT"), nil)}, false},
		"fin_wait1 first":  {[]schema.Event{tcp(str("FIN_WAIT1"), nil)}, false},
		"no state":         {[]schema.Event{tcp(nil, nil)}, false},
		"initial snapshot": {[]schema.Event{
			tcp(str("ESTABLISHED"), str(schema.SockSnapshotInitialServer))}, false},
		"established after a later state": {[]schema.Event{
			tcp(str("FIN_WAIT1"), nil), tcp(str("ESTABLISHED"), nil)}, false},
	} {
		t.Run(name, func(t *testing.T) {
			x := newConnIndex()
			for i := range c.evs {
				x.observe(&c.evs[i])
			}
			if got := x.isBorn(jvmPID, "c1"); got != c.born {
				t.Errorf("born %v, want %v", got, c.born)
			}
		})
	}
}

// endsEvent is an event of kind on c1 naming both of the client's ends,
// with a TCP state and snapshot mark when given.
func endsEvent(kind string, state, snapshot *string) schema.Event {
	la, ra := "127.0.0.1", "127.0.0.1"
	lp, rp := uint16(40000), uint16(8080)
	ev := schema.Event{BootNS: 1000, PID: jvmPID, Event: kind, ConnID: "c1"}
	ev.Args.LocalAddr, ev.Args.LocalPort = &la, &lp
	ev.Args.RemoteAddr, ev.Args.RemotePort = &ra, &rp
	ev.Args.SockState, ev.Args.SockSnapshot = state, snapshot
	return ev
}
