package cli

import (
	"bytes"
	"fmt"
	"slices"
	"testing"
	"time"

	"git.buetow.org/iormesh/internal/agentspool"
	"git.buetow.org/iormesh/internal/correlate"
)

// lookupRing is a ring the fake lookup hands out.
type lookupRing struct {
	pid uint32
	id  agentspool.RingID
}

func (r *lookupRing) Take() error                             { return nil }
func (r *lookupRing) ID() agentspool.RingID                   { return r.id }
func (r *lookupRing) Header() agentspool.Header               { return agentspool.Header{PID: uint64(r.pid)} }
func (r *lookupRing) DrainTo(agentspool.Visitor) (int, error) { return 0, nil }
func (r *lookupRing) Losses() agentspool.Losses               { return agentspool.Losses{} }
func (r *lookupRing) Close() error                            { return nil }
func (r *lookupRing) Remove() error                           { return nil }
func (r *lookupRing) Give() error                             { return nil }
func (r *lookupRing) ReadByOthers() bool                      { return false }

var _ correlate.AgentRing = (*lookupRing)(nil)

// lookupTest is a javaOutput whose lookups go to a fake: it answers for
// the pids in rings, says "no ring yet" for the others, and counts the
// asks per pid; the clock is the test's.
type lookupTest struct {
	t     *testing.T
	o     *javaOutput
	now   time.Time
	rings map[uint32]bool
	asks  map[uint32][]time.Duration // since the test's start
	start time.Time
}

func newLookupTest(t *testing.T) *lookupTest {
	lt := &lookupTest{t: t, rings: map[uint32]bool{}, asks: map[uint32][]time.Duration{},
		start: time.Unix(1000, 0)}
	lt.now = lt.start
	lt.o = &javaOutput{stderr: &bytes.Buffer{}}
	oldFind, oldNow := findMapped, lookupNow
	findMapped = func(pid uint32, start uint64) (correlate.AgentRing, error) {
		lt.asks[pid] = append(lt.asks[pid], lt.now.Sub(lt.start))
		if start != uint64(pid)*1000 {
			t.Errorf("pid %d asked with start %d", pid, start)
		}
		if lt.rings[pid] {
			return &lookupRing{pid: pid}, nil
		}
		return nil, agentspool.ErrNoMappedRing
	}
	lookupNow = func() time.Time { return lt.now }
	t.Cleanup(func() { findMapped, lookupNow = oldFind, oldNow })
	return lt
}

// scanAt scans at d after the test's start and returns the pids of the
// rings found.
func (lt *lookupTest) scanAt(d time.Duration) []uint32 {
	lt.t.Helper()
	lt.now = lt.start.Add(d)
	rings, err := lt.o.scan()
	if err != nil {
		lt.t.Fatal(err)
	}
	var pids []uint32
	for _, r := range rings {
		pids = append(pids, uint32(r.Header().PID))
	}
	return pids
}

// TestJavaLookupAtAdoption (decision #58): a process the session begins
// to trace is looked up among its mappings at once, then 1, 2, 4, 8 and
// 16 s after the last try, then never again; one found is handed to the
// join once and not looked for again.
func TestJavaLookupAtAdoption(t *testing.T) {
	lt := newLookupTest(t)
	lt.o.tracedFrom(10, 10_000, 0)
	lt.o.tracedFrom(20, 20_000, 0)
	lt.rings[20] = true
	if got := lt.scanAt(0); !slices.Equal(got, []uint32{20}) {
		t.Fatalf("first scan found %v, want pid 20's ring", got)
	}
	for _, d := range []time.Duration{500 * time.Millisecond, time.Second, 2900 * time.Millisecond,
		3 * time.Second, 7 * time.Second, 15 * time.Second, 31 * time.Second, 60 * time.Second, 120 * time.Second} {
		if got := lt.scanAt(d); len(got) != 0 {
			t.Fatalf("scan at %v found %v", d, got)
		}
	}
	want := []time.Duration{0, time.Second, 3 * time.Second, 7 * time.Second, 15 * time.Second, 31 * time.Second}
	if !slices.Equal(lt.asks[10], want) {
		t.Errorf("pid 10 asked at %v, want %v", lt.asks[10], want)
	}
	if len(lt.asks[20]) != 1 {
		t.Errorf("pid 20 asked %d times, want once", len(lt.asks[20]))
	}
}

// TestJavaLookupAgain: a load of the agent (or a follow) asks again at
// once, and the backoff starts anew from there.
func TestJavaLookupAgain(t *testing.T) {
	lt := newLookupTest(t)
	lt.o.tracedFrom(10, 10_000, 0)
	lt.scanAt(0)
	lt.now = lt.start.Add(500 * time.Millisecond)
	lt.rings[10] = true
	lt.o.lookFor(10, 10_000)
	if got := lt.scanAt(500 * time.Millisecond); !slices.Equal(got, []uint32{10}) {
		t.Fatalf("found %v after the load, want pid 10's ring at once", got)
	}
}

// TestJavaLookupGone: a process gone (or the pid's next one) is dropped;
// a refused ring is named once and dropped.
func TestJavaLookupGone(t *testing.T) {
	lt := newLookupTest(t)
	findMapped = func(pid uint32, start uint64) (correlate.AgentRing, error) {
		lt.asks[pid] = append(lt.asks[pid], 0)
		if pid == 10 {
			return nil, agentspool.ErrGone
		}
		return nil, agentspool.ErrNotRing
	}
	lt.o.tracedFrom(10, 10_000, 0)
	lt.o.tracedFrom(20, 20_000, 0)
	for _, d := range []time.Duration{0, time.Second, 3 * time.Second} {
		lt.scanAt(d)
	}
	if len(lt.asks[10]) != 1 || len(lt.asks[20]) != 1 {
		t.Fatalf("asks %v, want one each", lt.asks)
	}
	if out := lt.o.stderr.(*bytes.Buffer).String(); !bytes.Contains([]byte(out), []byte("pid 20")) ||
		bytes.Contains([]byte(out), []byte("pid 10")) {
		t.Fatalf("stderr %q, want the refused ring of pid 20 named, the gone pid 10 not", out)
	}
}

// TestJavaLookupNotReadyOrNamespaced (review of task rq4): a ring whose
// header the agent has not finished (ErrNotReady) is no ring yet, tried
// again on the backoff, as the spool scan tries it again; a process in
// another PID namespace is not looked up (decision #58), quietly, as a
// process gone is: neither is named, nor counted as a skipped ring.
func TestJavaLookupNotReadyOrNamespaced(t *testing.T) {
	lt := newLookupTest(t)
	findMapped = func(pid uint32, start uint64) (correlate.AgentRing, error) {
		lt.asks[pid] = append(lt.asks[pid], lt.now.Sub(lt.start))
		if pid == 10 {
			return nil, fmt.Errorf("pid 10's mapped ring: %w", agentspool.ErrNotReady)
		}
		return nil, fmt.Errorf("pid 20: %w", agentspool.ErrOtherPIDNamespace)
	}
	lt.o.tracedFrom(10, 10_000, 0)
	lt.o.tracedFrom(20, 20_000, 0)
	for _, d := range []time.Duration{0, time.Second, 3 * time.Second} {
		lt.scanAt(d)
	}
	if len(lt.asks[10]) != 3 || len(lt.asks[20]) != 1 {
		t.Fatalf("asks %v, want pid 10 three times, pid 20 once", lt.asks)
	}
	if out := lt.o.stderr.(*bytes.Buffer).String(); out != "" || lt.o.skipped != 0 {
		t.Fatalf("stderr %q, %d skipped; want neither named nor counted", out, lt.o.skipped)
	}
}

// TestJavaLookupBounded: at most maxLookups processes wait for a lookup;
// one past them is named once and not looked for.
func TestJavaLookupBounded(t *testing.T) {
	lt := newLookupTest(t)
	for pid := uint32(1); pid <= maxLookups+2; pid++ {
		lt.o.tracedFrom(pid, uint64(pid)*1000, 0)
	}
	if n := len(lt.o.looks); n != maxLookups {
		t.Fatalf("%d lookups wait, want %d", n, maxLookups)
	}
	out := lt.o.stderr.(*bytes.Buffer).String()
	if bytes.Count([]byte(out), []byte("not looked for")) != 1 {
		t.Fatalf("stderr %q, want the overflow named once", out)
	}
}
