package cli

import (
	"container/list"
	"math"

	"git.buetow.org/iormesh/internal/target"
	"git.buetow.org/iormesh/internal/types"
)

const (
	// untraced is the hop of a process the graph knows only as a traced
	// one's peer.
	untraced = -1
	// farHop is the hop of a followed process if no way to a target is
	// known, and of those only known to be behind it. It counts as past
	// any hop limit, and a known way lowers it.
	farHop = math.MaxInt
)

// behind is the hop one link further from the targets than hop.
func behind(hop int) int {
	if hop == farHop {
		return farHop
	}
	return hop + 1
}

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
	hop int
	// givesFollowed and givesTarget say which class the fork records of a
	// traced process's children can have: its class in the kernel
	// (decision #48), or both if the session has moved it to target_map
	// since. At hop 0 with givesFollowed alone, the session has made it a
	// target, and the kernel still follows it: the session moves it
	// (decision #52, due), and then it has both. A child whose record says
	// followed was then forked before the move, and is a target too.
	givesFollowed, givesTarget bool
	// bound is the process's own identity for a move (decision #52): its
	// exact start, or until that is known its fork bound, 0 if neither is
	// (a peer taken on, before its activation record). tried says the
	// session has moved it, or tried to.
	bound uint64
	tried bool

	links    map[incarnation]bool
	children map[incarnation]bool
	parent   incarnation
	// place is an untraced node's in followGraph.order, nil if traced.
	place *list.Element
}

func newFollowGraph(limit int) *followGraph {
	return &followGraph{limit: limit, nodes: map[incarnation]*followNode{}, order: list.New()}
}

// gives reports whether p is traced and a fork record of a child of it can
// have class. Any class but followed stands for a target's.
func (g *followGraph) gives(p incarnation, class types.Class) bool {
	n := g.nodes[p]
	if n == nil || n.hop == untraced {
		return false
	}
	if class == types.ClassFollowed {
		return n.givesFollowed
	}
	return n.givesTarget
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

// moved notes that the kernel has p, which ran already, as a target: the
// session put it into target_map (movedTarget), or its target-class
// activation record says so (activatedTarget), whoever wrote the word: the
// session, the fork hook, a raise, or the start. The kernel may have
// followed it before, so fork records of either class may come; for a
// target it never followed, givesFollowed is then too wide, which costs a
// wait for the pid's next record after a refusal of its target word
// (follows, refusalSettled). The refused process has no followed entry
// and makes no record, so if no other process of the pid makes one, the
// wait lasts until over() finds the refused process gone in /proc: until
// then it stays live, as a target, and keeps a PID or port session going
// (task ps4). In a pattern session over() looks at no process, so it
// stays in the live set until the pid's next record.
func (g *followGraph) moved(p incarnation) {
	if n := g.nodes[p]; n != nil {
		n.givesFollowed, n.givesTarget = true, true
	}
}

// setBound notes p's identity for a move: an exact start replaces a fork
// bound (exact), a fork bound fills only a missing one.
func (g *followGraph) setBound(p incarnation, bound uint64, exact bool) {
	if n := g.nodes[p]; n != nil && bound != 0 && (exact || n.bound == 0) {
		n.bound = bound
	}
}

// movable is a process the session moves to target_map, with its bound.
type movable struct {
	p     incarnation
	bound uint64
}

// due returns p and its descendants that the session moves to target_map
// (decision #52): targets in the session (hop 0) that the kernel follows
// (givesFollowed alone), not tried yet, whose bound is known. One whose
// bound is not known yet is due again once its activation record gives it.
func (g *followGraph) due(p incarnation) []movable {
	var out []movable
	seen := map[incarnation]bool{}
	for todo := []incarnation{p}; len(todo) > 0; {
		q := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		n := g.nodes[q]
		if n == nil || seen[q] {
			continue
		}
		seen[q] = true
		if n.hop == 0 && n.givesFollowed && !n.givesTarget && !n.tried && n.bound != 0 {
			out = append(out, movable{q, n.bound})
		}
		for child := range n.children {
			todo = append(todo, child)
		}
	}
	return out
}

// triedMove notes that the session tried to move p; moved says the kernel
// took the word, so fork records of either class may come (moved).
func (g *followGraph) triedMove(p incarnation, moved bool) {
	if n := g.nodes[p]; n != nil {
		n.tried = true
		n.givesTarget = n.givesTarget || moved
	}
}

// target makes p a target, at hop 0, and returns the untraced peers that
// may be adopted because of it. The kernel's class of a p that was traced
// already does not change by that.
func (g *followGraph) target(p incarnation) []incarnation {
	n := g.nodes[p]
	if n == nil {
		n = g.add(p, untraced)
	}
	if n.hop == untraced {
		n.givesTarget = true
	}
	return g.lower(p, 0)
}

// fork makes child traced with class, which the kernel gave it, and
// returns the untraced peers that may be adopted because of it. Any class
// but followed makes it a target. A followed child gets its parent's hop,
// or farHop if the parent is not known. A parent counts as known only if it
// can have given that class (gives). It can be one that the session has
// made a target (followNode.givesFollowed), and then the child is one, too.
// A child that is traced already keeps a lower hop, and a target stays one.
func (g *followGraph) fork(parent, child incarnation, class types.Class) []incarnation {
	known := parent != child && g.gives(parent, class)
	hop, followed := 0, class == types.ClassFollowed
	if followed {
		hop = farHop
		if known {
			hop = g.nodes[parent].hop
		}
	}
	n := g.nodes[child]
	if n == nil {
		n = g.add(child, untraced)
	}
	switch {
	case n.hop == untraced:
		n.givesFollowed, n.givesTarget = followed, !followed
	case !followed && !n.givesTarget:
		// Taken on as a peer before its fork hook, which made it a
		// target before it could fork.
		n.givesFollowed, n.givesTarget = false, true
	}
	if known {
		g.nodes[parent].children[child], n.parent = true, parent
	}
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
	return append(g.lower(to, behind(hop)), g.lower(from, behind(n.hop))...)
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
		if hop, ok := g.traced(q); ok && (best == untraced || behind(hop) < best) {
			best = behind(hop)
		}
	}
	if best == untraced {
		return nil // what revealed it has exited since
	}
	n.givesFollowed = true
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
				todo = append(todo, step{q, behind(s.hop)})
			}
		}
	}
	return ready
}

// offer returns p, the untraced peer of a process at hop, if it may be
// adopted.
func (g *followGraph) offer(hop int, p incarnation) []incarnation {
	if !g.within(behind(hop)) {
		return nil
	}
	return []incarnation{p}
}

func (g *followGraph) within(hop int) bool {
	return g.limit == 0 || hop <= g.limit
}

// forget drops p, which has exited or cannot be adopted, with the
// untraced peers no other process is linked to. The hops found through
// p stay: its descendants and peers were found at that distance. Its
// children become its parent's (decision #52): they still descend from
// it, so a promotion of that parent, or of an ancestor, reaches them
// although p has gone. Without a parent they have none.
func (g *followGraph) forget(p incarnation) {
	n := g.nodes[p]
	if n == nil {
		return
	}
	g.remove(p, n)
	parent := g.nodes[n.parent]
	if parent != nil {
		delete(parent.children, p)
	}
	for child := range n.children {
		c := g.nodes[child]
		c.parent = incarnation{}
		if parent != nil {
			c.parent, parent.children[child] = n.parent, true
		}
	}
	for q := range n.links {
		peer := g.nodes[q]
		delete(peer.links, p)
		if peer.hop == untraced && len(peer.links) == 0 {
			g.remove(q, peer)
		}
	}
}
