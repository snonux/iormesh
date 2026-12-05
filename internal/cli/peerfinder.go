package cli

import (
	"errors"
	"fmt"
	"runtime"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"git.buetow.org/iormesh/internal/target"
)

const (
	// maxPendingPeers bounds the connections waiting for their lookup,
	// and maxRoundPeers how many of them one round takes, so a round's
	// results do not wait for all of them.
	maxPendingPeers = 4096
	maxRoundPeers   = 256
	// The worker rests four times as long as it used CPU time (peerRest),
	// after a round and within one once it used peerBurst, so it uses at
	// most a fifth of one CPU. What it does between two steps of a round
	// (target.PeerResolver.Round) can make one burst longer, which its
	// rest makes up for. There is no upper bound on a rest: a peer then
	// waits. The limit is for the worker's own thread, not the garbage
	// collector's work for it. minPeerRest batches a burst of
	// connections.
	peerBurst   = 100 * time.Millisecond
	minPeerRest = 5 * time.Millisecond
	// A listener only the service manager holds is looked up
	// maxPeerTries times, peerRetryEvery apart: the connection that
	// revealed it may be the one that starts its service. So is a UDP
	// connect that is not proven yet: its first datagram may be what
	// makes conntrack's entry for it (decision #56, retried).
	maxPeerTries   = 10
	peerRetryEvery = time.Second
)

// peerResolver is what the finder needs of target.PeerResolver.
type peerResolver interface {
	Round(qs []target.PeerQuery, step func() bool) []target.PeerResult
}

// peerFinder looks up the local peers of a following session's
// connections (decision #45) on a goroutine of its own: a lookup may
// read every process's fd table, which the trace loop must not wait for.
// The loop hands connections over (find), is told of results (wake) and
// takes them (collect); it alone changes the session. A nil *peerFinder
// is a session that does not follow; its methods do nothing.
type peerFinder struct {
	resolver peerResolver
	// rest is how long the worker rests for the CPU time it used, which
	// cpu reads; rested is its reading at the last rest, the worker's.
	rest       func(used time.Duration) time.Duration
	cpu        func() time.Duration
	rested     time.Duration
	retryEvery time.Duration
	work       chan struct{} // holds a token while connections wait
	ready      chan struct{} // holds one while results or lines wait
	quit, done chan struct{}
	once       sync.Once // closes quit

	mu      sync.Mutex
	stopped bool
	pending map[target.PeerQuery]bool
	results []target.PeerResult
	lines   []string
	// full says the current overflow was named; cleared when a round
	// takes the waiting connections.
	full bool
	// retries are the worker's alone.
	retries []peerRetry
}

// peerRetry is a connection to look up again at due, for the tries-th
// time.
type peerRetry struct {
	q     target.PeerQuery
	due   time.Time
	tries int
}

// newPeerFinder returns a finder using r, with its worker running.
func newPeerFinder(r peerResolver) *peerFinder {
	f := &peerFinder{resolver: r, rest: peerRest, cpu: threadCPU, retryEvery: peerRetryEvery,
		work: make(chan struct{}, 1), ready: make(chan struct{}, 1),
		quit: make(chan struct{}), done: make(chan struct{}),
		pending: map[target.PeerQuery]bool{}}
	go f.run()
	return f
}

// peerRest is how long the worker rests after it used that much CPU time.
func peerRest(used time.Duration) time.Duration {
	return max(4*used, minPeerRest)
}

// threadCPU is the CPU time, user and system, of the calling thread. If
// it cannot be read, the time since the program started stands in for
// it: it passes at least as fast, so the worker rests more, not less.
func threadCPU() time.Duration {
	var ts unix.Timespec
	if unix.ClockGettime(unix.CLOCK_THREAD_CPUTIME_ID, &ts) != nil {
		return time.Since(programStart)
	}
	return time.Duration(ts.Nano())
}

var programStart = time.Now()

// find queues the lookup of q's peer. Every connection is looked up on
// its own: two clients of a server are two processes, and two
// connections to a server may be served by two. The resolver makes a
// round of them cheap. It never blocks on a lookup. Past
// maxPendingPeers q is dropped, which is named once per overflow; a
// later connection of the same peer may still reveal it.
func (f *peerFinder) find(q target.PeerQuery) {
	if f == nil {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.stopped {
		return
	}
	if f.pending[q] {
		return
	}
	if len(f.pending) >= maxPendingPeers {
		if !f.full {
			f.full = true
			f.lines = append(f.lines, fmt.Sprintf("%d connections wait for their local peer's lookup already; "+
				"further ones are not followed until it catches up", maxPendingPeers))
			post(f.ready)
		}
		return
	}
	f.pending[q] = true
	post(f.work)
}

// drop takes q back if its lookup has not begun.
func (f *peerFinder) drop(q target.PeerQuery) {
	if f == nil {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.pending, q)
}

// wake receives when collect has something new; nil without a finder,
// which never receives.
func (f *peerFinder) wake() <-chan struct{} {
	if f == nil {
		return nil
	}
	return f.ready
}

// collect returns the results and the lines to print since the last call.
func (f *peerFinder) collect() ([]target.PeerResult, []string) {
	if f == nil {
		return nil, nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	res, lines := f.results, f.lines
	f.results, f.lines = nil, nil
	return res, lines
}

// stop ends the worker and waits for it: until the next step of the round
// it is in, at most.
func (f *peerFinder) stop() {
	if f == nil {
		return
	}
	f.mu.Lock()
	f.stopped = true
	clear(f.pending)
	f.mu.Unlock()
	f.once.Do(func() { close(f.quit) })
	<-f.done
}

// post puts a token into c unless it holds one.
func post(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

// run is the worker: a round whenever connections wait or a retry is due,
// and a rest after each. It keeps its thread, whose CPU time is then its
// own.
func (f *peerFinder) run() {
	defer close(f.done)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	for f.await() {
		f.rested = f.cpu()
		f.round()
		if !f.restNow() {
			return
		}
	}
}

// step is called between the parts of a round: it rests once the worker
// has used peerBurst of CPU time since its last rest. false means stop.
func (f *peerFinder) step() bool {
	if f.cpu()-f.rested >= peerBurst {
		return f.restNow()
	}
	select {
	case <-f.quit:
		return false
	default:
		return true
	}
}

// restNow rests for the CPU time used since the last rest; false means
// stop.
func (f *peerFinder) restNow() bool {
	ok := f.pause(f.rest(f.cpu() - f.rested))
	f.rested = f.cpu()
	return ok
}

// await waits until there is work; false means stop.
func (f *peerFinder) await() bool {
	var due <-chan time.Time
	if len(f.retries) > 0 {
		next := f.retries[0].due // all wait equally long, so the first is next
		t := time.NewTimer(time.Until(next))
		defer t.Stop()
		due = t.C
	}
	select {
	case <-f.quit:
		return false
	case <-f.work:
	case <-due:
	}
	return true
}

func (f *peerFinder) pause(d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-f.quit:
		return false
	case <-t.C:
		return true
	}
}

// round looks up the waiting connections and due retries it takes, and
// hands the results to the loop. A UDP connect that is tried again hands
// over nothing yet: its "not proven" line would come before the peer it
// may find a second later (review of task sq4). Its last try's result, or
// the first that proves it, is handed over.
func (f *peerFinder) round() {
	qs, tries := f.take()
	if len(qs) == 0 {
		return
	}
	res := f.resolver.Round(qs, f.step)
	due := time.Now().Add(f.retryEvery)
	out := res[:0:0]
	for _, r := range res {
		n := tries[r.Query] + 1
		again := retried(r) && n < maxPeerTries && len(f.retries) < maxPendingPeers
		if again {
			f.retries = append(f.retries, peerRetry{q: r.Query, due: due, tries: n})
		}
		if !again || !r.Query.Connect {
			out = append(out, r)
		}
	}
	f.mu.Lock()
	f.results = append(f.results, out...)
	f.mu.Unlock()
	post(f.ready)
}

// retried reports whether r's lookup is tried again: a listener only the
// service manager holds, whose service this connection may start, and a
// UDP connect not proven yet, whose first datagram may be what makes
// conntrack's entry for it (decision #56).
func retried(r target.PeerResult) bool {
	return errors.Is(r.Err, target.ErrManagerOnly) ||
		(r.Query.UDP && r.Query.Connect && errors.Is(r.Err, target.ErrPeerUnproven))
}

// take removes and returns due retries and waiting connections, up to
// maxRoundPeers together, with how often each retry was looked up.
// Retries come first, and take at most half, so neither keeps the other
// waiting. What is left over stays for the next round.
func (f *peerFinder) take() ([]target.PeerQuery, map[target.PeerQuery]int) {
	var qs []target.PeerQuery
	tries := map[target.PeerQuery]int{}
	now := time.Now()
	for len(qs) < maxRoundPeers/2 && len(f.retries) > 0 && !f.retries[0].due.After(now) {
		r := f.retries[0]
		f.retries = f.retries[1:]
		if tries[r.q] == 0 {
			qs = append(qs, r.q)
		}
		tries[r.q] = max(tries[r.q], r.tries)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for q := range f.pending {
		if len(qs) >= maxRoundPeers {
			post(f.work)
			break
		}
		delete(f.pending, q)
		if tries[q] == 0 {
			qs = append(qs, q)
		}
	}
	f.full = false
	return qs, tries
}
