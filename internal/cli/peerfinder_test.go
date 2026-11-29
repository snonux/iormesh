package cli

import (
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"iormesh/internal/target"
)

// fakeResolver answers each round with answer, after gate (if set) lets
// it, and keeps the rounds it was asked.
type fakeResolver struct {
	gate   chan struct{}
	answer func(q target.PeerQuery) target.PeerResult
	mu     sync.Mutex
	rounds [][]target.PeerQuery
}

func (f *fakeResolver) Resolve(qs []target.PeerQuery) []target.PeerResult {
	f.mu.Lock()
	f.rounds = append(f.rounds, slices.Clone(qs))
	f.mu.Unlock()
	if f.gate != nil {
		<-f.gate
	}
	var res []target.PeerResult
	for _, q := range qs {
		res = append(res, f.answer(q))
	}
	return res
}

func (f *fakeResolver) asked() [][]target.PeerQuery {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.rounds)
}

func found(q target.PeerQuery) target.PeerResult {
	return target.PeerResult{Query: q, Holders: []target.Holder{{PID: 20, StartNS: 1}}}
}

func testFinder(t *testing.T, f *fakeResolver) *peerFinder {
	t.Helper()
	p := newPeerFinder(f)
	p.rest = func(time.Duration) time.Duration { return time.Millisecond }
	p.retryEvery = 5 * time.Millisecond
	t.Cleanup(func() {
		if f.gate != nil {
			close(f.gate)
		}
		p.stop()
	})
	return p
}

func connTo(local, remote uint16, inbound bool) target.PeerQuery {
	lo := netip.MustParseAddr("127.0.0.1")
	return target.PeerQuery{PID: 10, StartNS: 1, Inbound: inbound,
		Local: netip.AddrPortFrom(lo, local), Remote: netip.AddrPortFrom(lo, remote)}
}

// waitFor polls cond, which must come true well within its bound.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !cond(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("not within 5s: %s", what)
		}
	}
}

// TestPeerFinderFinds: a connection handed over is resolved off the
// caller's goroutine, ready says so, and collect returns it once.
func TestPeerFinderFinds(t *testing.T) {
	p := testFinder(t, &fakeResolver{answer: found})
	q := connTo(40000, 8080, false)
	p.find(q)
	select {
	case <-p.ready:
	case <-time.After(5 * time.Second):
		t.Fatal("no result within 5s")
	}
	res, lines := p.collect()
	if len(res) != 1 || res[0].Query != q || len(res[0].Holders) != 1 || len(lines) != 0 {
		t.Fatalf("collect = %+v, %q", res, lines)
	}
	if res, _ := p.collect(); len(res) != 0 {
		t.Fatalf("collected again: %+v", res)
	}
}

// TestPeerFinderDedup: while a round is blocked, find returns at once;
// many connections to one server wait as its first and its latest one,
// and every client of a server waits on its own.
func TestPeerFinderDedup(t *testing.T) {
	f := &fakeResolver{answer: found, gate: make(chan struct{})}
	p := testFinder(t, f)
	p.find(connTo(1, 1, false))
	waitFor(t, "the first round", func() bool { return len(f.asked()) == 1 })
	for port := uint16(40000); port < 40100; port++ {
		p.find(connTo(port, 8080, false))
		p.find(connTo(9090, port, true))
	}
	f.gate <- struct{}{}
	waitFor(t, "the second round", func() bool { return len(f.asked()) == 2 })
	var out, in []uint16
	for _, q := range f.asked()[1] {
		if q.Inbound {
			in = append(in, q.Remote.Port())
		} else {
			out = append(out, q.Local.Port())
		}
	}
	slices.Sort(out)
	if !slices.Equal(out, []uint16{40000, 40099}) || len(in) != 100 {
		t.Fatalf("second round: outbound from ports %v, %d clients; want 40000 and 40099, 100 clients", out, len(in))
	}
}

// TestPeerFinderOverflow: past the bound a connection is dropped, which
// is named once per overflow; the finder goes on.
func TestPeerFinderOverflow(t *testing.T) {
	f := &fakeResolver{answer: found, gate: make(chan struct{})}
	p := testFinder(t, f)
	p.find(connTo(1, 1, false))
	waitFor(t, "the first round", func() bool { return len(f.asked()) == 1 })
	fill := func() {
		for i := range maxPendingPeers + 10 {
			p.find(connTo(9090, uint16(1000+i), true))
		}
	}
	fill()
	_, lines := p.collect()
	if len(lines) != 1 || !strings.Contains(lines[0], fmt.Sprint(maxPendingPeers)) {
		t.Fatalf("lines %q, want one naming the bound", lines)
	}
	f.gate <- struct{}{}
	waitFor(t, "the second round", func() bool { return len(f.asked()) == 2 })
	if n := len(f.asked()[1]); n != maxPendingPeers {
		t.Fatalf("second round has %d connections, want %d", n, maxPendingPeers)
	}
	fill()
	if _, lines := p.collect(); len(lines) != 1 {
		t.Fatalf("a second overflow: lines %q, want one", lines)
	}
}

// TestPeerFinderAwaitsService: a listener only systemd holds is looked up
// again for a while, so the service this very connection starts is
// found without another one.
func TestPeerFinderAwaitsService(t *testing.T) {
	tries := 0
	f := &fakeResolver{}
	f.answer = func(q target.PeerQuery) target.PeerResult {
		if tries++; tries < 3 {
			return target.PeerResult{Query: q, Err: fmt.Errorf("%w (its service is not running)", target.ErrManagerOnly)}
		}
		return found(q)
	}
	p := testFinder(t, f)
	p.find(connTo(40000, 8080, false))
	var res []target.PeerResult
	waitFor(t, "the service", func() bool {
		got, _ := p.collect()
		res = append(res, got...)
		return slices.ContainsFunc(res, func(r target.PeerResult) bool { return len(r.Holders) == 1 })
	})
}

// TestPeerFinderGivesUp: such a listener is looked up maxPeerTries times,
// not forever.
func TestPeerFinderGivesUp(t *testing.T) {
	f := &fakeResolver{answer: func(q target.PeerQuery) target.PeerResult {
		return target.PeerResult{Query: q, Err: target.ErrManagerOnly}
	}}
	p := testFinder(t, f)
	p.find(connTo(40000, 8080, false))
	waitFor(t, "all tries", func() bool { return len(f.asked()) == maxPeerTries })
	time.Sleep(20 * p.retryEvery)
	if n := len(f.asked()); n != maxPeerTries {
		t.Fatalf("%d tries, want %d", n, maxPeerTries)
	}
}

// TestPeerFinderStop: stop ends the worker, also while it rests or waits
// for a retry; find then does nothing. A nil finder (following is off)
// takes every call.
func TestPeerFinderStop(t *testing.T) {
	f := &fakeResolver{answer: func(q target.PeerQuery) target.PeerResult {
		return target.PeerResult{Query: q, Err: target.ErrManagerOnly}
	}}
	p := newPeerFinder(f)
	p.rest = func(time.Duration) time.Duration { return time.Hour }
	p.find(connTo(40000, 8080, false))
	waitFor(t, "the round", func() bool { return len(f.asked()) == 1 })
	stopped := make(chan struct{})
	go func() { p.stop(); close(stopped) }()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("stop did not return")
	}
	p.find(connTo(40001, 8081, false))
	if n := len(f.asked()); n != 1 {
		t.Fatalf("%d rounds after the stop, want 1", n)
	}
	var off *peerFinder
	off.find(connTo(1, 2, false))
	if res, lines := off.collect(); res != nil || lines != nil || off.wake() != nil {
		t.Fatal("a nil finder has results")
	}
	off.stop()
}

// TestPeerRest: the worker's rest keeps it to a fifth of one CPU, within
// bounds, whatever a round costs.
func TestPeerRest(t *testing.T) {
	for took, want := range map[time.Duration]time.Duration{
		0: minPeerRest, 10 * time.Millisecond: 40 * time.Millisecond, time.Minute: maxPeerRest} {
		if got := peerRest(took); got != want {
			t.Errorf("rest after a round of %v: %v, want %v", took, got, want)
		}
	}
}
