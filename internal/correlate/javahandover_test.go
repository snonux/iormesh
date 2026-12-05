package correlate

import (
	"slices"
	"testing"

	"git.buetow.org/iormesh/internal/agentspool"
	"git.buetow.org/iormesh/internal/schema"
)

// handedTest is a join reading one JVM's ring, with one write attributed.
func handedTest(t *testing.T) (*joinTest, *fakeRing, uint64) {
	jt := newJoinTest(t)
	at := jt.now + 1000
	r := jt.ring(jt.bracket(1, mainTID, at-50, at+500, 10, 1), jt.watermark(at+20_000_000))
	jt.event(jvmPID, mainTID, "write", at)
	jt.pollAt(jt.now)
	if len(jt.sink.events) != 1 || jt.j.Stats().Attributed != 1 {
		t.Fatalf("setup: %d events, stats %+v", len(jt.sink.events), jt.j.Stats())
	}
	return jt, r, at
}

// TestJavaReleaseDecidesAtOnce (decision #58): a ring handed over to
// another session is read once more and given up; its JVM's later events
// are decided at once, attribution none, counted as handed over, instead
// of waiting Timeout for a watermark that will not come; the ring is not
// read meanwhile.
func TestJavaReleaseDecidesAtOnce(t *testing.T) {
	jt, r, at := handedTest(t)
	r.queue = append(r.queue, jt.watermark(at+25_000_000))
	if ok, err := jt.j.Release(jvmPID, jvmStart); !ok || err != nil {
		t.Fatalf("release: %v, %v", ok, err)
	}
	if r.gives != 1 || len(r.queue) != 0 {
		t.Fatalf("%d gives, %d records left; want the ring read once more and given up", r.gives, len(r.queue))
	}
	r.queue = append(r.queue, jt.bracket(1, mainTID, at+29_000_000, at+31_000_000, 10, 1),
		jt.watermark(at+40_000_000))
	jt.event(jvmPID, mainTID, "write", at+30_000_000)
	if len(jt.sink.events) != 2 {
		t.Fatalf("%d events out, want the handed-over JVM's event at once", len(jt.sink.events))
	}
	if ev := jt.sink.events[1]; ev.Attribution != schema.AttributionNone {
		t.Errorf("attribution %q, want none", ev.Attribution)
	}
	jt.pollAt(jt.now + 1)
	if len(r.queue) != 2 {
		t.Errorf("a handed-over ring was read: %d records left, want 2", len(r.queue))
	}
	if s := jt.j.Stats(); s.HandedOver != 1 || s.TimedOut != 0 {
		t.Errorf("stats %+v, want one handed over, none timed out", s)
	}
	if got := jt.j.Rings(); len(got) != 1 || !got[0].Released {
		t.Errorf("rings %+v, want the one, released", got)
	}
	jt.close()
}

// TestJavaReleaseOnlyItsProcess: another incarnation of the pid, or a pid
// without a ring, releases nothing.
func TestJavaReleaseOnlyItsProcess(t *testing.T) {
	jt, r, _ := handedTest(t)
	for _, c := range []struct {
		pid   uint32
		start uint64
	}{{jvmPID, jvmStart + 1}, {jvmPID + 1, jvmStart}} {
		if ok, err := jt.j.Release(c.pid, c.start); ok || err != nil {
			t.Errorf("release %d@%d: %v, %v; want nothing", c.pid, c.start, ok, err)
		}
	}
	if r.gives != 0 {
		t.Fatalf("%d gives, want none", r.gives)
	}
	jt.close()
}

// TestJavaRetake: once the request is gone the ring is taken again (a new
// reader: the agent resends its dictionary), and read and joined as
// before; while another session still reads it, the retake waits.
func TestJavaRetake(t *testing.T) {
	jt, r, at := handedTest(t)
	if ok, err := jt.j.Release(jvmPID, jvmStart); !ok || err != nil {
		t.Fatal(ok, err)
	}
	r.takeErr = agentspool.ErrBusy
	if ok, err := jt.j.Retake(jvmPID, jvmStart); ok || err != nil {
		t.Fatalf("retake of a busy ring: %v, %v; want it to wait", ok, err)
	}
	r.takeErr = nil
	if ok, err := jt.j.Retake(jvmPID, jvmStart); !ok || err != nil {
		t.Fatalf("retake: %v, %v", ok, err)
	}
	r.queue = append(r.queue, jt.bracket(1, mainTID, at+49_000_000, at+51_000_000, 10, 1),
		jt.watermark(at+80_000_000))
	jt.event(jvmPID, mainTID, "write", at+50_000_000)
	jt.pollAt(jt.now + 1)
	if s := jt.j.Stats(); s.Attributed != 2 {
		t.Errorf("stats %+v, want the event after the retake attributed", s)
	}
	if got := jt.j.Rings(); len(got) != 1 || got[0].Released {
		t.Errorf("rings %+v, want the one, read", got)
	}
	jt.close()
}

// TestJavaReleaseFreesNetHTTP (task wq4): a java.net.http record that
// Release's last read filed past the ring's last watermark does not wait
// for a watermark of a ring no longer read (UpstreamHold+Timeout, holding
// every later event behind it): it goes out once the stream passed it, as
// the JVM's syscall events are decided at once (pending).
func TestJavaReleaseFreesNetHTTP(t *testing.T) {
	jt, r, at := handedTest(t)
	jt.sock(at+1000, "c1", "127.0.0.1", 40000, "127.0.0.1", 8080, "ESTABLISHED")
	r.queue = append(r.queue, jt.netHTTP(at+30_000_000, "/x"))
	if ok, err := jt.j.Release(jvmPID, jvmStart); !ok || err != nil {
		t.Fatalf("release: %v, %v", ok, err)
	}
	jt.event(999, 1000, "write", at+60_000_000)
	jt.pollAt(jt.now + 1)
	if got := kinds(jt.sink.events); !slices.Contains(got, schema.KindHTTP) {
		t.Errorf("events %v: the http record waits for a watermark that will not come", got)
	}
	jt.close()
}
