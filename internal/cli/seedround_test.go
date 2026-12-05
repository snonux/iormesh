package cli

// How often the socket seeding runs, and where (task mq4): the trace loop
// takes on every peer of a round, and one seeding afterwards covers them
// all; it runs beside the loop, which handles records meanwhile.

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"git.buetow.org/iormesh/internal/bpf"
	"git.buetow.org/iormesh/internal/schema"
	"git.buetow.org/iormesh/internal/target"
	"git.buetow.org/iormesh/internal/types"
)

// loopRun is a trace loop running in the background over a session.
type loopRun struct {
	cancel context.CancelFunc
	done   chan error
}

// runLoop runs s's trace loop until stop.
func runLoop(s *session) *loopRun {
	ctx, cancel := context.WithCancel(context.Background())
	r := &loopRun{cancel: cancel, done: make(chan error, 1)}
	go func() {
		_, err := traceLoop(ctx, s, runConfig{duration: time.Hour})
		r.done <- err
	}()
	return r
}

// stop ends the loop with a stop and returns its error.
func (r *loopRun) stop(t *testing.T) {
	t.Helper()
	r.cancel()
	select {
	case err := <-r.done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the trace loop did not end")
	}
}

// waitAdded waits until the tracer has taken n processes on.
func waitAdded(t *testing.T, tr *fakeTracer, n int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		tr.mu.Lock()
		got := len(tr.added)
		tr.mu.Unlock()
		if got >= n {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d processes taken on, want %d", got, n)
		}
		time.Sleep(time.Millisecond)
	}
}

// seededAfter is how many seedings ran once more than n processes were
// taken on.
func seededAfter(tr *fakeTracer, n int) int {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	k := 0
	for _, added := range tr.seeded {
		if added > n {
			k++
		}
	}
	return k
}

// TestFollowSeedsOncePerBatch: one batch of records holds three
// connections whose ends the session traces already. Each brings a peer
// that the hop limit refused nearer, so the session takes on three peers
// while it handles the batch, and seeds once for all of them.
func TestFollowSeedsOncePerBatch(t *testing.T) {
	ft := newFollowTest(t, runConfig{followHops: 2})
	var batch []any
	for i := range uint32(3) {
		ft.up(20+i, 30+i, 40+i)
		ft.reveal(10, 20+i)
		ft.reveal(20+i, 30+i)
		ft.reveal(30+i, 40+i)
		batch = append(batch,
			inNS(tcpRecord(10, tcpSynSentRec, tcpEstablishedRec, 41000+i, 9000+i), 7),
			inNS(tcpRecord(30+i, types.TCP_STATE_SNAPSHOT, tcpEstablishedRec, 9000+i, 41000+i), 7))
	}
	ft.wantAdded(20, 30, 21, 31, 22, 32)
	r := runLoop(ft.s)
	ft.tr.records <- batch
	waitAdded(t, ft.tr, 9)
	r.stop(t)
	ft.wantAdded(20, 30, 21, 31, 22, 32, 40, 41, 42)
	if n := seededAfter(ft.tr, 6); n != 1 {
		t.Fatalf("seeded %d times for the batch's three peers, want once", n)
	}
	for _, pid := range []uint32{40, 41, 42} {
		ft.wantLog(1, fmt.Sprintf("following pid %d (hop 2)", pid))
	}
}

// TestPortSeedsOncePerRound: the port's owner has exited, and three
// processes of its program hold the port now. The session takes all three
// on in one look at the port, and seeds once for them.
func TestPortSeedsOncePerRound(t *testing.T) {
	f := newFakePort(t)
	app := target.Owner{Exe: "/usr/bin/app", UID: 1000}
	f.live[10], f.owners[10], f.holders = true, app, []uint32{10}
	tr := newFakeTracer()
	tr.sendMarks = true // the end check's mark (decision #57) before the look at the port
	c := testCorrelator(t, t.TempDir())
	s, _ := portSession(t, f, c, tr, time.Minute, 10)
	f.live[10], f.holders = false, []uint32{22, 23, 24}
	for _, pid := range f.holders {
		f.live[pid], f.owners[pid] = true, app
	}
	r := runLoop(s)
	waitAdded(t, tr, 3)
	r.stop(t)
	// The round's seeding runs beside the loop and may not have begun at
	// the stop: wait for it, so the check is of the passes, not of timing.
	s.flushSeeding()
	tr.mu.Lock()
	defer tr.mu.Unlock()
	if !slices.Equal(tr.seeded, []int{0, 3}) {
		t.Fatalf("seedings after %v targets, want one at start and one for the three owners", tr.seeded)
	}
}

// blockedSeeding is a fake tracer whose seeding waits until the test lets
// it end. losses notes each loss poll, which the loop makes at its tick.
type blockedSeeding struct {
	*fakeTracer
	entered, release, losses chan struct{}
}

// SeedSockets notes the pass as it begins (fakeTracer.seeded), then waits.
func (b *blockedSeeding) SeedSockets() error {
	err := b.fakeTracer.SeedSockets()
	b.entered <- struct{}{}
	<-b.release
	return err
}

func (b *blockedSeeding) Losses() (bpf.Losses, error) {
	select {
	case b.losses <- struct{}{}:
	default:
	}
	return b.fakeTracer.Losses()
}

func newBlockedSeeding(f *fakeTracer) *blockedSeeding {
	return &blockedSeeding{fakeTracer: f, entered: make(chan struct{}), release: make(chan struct{}),
		losses: make(chan struct{}, 1)}
}

// waitEntered waits until a seeding of b has begun.
func waitEntered(t *testing.T, b *blockedSeeding) {
	t.Helper()
	select {
	case <-b.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("no seeding began")
	}
}

// endRoundWithin ends a round of ft's session and fails the test if that
// waits: a round's end only starts a seeding (decision #54). One that ran
// the pass on the loop would block on the held pass, so the test fails
// here after 2 s instead of at the go test timeout.
func (ft *followTest) endRoundWithin() {
	ft.t.Helper()
	done := make(chan struct{})
	go func() { ft.s.endRound(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		ft.t.Fatal("the round's end waits for the seeding; it must only start one")
	}
}

// peersOf puts from's lookup result naming peers in and has the session
// follow them, as a round does, but does not end the round.
func (ft *followTest) peersOf(from uint32, peers ...uint32) {
	ft.t.Helper()
	q := connTo(40000, 8080, false)
	q.PID, q.StartNS = from, ft.start(from)
	res := target.PeerResult{Query: q}
	for _, p := range peers {
		res.Holders = append(res.Holders, target.Holder{PID: p, StartNS: ft.start(p)})
	}
	ft.s.local.finder.results = append(ft.s.local.finder.results, res)
	if err := ft.s.followPeers(); err != nil {
		ft.t.Fatal(err)
	}
}

// TestSeedingWaitsAndShares: a round that ends while a seeding runs waits
// for it, and so does the next one; then one seeding serves both. Each
// peer's line comes once a seeding that began after its take-on has ended.
func TestSeedingWaitsAndShares(t *testing.T) {
	ft := newFollowTest(t, runConfig{})
	ft.up(20, 21, 22)
	b := newBlockedSeeding(ft.tr)
	ft.s.tr = b
	ft.peersOf(10, 20)
	ft.endRoundWithin()
	waitEntered(t, b)
	ft.peersOf(10, 21)
	ft.endRoundWithin()
	ft.peersOf(10, 22)
	ft.endRoundWithin()
	ft.wantLog(0, "following pid")
	b.release <- struct{}{}
	ft.s.seedEnded(<-ft.s.seedDone())
	ft.wantLog(1, "following pid 20 (hop 1)")
	ft.wantLog(1, "following pid")
	waitEntered(t, b)
	b.release <- struct{}{}
	ft.s.seedEnded(<-ft.s.seedDone())
	ft.wantLog(3, "following pid")
	if ft.s.seeds.running || ft.s.seeds.asked || !slices.Equal(ft.tr.seeded, []int{0, 1, 3}) {
		t.Fatalf("seedings after %v processes taken on, running %v, one waiting %v; want one at start, "+
			"one for 20 and one for 21 and 22", ft.tr.seeded, ft.s.seeds.running, ft.s.seeds.asked)
	}
}

// orderedSeeding notes each seeding among the drain's switches and marks.
type orderedSeeding struct{ *fakeTracer }

func (o orderedSeeding) SeedSockets() error {
	o.mu.Lock()
	o.order = append(o.order, "seed")
	o.mu.Unlock()
	return o.fakeTracer.SeedSockets()
}

// TestSeedingBeforeSwitch: a peer taken on before the drain is seeded, and
// gets its line, before the drain switch stops the followed processes, so
// no seeding runs across the switch (decision #54).
func TestSeedingBeforeSwitch(t *testing.T) {
	ft := newFollowTest(t, runConfig{})
	ft.up(20)
	ft.s.tr = orderedSeeding{ft.tr}
	ft.peersOf(10, 20)
	if err := ft.s.stopFollowed(); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(ft.tr.order, []string{"seed", "stop"}) {
		t.Fatalf("order %v, want the seeding before the switch", ft.tr.order)
	}
	ft.wantLog(1, "following pid 20 (hop 1)")
}

// TestSeedingBeforeClose: the session's end waits for a seeding that runs
// before it closes the tracer, and the peer gets its line.
func TestSeedingBeforeClose(t *testing.T) {
	ft := newFollowTest(t, runConfig{})
	ft.up(20)
	b := newBlockedSeeding(ft.tr)
	ft.s.tr = b
	ft.peersOf(10, 20)
	ft.endRoundWithin()
	waitEntered(t, b)
	ft.s.local.finder = nil // no worker to stop
	done := make(chan error, 1)
	go func() { done <- ft.s.end(runConfig{}, outputs{}, schema.EndStop, nil, io.Discard) }()
	time.Sleep(200 * time.Millisecond)
	ft.tr.mu.Lock()
	closed := ft.tr.closed
	ft.tr.mu.Unlock()
	b.release <- struct{}{}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if closed {
		t.Fatal("the tracer closed while a seeding ran")
	}
	ft.wantLog(1, "following pid 20 (hop 1)")
}

// TestSeedingBesideLoop: while a seeding runs, however long, the trace loop
// goes on: it polls the loss counters at its tick. The peer's line comes
// once the seeding has ended, while the loop runs.
func TestSeedingBesideLoop(t *testing.T) {
	ft := newFollowTest(t, runConfig{})
	ft.up(20)
	b := newBlockedSeeding(ft.tr)
	ft.s.tr = b
	log := &syncBuffer{}
	ft.s.log = log
	r := runLoop(ft.s)
	q := connTo(40000, 8080, false)
	q.PID, q.StartNS = 10, ft.start(10)
	f := ft.s.local.finder
	f.mu.Lock()
	f.results = append(f.results, target.PeerResult{Query: q, Holders: []target.Holder{{PID: 20, StartNS: ft.start(20)}}})
	f.mu.Unlock()
	post(f.ready)
	select {
	case <-b.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("no seeding for the peer")
	}
	select {
	case <-b.losses: // one the loop may have made before
	default:
	}
	select {
	case <-b.losses:
	case <-time.After(2 * time.Second):
		close(b.release)
		r.stop(t)
		t.Fatal("the trace loop stands still while the seeding runs")
	}
	if strings.Contains(log.String(), "following pid 20") {
		t.Fatal("the line came before the seeding ended")
	}
	close(b.release)
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(log.String(), "following pid 20 (hop 1)") {
		if time.Now().After(deadline) {
			r.stop(t)
			t.Fatalf("no line once the seeding ended; stderr:\n%s", log.String())
		}
		time.Sleep(time.Millisecond)
	}
	r.stop(t)
}
