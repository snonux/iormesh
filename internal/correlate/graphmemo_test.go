package correlate

import (
	"fmt"
	"io"
	"math/rand/v2"
	"reflect"
	"testing"

	"git.buetow.org/iormesh/internal/schema"
)

// socketWriteAllocs is the allocations of one emitted socket write on a
// connection that already has its conn id: a client connect to an
// untraced peer, cut short by a cap of 10 (decision #66) so that every
// later write is emitted at once, into a sink that keeps nothing.
func socketWriteAllocs(t *testing.T, noGraph bool) float64 {
	t.Helper()
	c := New(Config{Host: Host{ID: "h1", Project: "p"}, Sink: schema.NewNDJSONSink(io.Discard),
		MaxHeld: 10, NoGraph: noGraph,
		ProcInfo: func(pid uint32) (string, uint64) { return "proc", 1000 + uint64(pid) }})
	f := connectUntraced(t, c)
	for range 50 { // past the cap: the socket has its conn id, the queue is empty
		f.write(6, 1)
	}
	if c.queue.len() != 0 || c.FuseCutShort() != 1 {
		t.Fatalf("setup: %d events held, %d windows cut; want 0 and 1", c.queue.len(), c.FuseCutShort())
	}
	return testing.AllocsPerRun(1000, func() { f.write(6, 1) })
}

// TestRepeatedSocketEventAddsNoGraphAllocs is task 6v4's bound: a socket
// event of a (process, conn id) pair the graph already holds must cost
// what it costs with the graph off. Before the memo every such event
// built the socket's and the process's node id again (four allocations)
// to write a node and an edge that were there.
func TestRepeatedSocketEventAddsNoGraphAllocs(t *testing.T) {
	kept, off := socketWriteAllocs(t, false), socketWriteAllocs(t, true)
	if kept > off {
		t.Fatalf("a repeated socket write allocates %.0f times with the graph kept, %.0f with it off: "+
			"the graph must not pay again for a pair it holds", kept, off)
	}
}

// TestConnectedMemoKeepsGraph proves the memo changes no graph: random
// sequences of connected calls go through connected (the memo) and
// through addConnected (every call written, the path before task 6v4),
// and the two graphs must be equal after every call. Few pids,
// incarnations and conn ids make repeats the common case, and fused is
// random per call, so one (process, conn id) pair also flips its state
// back and forth, the one case in which a repeat must be written again.
func TestConnectedMemoKeepsGraph(t *testing.T) {
	for seed := range uint64(20) {
		rng := rand.New(rand.NewPCG(seed, 6))
		memo, plain := newGraphBuilder("h1"), newGraphBuilder("h1")
		for i := range 2000 {
			pid, inc := uint32(1+rng.IntN(3)), uint64(1+rng.IntN(2))
			conn, fused := fmt.Sprintf("conn%d", rng.IntN(4)), rng.IntN(4) == 0
			memo.connected(pid, inc, conn, fused)
			plain.addConnected(pid, inc, conn, fused)
			if got, want := memo.build(), plain.build(); !reflect.DeepEqual(got, want) {
				t.Fatalf("seed %d, call %d (pid %d, inc %d, %s, fused %v): graph with the memo\n%+v\nwithout\n%+v",
					seed, i, pid, inc, conn, fused, got, want)
			}
		}
	}
}
