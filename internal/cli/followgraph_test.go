package cli

import (
	"maps"
	"math/rand/v2"
	"slices"
	"testing"

	"git.buetow.org/iormesh/internal/types"
)

func inc(pid uint32) incarnation { return incarnation{pid: pid, start: 1} }

// tracedPIDs are the graph's traced processes with their hops.
func tracedPIDs(g *followGraph) map[uint32]int {
	out := map[uint32]int{}
	for p, n := range g.nodes {
		if n.hop != untraced {
			out[p.pid] = n.hop
		}
	}
	return out
}

// adoptAll adopts ready and whatever each adoption makes ready.
func adoptAll(g *followGraph, ready []incarnation) {
	for len(ready) > 0 {
		p := ready[0]
		ready = append(ready[1:], g.adopted(p)...)
	}
}

func wantTraced(t *testing.T, g *followGraph, want map[uint32]int) {
	t.Helper()
	if got := tracedPIDs(g); !maps.Equal(got, want) {
		t.Fatalf("traced (pid: hop) %v, want %v", got, want)
	}
}

// TestFollowGraphLoops: in a cycle, a diamond, or when a process reveals
// itself or one already traced, each process is ready for adoption once.
func TestFollowGraphLoops(t *testing.T) {
	g := newFollowGraph(0)
	g.target(inc(1))
	ready := map[uint32]int{}
	see := func(from, to uint32) {
		for _, p := range g.see(inc(from), inc(to)) {
			ready[p.pid]++
			if more := g.adopted(p); len(more) != 0 {
				t.Fatalf("adopting %d made %v ready", p.pid, more)
			}
		}
	}
	for range 3 {
		for _, e := range [][2]uint32{{1, 1}, {1, 2}, {2, 1}, {1, 3}, {2, 4}, {3, 4}, {4, 1}} {
			see(e[0], e[1])
		}
	}
	if want := (map[uint32]int{2: 1, 3: 1, 4: 1}); !maps.Equal(ready, want) {
		t.Fatalf("ready for adoption %v, want once each %v", ready, want)
	}
	wantTraced(t, g, map[uint32]int{1: 0, 2: 1, 3: 1, 4: 1})
}

// TestFollowGraphShorterPath: 1-2-3-4-5 with a limit of 3 stops before 5;
// the late link 1-4 lowers 4's hop, which makes 5 ready, and lowers 3's
// no further than its own shortest path. A target stays at hop 0.
func TestFollowGraphShorterPath(t *testing.T) {
	g := newFollowGraph(3)
	g.target(inc(1))
	for _, e := range [][2]uint32{{1, 2}, {2, 3}, {3, 4}, {4, 5}} {
		adoptAll(g, g.see(inc(e[0]), inc(e[1])))
	}
	wantTraced(t, g, map[uint32]int{1: 0, 2: 1, 3: 2, 4: 3})
	adoptAll(g, g.see(inc(1), inc(4)))
	wantTraced(t, g, map[uint32]int{1: 0, 2: 1, 3: 2, 4: 1, 5: 2})
}

// TestFollowGraphFork: a child has its parent's hop, follows it down, and
// never lowers its parent's.
func TestFollowGraphFork(t *testing.T) {
	g := newFollowGraph(2)
	g.target(inc(1))
	adoptAll(g, g.see(inc(1), inc(2)))
	adoptAll(g, g.see(inc(2), inc(3)))
	g.fork(inc(3), inc(30), types.ClassFollowed)
	adoptAll(g, g.see(inc(30), inc(4)))
	wantTraced(t, g, map[uint32]int{1: 0, 2: 1, 3: 2, 30: 2})
	adoptAll(g, g.target(inc(3))) // it turns out to be a target itself
	wantTraced(t, g, map[uint32]int{1: 0, 2: 1, 3: 0, 30: 0, 4: 1})
	g.fork(inc(2), inc(20), types.ClassFollowed)
	adoptAll(g, g.target(inc(20)))
	if h := g.nodes[inc(2)].hop; h != 1 {
		t.Fatalf("a child at hop 0 moved its parent to hop %d, want 1", h)
	}
}

// TestFollowGraphForget: an exited process is forgotten with the untraced
// peers only it revealed, and its reused pid is a new process.
func TestFollowGraphForget(t *testing.T) {
	g := newFollowGraph(1)
	g.target(inc(1))
	adoptAll(g, g.see(inc(1), inc(2)))
	if ready := g.see(inc(2), inc(3)); len(ready) != 0 {
		t.Fatalf("%v is ready past the limit", ready)
	}
	g.forget(inc(2))
	if len(g.nodes) != 1 {
		t.Fatalf("%d processes remembered, want only the target", len(g.nodes))
	}
	again := incarnation{pid: 2, start: 99}
	if ready := g.see(inc(1), again); !slices.Equal(ready, []incarnation{again}) {
		t.Fatalf("a reused pid: ready %v, want %v", ready, again)
	}
}

// TestFollowGraphRefusedBounded: the peers past the hop limit are
// remembered only up to maxRefusedPeers.
func TestFollowGraphRefusedBounded(t *testing.T) {
	g := newFollowGraph(1)
	g.target(inc(1))
	adoptAll(g, g.see(inc(1), inc(2)))
	for pid := uint32(10); pid < 10+2*maxRefusedPeers; pid++ {
		g.see(inc(2), inc(pid))
	}
	if n := len(g.nodes) - 2; n > maxRefusedPeers {
		t.Fatalf("%d refused peers remembered, want at most %d", n, maxRefusedPeers)
	}
	if !g.full {
		t.Fatal("dropping a refused peer was not noted")
	}
}

// TestFollowGraphUntracedBounded (review of phase 1): peers within the
// hop limit that were not adopted, whatever refused them, are bounded
// too. A new one is still offered, and takes the place of the one
// remembered longest. Each one dropped is reported.
func TestFollowGraphUntracedBounded(t *testing.T) {
	g := newFollowGraph(0)
	g.target(inc(1))
	dropped := map[incarnation]int{}
	g.dropped = func(p incarnation) { dropped[p]++ }
	const extra = 10
	for pid := uint32(10); pid < 10+maxRefusedPeers+extra; pid++ {
		if ready := g.see(inc(1), inc(pid)); !slices.Equal(ready, []incarnation{inc(pid)}) {
			t.Fatalf("pid %d: ready %v, want it offered", pid, ready)
		}
	}
	if n := len(g.nodes) - 1; n != maxRefusedPeers || g.refused != n || len(g.nodes[inc(1)].links) != n {
		t.Fatalf("%d untraced peers (%d counted, %d links), want %d", n, g.refused, len(g.nodes[inc(1)].links),
			maxRefusedPeers)
	}
	if !g.full || len(dropped) != extra || dropped[inc(10)] != 1 || g.knows(inc(10)) || !g.knows(inc(10+extra)) {
		t.Fatalf("full %v, %d dropped; want the %d oldest", g.full, len(dropped), extra)
	}
}

// TestFollowGraphSweep: a sweep forgets the untraced peers that have
// exited, as the incarnations they were, a few at a time and all in the
// end. It never touches a traced process.
func TestFollowGraphSweep(t *testing.T) {
	g := newFollowGraph(0)
	g.target(inc(1))
	adoptAll(g, g.see(inc(1), inc(2)))
	for pid := uint32(10); pid < 30; pid++ {
		g.see(inc(1), inc(pid))
	}
	reused := incarnation{pid: 10, start: 2}
	g.see(inc(1), reused)
	asked := map[incarnation]int{}
	alive := func(p incarnation) bool {
		asked[p]++
		return p == reused || p.pid >= 20
	}
	g.sweep(5, alive)
	if len(asked) != 5 {
		t.Fatalf("one sweep asked about %d peers, want 5", len(asked))
	}
	for range 4 {
		g.sweep(5, alive)
	}
	if len(asked) != 21 || asked[inc(1)]+asked[inc(2)] != 0 {
		t.Fatalf("asked about %v, want each untraced peer", asked)
	}
	if g.refused != 11 || g.knows(inc(10)) || !g.knows(reused) || !g.knows(inc(2)) {
		t.Fatalf("%d untraced peers are left, want the 11 that run", g.refused)
	}
}

// TestFollowGraphRefusedCount: an untraced peer that becomes traced, in
// whichever way, no longer counts as a refused one.
func TestFollowGraphRefusedCount(t *testing.T) {
	g := newFollowGraph(1)
	g.target(inc(1))
	adoptAll(g, g.see(inc(1), inc(2)))
	for _, pid := range []uint32{3, 4, 5} {
		g.see(inc(2), inc(pid))
	}
	if g.refused != 3 {
		t.Fatalf("%d refused peers, want 3", g.refused)
	}
	g.target(inc(3))
	g.fork(inc(1), inc(4), types.ClassTarget)
	g.forget(inc(5))
	if g.refused != 0 {
		t.Fatalf("%d refused peers after all were traced or forgotten, want 0", g.refused)
	}
}

// bfs is the processes within limit links of process 0.
func bfs(links [][2]uint32, limit int) map[uint32]int {
	hops := map[uint32]int{0: 0}
	for range limit {
		next := maps.Clone(hops)
		for _, l := range links {
			for _, e := range [][2]uint32{l, {l[1], l[0]}} {
				if h, ok := hops[e[0]]; ok {
					if old, seen := next[e[1]]; !seen || h+1 < old {
						next[e[1]] = h + 1
					}
				}
			}
		}
		hops = next
	}
	return hops
}

// TestFollowGraphAnyOrder: whatever order connections are revealed in,
// the hop limit alone gives the processes, and the hops, of a
// breadth-first search. A link is revealed once, by an end that is
// traced by then, so nothing the limit refused is revealed again.
func TestFollowGraphAnyOrder(t *testing.T) {
	for seed := range uint64(500) {
		r := rand.New(rand.NewPCG(seed, 45))
		n, limit := 2+r.IntN(9), 1+r.IntN(4)
		var links [][2]uint32
		for range n + r.IntN(n) {
			links = append(links, [2]uint32{uint32(r.IntN(n)), uint32(r.IntN(n))})
		}
		want := bfs(links, limit)
		g := newFollowGraph(limit)
		g.target(inc(0))
		left, ready := slices.Clone(links), []incarnation(nil)
		for {
			// Adopt something or reveal something, at random.
			if len(ready) > 0 && r.IntN(2) == 0 {
				i := r.IntN(len(ready))
				p := ready[i]
				ready = append(slices.Delete(ready, i, i+1), g.adopted(p)...)
				continue
			}
			traced := tracedPIDs(g)
			var can []int
			for i, l := range left {
				_, a := traced[l[0]]
				_, b := traced[l[1]]
				if a || b {
					can = append(can, i)
				}
			}
			if len(can) == 0 && len(ready) == 0 {
				break
			}
			if len(can) == 0 {
				continue
			}
			i := can[r.IntN(len(can))]
			from, to := left[i][0], left[i][1]
			if _, ok := traced[from]; !ok {
				from, to = to, from
			}
			left = slices.Delete(left, i, i+1)
			ready = append(ready, g.see(inc(from), inc(to))...)
		}
		if got := tracedPIDs(g); !maps.Equal(got, want) {
			t.Fatalf("seed %d, limit %d, links %v: got %v, want %v", seed, limit, links, got, want)
		}
	}
}

// TestFollowGraphForgetKeepsLineage (decision #52): the followed 20 forks
// 21, which forks 22, and 21 exits and is forgotten. When 20 becomes a
// target, 22 is one too, and its nearest ancestor is 20: forgetting a
// process links its children to its parent, so a promotion still reaches
// them. Before #52 the link was dropped, and 22 stayed at hop 1.
func TestFollowGraphForgetKeepsLineage(t *testing.T) {
	g := newFollowGraph(0)
	g.target(inc(10))
	adoptAll(g, g.see(inc(10), inc(20)))
	g.fork(inc(20), inc(21), types.ClassFollowed)
	g.fork(inc(21), inc(22), types.ClassFollowed)
	wantTraced(t, g, map[uint32]int{10: 0, 20: 1, 21: 1, 22: 1})
	g.forget(inc(21))
	if kin := g.kin(inc(22)); kin[0].PID != 20 {
		t.Errorf("22's nearest ancestor after 21 was forgotten is %+v, want 20", kin[0])
	}
	g.target(inc(20))
	wantTraced(t, g, map[uint32]int{10: 0, 20: 0, 22: 0})
}
