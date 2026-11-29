package cli

import (
	"container/list"

	"iormesh/internal/target"
)

// untraced is the hop of a process the graph knows only as a traced one's
// peer.
const untraced = -1

// maxRefusedPeers bounds the untraced peers a followGraph remembers,
// whatever left them untraced: the hop limit, the max, too many traced
// processes, a full target_map or another failed adoption.
const maxRefusedPeers = 4096

// incarnation is one process: its pid alone may be reused.
type incarnation struct {
	pid   uint32
	start uint64
}

// followGraph is the visited set of a session that follows its targets'
// local peers (decision #45): its traced processes, the connections that
// link them, and each one's hop, the number of links from the nearest
// target. A link counts both ways, whichever end revealed it; a forked
// child has at most its parent's hop, and its own never changes its
// parent's. Hops only ever go down, so updating them ends, and every
// link is remembered, also one to a peer past the hop limit. So with
// that limit alone, the processes followed do not depend on the order
// in which connections are seen, as long as no untraced peer that still
// runs was dropped (full): a shorter path to a dropped one counts only
// if another connection reveals it again. With the max, or any other
// refusal, the order always counts. It is the session goroutine's.
type followGraph struct {
	limit int // the hop limit, 0 for none
	nodes map[incarnation]*followNode
	// refused counts the untraced nodes, and order has them, the one
	// remembered (or found alive, sweep) longest ago first. full says
	// one was dropped for another (maxRefusedPeers), for the session to
	// name.
	refused int
	order   *list.List
	full    bool
	// dropped, if set, is told of every process forgotten.
	dropped func(incarnation)
}

// followNode is one process. Its links are kept at both ends, and its
// children and parent are traced processes.
type followNode struct {
	hop      int
	links    map[incarnation]bool
	children map[incarnation]bool
	parent   incarnation
	// place is an untraced node's in followGraph.order, nil if traced.
	place *list.Element
}

func newFollowGraph(limit int) *followGraph {
	return &followGraph{limit: limit, nodes: map[incarnation]*followNode{}, order: list.New()}
}

// knows reports whether p is in the graph, traced or not.
func (g *followGraph) knows(p incarnation) bool { return g.nodes[p] != nil }

// add puts p, which the graph does not know, into it.
func (g *followGraph) add(p incarnation, hop int) *followNode {
	n := &followNode{hop: hop, links: map[incarnation]bool{}, children: map[incarnation]bool{}}
	g.nodes[p] = n
	if hop == untraced {
		g.refused++
		n.place = g.order.PushBack(p)
	}
	return n
}

// countTraced stops counting n among the untraced nodes, if it was one.
func (g *followGraph) countTraced(n *followNode) {
	if n.place != nil {
		g.refused--
		g.order.Remove(n.place)
		n.place = nil
	}
}

// remove takes p, whose node is n, out of the graph's books.
func (g *followGraph) remove(p incarnation, n *followNode) {
	delete(g.nodes, p)
	g.countTraced(n)
	if g.dropped != nil {
		g.dropped(p)
	}
}

// sweep asks alive about the n untraced peers it has not been asked about
// for longest, and forgets those that have exited. Asking about a few at
// a time bounds its cost.
func (g *followGraph) sweep(n int, alive func(incarnation) bool) {
	for i := min(n, g.order.Len()); i > 0 && g.order.Len() > 0; i-- {
		e := g.order.Front()
		if p := e.Value.(incarnation); alive(p) {
			g.order.MoveToBack(e)
		} else {
			g.forget(p)
		}
	}
}

// traced reports whether p is traced, and its hop.
func (g *followGraph) traced(p incarnation) (hop int, ok bool) {
	n := g.nodes[p]
	if n == nil || n.hop == untraced {
		return 0, false
	}
	return n.hop, true
}

// kin returns p's traced ancestors, nearest first, as many as fit. One
// that was forgotten ends the line.
func (g *followGraph) kin(p incarnation) (kin [len(target.PeerQuery{}.Kin)]target.Holder) {
	for i := range kin {
		n := g.nodes[p]
		if n == nil || n.parent == (incarnation{}) {
			break
		}
		p = n.parent
		kin[i] = target.Holder{PID: p.pid, StartNS: p.start}
	}
	return kin
}

// target makes p a target, at hop 0, and returns the untraced peers that
// may be adopted because of it.
func (g *followGraph) target(p incarnation) []incarnation {
	if g.nodes[p] == nil {
		g.add(p, 0)
		return nil
	}
	return g.lower(p, 0)
}

// fork makes child, forked by the traced parent, traced at its hop, and
// returns the untraced peers that may be adopted because of it.
func (g *followGraph) fork(parent, child incarnation) []incarnation {
	hop, ok := g.traced(parent)
	if !ok || parent == child {
		return nil
	}
	if g.nodes[child] == nil {
		g.add(child, hop)
	}
	g.nodes[parent].children[child], g.nodes[child].parent = true, parent
	return g.lower(child, hop)
}

// see notes a connection between from, a traced process, and to, and
// returns the untraced processes that may be adopted because of it: to,
// if it is untraced and within the limit, or peers behind a process
// whose hop it lowered. Seeing a link again costs two lookups, and
// returns to again for as long as it stays untraced. At maxRefusedPeers
// a new peer takes the place of the first in order, and can be adopted
// like any other.
func (g *followGraph) see(from, to incarnation) []incarnation {
	hop, ok := g.traced(from)
	if !ok || from == to {
		return nil
	}
	n := g.nodes[to]
	if n == nil {
		if g.refused >= maxRefusedPeers {
			g.full = true
			g.forget(g.order.Front().Value.(incarnation))
		}
		n = g.add(to, untraced)
	}
	g.nodes[from].links[to], n.links[from] = true, true
	if n.hop == untraced {
		return g.offer(hop, to)
	}
	return append(g.lower(to, hop+1), g.lower(from, n.hop+1)...)
}

// adopted makes p, which a method returned, traced, one hop from its
// nearest traced peer, and returns the untraced processes that may be
// adopted because of it. A p forgotten or traced meanwhile changes
// nothing.
func (g *followGraph) adopted(p incarnation) []incarnation {
	n := g.nodes[p]
	if n == nil || n.hop != untraced {
		return nil
	}
	best := untraced
	for q := range n.links {
		if hop, ok := g.traced(q); ok && (best == untraced || hop+1 < best) {
			best = hop + 1
		}
	}
	if best == untraced {
		return nil // what revealed it has exited since
	}
	return g.lower(p, best)
}

// lower brings p's hop down to hop, if that is lower, and every process
// nearer to a target through it; it returns the untraced peers now
// within the limit. An untraced p becomes traced.
func (g *followGraph) lower(p incarnation, hop int) []incarnation {
	type step struct {
		p   incarnation
		hop int
	}
	var ready []incarnation
	for todo := []step{{p, hop}}; len(todo) > 0; {
		s := todo[0]
		todo = todo[1:]
		n := g.nodes[s.p]
		if n.hop != untraced && n.hop <= s.hop {
			continue
		}
		g.countTraced(n)
		n.hop = s.hop
		for child := range n.children {
			todo = append(todo, step{child, s.hop})
		}
		for q := range n.links {
			if g.nodes[q].hop == untraced {
				ready = append(ready, g.offer(s.hop, q)...)
			} else {
				todo = append(todo, step{q, s.hop + 1})
			}
		}
	}
	return ready
}

// offer returns p, the untraced peer of a process at hop, if it may be
// adopted.
func (g *followGraph) offer(hop int, p incarnation) []incarnation {
	if !g.within(hop + 1) {
		return nil
	}
	return []incarnation{p}
}

func (g *followGraph) within(hop int) bool {
	return g.limit == 0 || hop <= g.limit
}

// forget drops p, which has exited or cannot be adopted, with the
// untraced peers no other process is linked to. The hops found through
// p stay: its descendants and peers were found at that distance.
func (g *followGraph) forget(p incarnation) {
	n := g.nodes[p]
	if n == nil {
		return
	}
	g.remove(p, n)
	if parent := g.nodes[n.parent]; parent != nil {
		delete(parent.children, p)
	}
	for child := range n.children {
		g.nodes[child].parent = incarnation{}
	}
	for q := range n.links {
		peer := g.nodes[q]
		delete(peer.links, p)
		if peer.hop == untraced && len(peer.links) == 0 {
			g.remove(q, peer)
		}
	}
}
