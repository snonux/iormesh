package correlate

import (
	"reflect"
	"testing"

	"git.buetow.org/iormesh/internal/agentspool"
	"git.buetow.org/iormesh/internal/schema"
)

// The tests of which agent records a session's trace shows (task yr4).
// The ring outlives sessions, so a reader finds what the agent wrote
// while nobody traced the JVM. TracedFrom tells the join when the
// session began to trace a process, on the agent's own clock.

// oldBy is how long before the session's start the old records of these
// tests completed: far more than any grace or rounding.
const oldBy = 500_000_000

// from makes the session trace the JVM from boot time at on.
func (jt *joinTest) from(at uint64) {
	jt.j.TracedFrom(jvmPID, jvmStart, jt.mono(at))
}

// httpPaths are the paths of the sink's http events, in stream order.
func (jt *joinTest) httpPaths() []string {
	var out []string
	for _, e := range jt.sink.events {
		if e.Event == schema.KindHTTP {
			out = append(out, e.HTTP.Path)
		}
	}
	return out
}

// lookup is a DNS record of the main thread that returned at boot time at.
func (jt *joinTest) lookup(at uint64, host string) agentspool.DNS {
	return agentspool.DNS{ExitMono: jt.mono(at), StackID: 10, ThreadID: 1, KTID: mainTID,
		Host: host, Addrs: []string{"127.0.0.1"}}
}

// TestJavaJoinSkipsRecordsBeforeSession: requests and lookups that
// completed before the session traced the JVM put no event and no method
// row into the trace and are counted; the session's own all stay, joined
// to their stack, and a syscall after the start still finds its bracket
// among the old ones, though that bracket opened before the start.
func TestJavaJoinSkipsRecordsBeforeSession(t *testing.T) {
	jt := newJoinTest(t)
	at := jt.now + 1000
	old := jt.request(at-oldBy, "/gap", "", "")
	old.StackID = 11 // a stack no record of the session names
	jt.ring(agentspool.Stack{ID: 11, Frames: []string{"app.Gap#secret(Gap.java:1)"},
		Classes: []uint64{0}},
		jt.bracket(1, mainTID, at-oldBy-50, at-oldBy+50, 11, 1),
		old, jt.lookup(at-oldBy+10, "gap.internal"),
		jt.bracket(1, mainTID, at-100, at+900, 10, 1),
		jt.request(at+1000, "/new", "", ""), jt.lookup(at+1100, "new.internal"),
		jt.watermark(at+20_000_000))
	jt.from(at)
	jt.event(jvmPID, mainTID, "write", at+500)
	jt.event(999, 1000, "write", at+10_000_000)
	jt.close()

	if got := jt.httpPaths(); !reflect.DeepEqual(got, []string{"/new"}) {
		t.Errorf("http events %v, want only /new", got)
	}
	for _, e := range jt.sink.events {
		switch {
		case e.Event == schema.KindDNS && e.DNS.Host != "new.internal":
			t.Errorf("dns event of %s from before the session", e.DNS.Host)
		case e.PID == jvmPID && e.Attribution != schema.AttributionJava:
			t.Errorf("event %s at %d is attribution %s, want java", e.Event, e.BootNS, e.Attribution)
		}
	}
	for _, m := range jt.tables.methods {
		if m.Method == "secret" {
			t.Errorf("method row %+v of a request from before the session", m)
		}
	}
	if s := jt.j.Stats(); s.HTTP != 1 || s.DNS != 1 || s.BeforeSession != 2 || s.Attributed != 1 {
		t.Errorf("http %d, dns %d, before the session %d, attributed %d; want 1, 1, 2, 1",
			s.HTTP, s.DNS, s.BeforeSession, s.Attributed)
	}
}

// TestJavaJoinSessionStartBoundary: a record belongs to the session when
// it completed at or after the start. A request that began before it and
// completed inside keeps its whole span.
func TestJavaJoinSessionStartBoundary(t *testing.T) {
	jt := newJoinTest(t)
	at := jt.now + 10_000
	across := jt.request(at+2000, "/across", "", "")
	across.StartMono = jt.mono(at - 3000)
	ended := jt.request(at-1, "/ended", "", "")
	ended.StartMono = jt.mono(at - 4000)
	jt.ring(ended, jt.request(at, "/at", "", ""), across, jt.watermark(at+20_000_000))
	jt.from(at)
	jt.event(jvmPID, mainTID, "write", at+500)
	jt.event(999, 1000, "write", at+10_000_000)
	jt.close()
	if got := jt.httpPaths(); !reflect.DeepEqual(got, []string{"/at", "/across"}) {
		t.Fatalf("http events %v, want /at and /across", got)
	}
	for _, e := range jt.sink.events {
		if e.Event == schema.KindHTTP && e.HTTP.Path == "/across" &&
			(e.BootNS != at-3000 || e.LatencyNS != 5000) {
			t.Errorf("/across: boot %d, latency %d; want %d, 5000", e.BootNS, e.LatencyNS, at-3000)
		}
	}
	if n := jt.j.Stats().BeforeSession; n != 1 {
		t.Errorf("%d records before the session, want 1", n)
	}
}

// TestJavaJoinSessionStartKeepsNumbering: an old request gets no event,
// and on a connection the session saw begin it takes no ordinal — it
// was an earlier connection's on the same ends, even one that stops a
// count — so the session's request on it is 1 (task 0s4), also in a
// ring whose agent was loaded at its JVM's start. A connection open
// before the session is numbered on neither end:
// TestJavaJoinHTTPOpenConnectionFromStart.
func TestJavaJoinSessionStartKeepsNumbering(t *testing.T) {
	for name, edit := range map[string]func(*agentspool.HTTP){
		"plain":     func(*agentspool.HTTP) {},
		"unordered": func(r *agentspool.HTTP) { r.Unordered = true },
		"exchanges": func(r *agentspool.HTTP) { r.Exchanges = 2 },
	} {
		t.Run(name, func(t *testing.T) {
			got := netHTTPSeqs(t, func(jt *joinTest, at uint64) []agentspool.Record {
				jt.from(at)
				jt.atStart = true // the ring holds the old request
				old := jt.request(at-oldBy, "/old", "127.0.0.1:40000", "127.0.0.1:8080")
				edit(&old)
				return []agentspool.Record{old,
					jt.request(at+1000, "/new", "127.0.0.1:40000", "127.0.0.1:8080"),
					jt.watermark(at + 20_000_000)}
			})
			if !reflect.DeepEqual(got, []uint32{1}) {
				t.Errorf("req_seq %v, want [1]", got)
			}
		})
	}
}

// TestJavaJoinSessionStartKeepsAsyncMarker: a sendAsync marker from before
// the session still stops the numbering of java.net.http requests: the
// request it announced may complete inside the session.
func TestJavaJoinSessionStartKeepsAsyncMarker(t *testing.T) {
	got := netHTTPSeqs(t, func(jt *joinTest, at uint64) []agentspool.Record {
		jt.from(at)
		return []agentspool.Record{jt.asyncMark(at - oldBy), jt.netHTTP(at+1000, "/new"),
			jt.watermark(at + 20_000_000)}
	})
	if !reflect.DeepEqual(got, []uint32{0}) {
		t.Errorf("req_seq %v, want none after an earlier sendAsync", got)
	}
}

// TestJavaJoinSessionStartSurvivesSuspend: the start is compared on the
// agent's clock. A suspend after it moves every record's boot time, the
// old ones' past the start's, but changes nothing here.
func TestJavaJoinSessionStartSurvivesSuspend(t *testing.T) {
	jt := newJoinTest(t)
	at := jt.now + 1000
	const slept = 60_000_000_000
	jt.ring(jt.request(at-oldBy, "/gap", "", ""), jt.request(at+1000, "/new", "", ""),
		jt.watermark(at+20_000_000))
	jt.from(at)
	jt.j.cfg.MonoOffset = func() (int64, error) { return testOffset + slept, nil }
	jt.now += slept
	jt.event(jvmPID, mainTID, "write", at+slept+500)
	jt.close()
	if got := jt.httpPaths(); !reflect.DeepEqual(got, []string{"/new"}) {
		t.Errorf("http events %v, want only /new", got)
	}
}

// TestJavaJoinSessionStartEarliestWins: the session may report a process
// twice. A pattern's start scan adopts a JVM that exec'd just before it,
// at the scan's moment, and then the exec record, handled later, reports
// the earlier exec: the trace covers the process from the earlier moment
// on, whichever report comes first.
func TestJavaJoinSessionStartEarliestWins(t *testing.T) {
	for name, order := range map[string][2]uint64{
		"scan, then exec": {5000, 0},
		"exec, then scan": {0, 5000},
	} {
		t.Run(name, func(t *testing.T) {
			jt := newJoinTest(t)
			at := jt.now + 1000
			jt.ring(jt.request(at+1000, "/kept", "", ""), jt.watermark(at+20_000_000))
			jt.from(at + order[0])
			jt.from(at + order[1])
			jt.event(jvmPID, mainTID, "write", at+500)
			jt.event(999, 1000, "write", at+10_000_000)
			jt.close()
			if got := jt.httpPaths(); !reflect.DeepEqual(got, []string{"/kept"}) {
				t.Errorf("http events %v, want /kept", got)
			}
		})
	}
}

// TestJavaJoinStartReachesWaitingRing: a ring the join found before the
// session reported its process's start — waiting unread, as its process
// is not traced yet (a -pid session's later target, a port's re-adopted
// owner) — takes the start when it comes, before the attach event.
func TestJavaJoinStartReachesWaitingRing(t *testing.T) {
	jt := newJoinTest(t)
	at := jt.now + 1000
	jt.ring(jt.request(at-oldBy, "/gap", "", ""), jt.request(at+1000, "/new", "", ""),
		jt.watermark(at+20_000_000))
	if err := jt.j.Poll(); err != nil { // found, held: nothing traces the pid yet
		t.Fatal(err)
	}
	if len(jt.j.waiting) != 1 {
		t.Fatalf("%d waiting rings, want the JVM's", len(jt.j.waiting))
	}
	jt.from(at)
	jt.attach(jvmPID, jvmStart)
	jt.event(jvmPID, mainTID, "write", at+500)
	jt.event(999, 1000, "write", at+10_000_000)
	jt.close()
	if got := jt.httpPaths(); !reflect.DeepEqual(got, []string{"/new"}) {
		t.Errorf("http events %v, want only /new", got)
	}
}

// TestJavaJoinExitKeepsLaterStart: the exit of an earlier process under
// the pid, handled after the session reported a later one's start (an exit
// record arriving late), forgets only the earlier incarnations: the later
// one's ring, read afterwards, still takes its start.
func TestJavaJoinExitKeepsLaterStart(t *testing.T) {
	jt := newJoinTest(t)
	at := jt.now + 1000
	jt.from(at)
	jt.j.Exited(jvmPID, jvmStart-1) // the pid's previous process died before this one started
	jt.ring(jt.request(at-oldBy, "/gap", "", ""), jt.request(at+1000, "/new", "", ""),
		jt.watermark(at+20_000_000))
	jt.attach(jvmPID, jvmStart)
	jt.event(jvmPID, mainTID, "write", at+500)
	jt.event(999, 1000, "write", at+10_000_000)
	jt.close()
	if got := jt.httpPaths(); !reflect.DeepEqual(got, []string{"/new"}) {
		t.Errorf("http events %v, want only /new", got)
	}
}

// TestJavaJoinZombieRingTakesStart: a ring found after its process's exit
// was handled — a crashed JVM adopted while still an unreaped zombie,
// less than a scan after it created its ring (task is4) — still takes the
// start the session reported before the exit, so the ring's older records
// do not show.
func TestJavaJoinZombieRingTakesStart(t *testing.T) {
	jt := newJoinTest(t)
	at := jt.now + 1000
	jt.from(at)
	jt.j.Exited(jvmPID, at+2000)
	jt.ring(jt.request(at-oldBy, "/gap", "", ""), jt.request(at+1000, "/new", "", ""),
		jt.watermark(at+20_000_000))
	jt.attach(jvmPID, jvmStart)
	jt.event(jvmPID, mainTID, "write", at+500)
	jt.event(999, 1000, "write", at+10_000_000)
	jt.close()
	if got := jt.httpPaths(); !reflect.DeepEqual(got, []string{"/new"}) {
		t.Errorf("http events %v, want only /new", got)
	}
}

// TestJavaJoinFirstSessionKeepsAll: what a first session shows today. A
// JVM whose agent wrote nothing before the start, and a followed process
// that has no start because the session saw its birth, both keep every
// request, lookup and attribution. A start of another incarnation under
// the pid is not this JVM's.
func TestJavaJoinFirstSessionKeepsAll(t *testing.T) {
	for name, start := range map[string]func(jt *joinTest, at uint64){
		"traced before the records": func(jt *joinTest, at uint64) { jt.from(at) },
		"no start":                  func(*joinTest, uint64) {},
		"another incarnation's start": func(jt *joinTest, at uint64) {
			jt.j.TracedFrom(jvmPID, jvmStart+1, jt.mono(at+1_000_000))
		},
	} {
		t.Run(name, func(t *testing.T) {
			jt := newJoinTest(t)
			at := jt.now + 1000
			jt.ring(jt.bracket(1, mainTID, at+450, at+900, 10, 1),
				jt.request(at+1000, "/1", "", ""), jt.lookup(at+1500, "db.internal"),
				jt.request(at+2000, "/2", "", ""), jt.watermark(at+20_000_000))
			start(jt, at)
			jt.event(jvmPID, mainTID, "write", at+500)
			jt.event(999, 1000, "write", at+10_000_000)
			jt.close()
			want := []string{"write", "http", "dns", "http", "write"}
			if got := kinds(jt.sink.events); !reflect.DeepEqual(got, want) {
				t.Errorf("events %v, want %v", got, want)
			}
			if s := jt.j.Stats(); s.HTTP != 2 || s.DNS != 1 || s.Attributed != 1 ||
				s.BeforeSession != 0 {
				t.Errorf("stats %+v", s)
			}
		})
	}
}
