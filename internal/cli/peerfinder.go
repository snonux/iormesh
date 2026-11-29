package cli

import (
	"errors"
	"fmt"
	"net/netip"
	"sync"
	"time"

	"iormesh/internal/target"
)

const (
	// maxPendingPeers bounds the connections waiting for their lookup.
	maxPendingPeers = 4096
	// After a round the worker rests four times as long as it took, so
	// it uses at most a fifth of one CPU, within these bounds: the first
	// one batches a burst, the second bounds how long a peer waits.
	minPeerRest = 5 * time.Millisecond
	maxPeerRest = time.Second
	// A listener only the service manager holds is looked up
	// maxPeerTries times, peerRetryEvery apart: the connection that
	// revealed it may be the one that starts its service.
	maxPeerTries   = 10
	peerRetryEvery = time.Second
)

// peerResolver is what the finder needs of target.PeerResolver.
type peerResolver interface {
	Resolve([]target.PeerQuery) []target.PeerResult
}

// peerFinder looks up the local peers of a following session's
// connections (decision #45) on a goroutine of its own: a lookup may
// read every process's fd table, which the trace loop must not wait for.
// The loop hands connections over (find), is told of results (wake) and
// takes them (collect); it alone changes the session. A nil *peerFinder
// is a session that does not follow; its methods do nothing.
type peerFinder struct {
	resolver   peerResolver
	rest       func(took time.Duration) time.Duration
	retryEvery time.Duration
	work       chan struct{} // holds a token while connections wait
	ready      chan struct{} // holds one while results or lines wait
	quit, done chan struct{}
	once       sync.Once // closes quit

	mu      sync.Mutex
	stopped bool
	pending map[target.PeerQuery]*pendingPeer
	results []target.PeerResult
	lines   []string
	// full says the current overflow was named; cleared when a round
	// takes the waiting connections.
	full bool
	// retries are the worker's alone.
	retries []peerRetry
}

// pendingPeer is the waiting connections of one key (peerKey): the first
// and the latest one. A server's connections all lead to its listener,
// but one closed by now may prove less than another.
type pendingPeer struct {
	first, latest target.PeerQuery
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
	f := &peerFinder{resolver: r, rest: peerRest, retryEvery: peerRetryEvery,
		work: make(chan struct{}, 1), ready: make(chan struct{}, 1),
		quit: make(chan struct{}), done: make(chan struct{}),
		pending: map[target.PeerQuery]*pendingPeer{}}
	go f.run()
	return f
}

// peerRest is how long the worker rests after a round that took took.
func peerRest(took time.Duration) time.Duration {
	return min(max(4*took, minPeerRest), maxPeerRest)
}

// peerKey is what q is deduplicated by: the connections of one process
// to one server are one, whatever their local port, while each inbound
// connection may come from another client.
func peerKey(q target.PeerQuery) target.PeerQuery {
	if !q.Inbound {
		q.Local = netip.AddrPort{}
	}
	return q
}

// find queues the lookup of q's peer. It never blocks on a lookup. Past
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
	key := peerKey(q)
	if p, ok := f.pending[key]; ok {
		p.latest = q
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
	f.pending[key] = &pendingPeer{first: q, latest: q}
	post(f.work)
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

// stop ends the worker and waits for it: for the round it is in, at most.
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
// and a rest after each.
func (f *peerFinder) run() {
	defer close(f.done)
	for f.await() {
		start := time.Now()
		f.round()
		if !f.pause(f.rest(time.Since(start))) {
			return
		}
	}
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

// round looks up every waiting connection and due retry, and hands the
// results to the loop.
func (f *peerFinder) round() {
	qs, tries := f.take()
	if len(qs) == 0 {
		return
	}
	res := f.resolver.Resolve(qs)
	due := time.Now().Add(f.retryEvery)
	for _, r := range res {
		n := tries[r.Query] + 1
		if errors.Is(r.Err, target.ErrManagerOnly) && n < maxPeerTries && len(f.retries) < maxPendingPeers {
			f.retries = append(f.retries, peerRetry{q: r.Query, due: due, tries: n})
		}
	}
	f.mu.Lock()
	f.results = append(f.results, res...)
	f.mu.Unlock()
	post(f.ready)
}

// take removes and returns the waiting connections and the due retries,
// with how often each of the latter was looked up.
func (f *peerFinder) take() ([]target.PeerQuery, map[target.PeerQuery]int) {
	f.mu.Lock()
	var qs []target.PeerQuery
	for _, p := range f.pending {
		qs = append(qs, p.first)
		if p.latest != p.first {
			qs = append(qs, p.latest)
		}
	}
	clear(f.pending)
	f.full = false
	f.mu.Unlock()
	tries := map[target.PeerQuery]int{}
	now := time.Now()
	for len(f.retries) > 0 && !f.retries[0].due.After(now) {
		r := f.retries[0]
		f.retries = f.retries[1:]
		if tries[r.q] == 0 {
			qs = append(qs, r.q)
		}
		tries[r.q] = max(tries[r.q], r.tries)
	}
	return qs, tries
}
