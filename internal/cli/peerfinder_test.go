package cli

import (
	"fmt"
	"net/netip"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"git.buetow.org/iormesh/internal/target"
)

// fakeResolver answers each round with answer, after gate (if set) lets
// it, and keeps the rounds it was asked.
type fakeResolver struct {
	gate   chan struct{}
	answer func(q target.PeerQuery) target.PeerResult
	// work, if set, is a round's work; false says it was told to stop.
	work   func(step func() bool) bool
	mu     sync.Mutex
	rounds [][]target.PeerQuery
}

func (f *fakeResolver) Round(qs []target.PeerQuery, step func() bool) []target.PeerResult {
	f.mu.Lock()
	f.rounds = append(f.rounds, slices.Clone(qs))
	f.mu.Unlock()
	if f.gate != nil {
		<-f.gate
	}
	if f.work != nil && !f.work(step) {
		return nil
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
	waitWithin(t, 5*time.Second, what, cond)
}

// attachLimit bounds how long a root test waits for a real session's
// "iormesh: attached" line. That line comes only after the tracer has
// loaded, verified and attached every program, which took 4 to 6 s with
// -follow-local on a 7.3 kernel (task mq4's gate), so waitFor's 5 s failed
// before the session could say it. It stops a hung load, not a slow one,
// and stays under portOwnerLimit, the bound of a whole port session.
const attachLimit = 30 * time.Second

// waitWithin polls cond until it comes true, and fails t if it has not
// within limit.
func waitWithin(t *testing.T, limit time.Duration, what string, cond func() bool) {
	t.Helper()
	for end := time.Now().Add(limit); !cond(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("not within %v: %s", limit, what)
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

// TestPeerFinderDedup: while a round is blocked, find returns at once.
// A connection handed over twice waits once, and every other one on its
// own: each may lead to another process.
func TestPeerFinderDedup(t *testing.T) {
	f := &fakeResolver{answer: found, gate: make(chan struct{})}
	p := testFinder(t, f)
	p.find(connTo(1, 1, false))
	waitFor(t, "the first round", func() bool { return len(f.asked()) == 1 })
	for range 2 {
		for port := uint16(40000); port < 40100; port++ {
			p.find(connTo(port, 8080, false))
			p.find(connTo(9090, port, true))
		}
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
	if len(out) != 100 || len(in) != 100 {
		t.Fatalf("second round: %d connects and %d clients, want 100 of each", len(out), len(in))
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
	if n := len(f.asked()[1]); n != maxRoundPeers {
		t.Fatalf("second round has %d connections, want %d", n, maxRoundPeers)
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

// TestPeerRest: the worker's rest keeps it to a fifth of one CPU, however
// much CPU time it used.
func TestPeerRest(t *testing.T) {
	for used, want := range map[time.Duration]time.Duration{
		0: minPeerRest, 10 * time.Millisecond: 40 * time.Millisecond, time.Minute: 4 * time.Minute} {
		if got := peerRest(used); got != want {
			t.Errorf("rest after %v of CPU time: %v, want %v", used, got, want)
		}
	}
}

// TestPeerFinderCPULimit (review of phase 1): the worker rests by the CPU
// time it used, also within a long round, so it never runs much longer
// than peerBurst at a time, and after the round for what is left.
func TestPeerFinderCPULimit(t *testing.T) {
	const unit, units = 30 * time.Millisecond, 20
	var cpu, rested, longest time.Duration // the worker's, read once it has ended
	f := &fakeResolver{answer: found, work: func(step func() bool) bool {
		for range units {
			cpu += unit
			if !step() {
				return false
			}
		}
		return true
	}}
	p := testFinder(t, f)
	p.cpu = func() time.Duration { return cpu }
	p.rest = func(used time.Duration) time.Duration {
		rested += used
		longest = max(longest, used)
		return 0
	}
	p.find(connTo(1, 1, false))
	var res []target.PeerResult
	waitFor(t, "the round", func() bool {
		got, _ := p.collect()
		res = append(res, got...)
		return len(res) == 1
	})
	p.stop()
	if rested != units*unit {
		t.Fatalf("it rested for %v of CPU time, want all %v", rested, units*unit)
	}
	if longest >= peerBurst+unit {
		t.Fatalf("it ran for %v at a time, want less than %v", longest, peerBurst+unit)
	}
}

// TestPeerFinderThreadCPU: the clock is the calling thread's CPU time,
// which sleeping does not add to.
func TestPeerFinderThreadCPU(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	before := threadCPU()
	time.Sleep(50 * time.Millisecond)
	if slept := threadCPU() - before; before <= 0 || slept >= 25*time.Millisecond {
		t.Fatalf("50 ms of sleep after %v count as %v of CPU time", before, slept)
	}
}

// TestPeerFinderRoundBounded: a round takes at most maxRoundPeers
// connections. The others wait for the next one, and none is lost.
func TestPeerFinderRoundBounded(t *testing.T) {
	const n = 2*maxRoundPeers + 10
	f := &fakeResolver{answer: found, gate: make(chan struct{}, 8)}
	p := testFinder(t, f)
	for i := range n {
		p.find(connTo(9090, uint16(1000+i), true))
	}
	for range 4 {
		f.gate <- struct{}{}
	}
	asked := map[target.PeerQuery]int{}
	waitFor(t, "every connection", func() bool {
		clear(asked)
		for _, round := range f.asked() {
			if len(round) > maxRoundPeers {
				t.Fatalf("a round of %d connections, want at most %d", len(round), maxRoundPeers)
			}
			for _, q := range round {
				asked[q]++
			}
		}
		return len(asked) == n
	})
	for q, times := range asked {
		if times != 1 {
			t.Fatalf("%v was looked up %d times, want once", q, times)
		}
	}
}

// TestPeerFinderStopsInRound: stop ends a long round, also while the
// worker rests in the middle of it.
func TestPeerFinderStopsInRound(t *testing.T) {
	for name, cpu := range map[string]time.Duration{"working": 0, "resting": 2 * peerBurst} {
		t.Run(name, func(t *testing.T) {
			started := make(chan struct{})
			var once sync.Once
			var used time.Duration
			f := &fakeResolver{answer: found, work: func(step func() bool) bool {
				for {
					used += cpu
					once.Do(func() { close(started) })
					if !step() {
						return false
					}
					time.Sleep(time.Millisecond) // no CPU burner
				}
			}}
			p := newPeerFinder(f)
			p.cpu = func() time.Duration { return used }
			p.rest = func(time.Duration) time.Duration { return time.Hour }
			p.find(connTo(1, 1, false))
			<-started
			stopped := make(chan struct{})
			go func() { p.stop(); close(stopped) }()
			select {
			case <-stopped:
			case <-time.After(5 * time.Second):
				t.Fatal("stop waits for the round")
			}
		})
	}
}
