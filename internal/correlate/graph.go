package correlate

import (
	"maps"
	"slices"

	"git.buetow.org/iormesh/internal/schema"
)

// graphBuilder accumulates the per-host graph as events are emitted.
// Nodes and edges are keyed by id so repeats collapse; build sorts them.
// A nil *graphBuilder is the graph switched off (Config.NoGraph): every
// method is a no-op on it and build returns an empty graph, so the
// correlator's call sites need no check of their own. The builder is
// write-only for the correlator (nothing it decides reads the graph
// back), so dropping it changes no event.
// Attributes stay minimal on purpose: raw pids or ports in attrs would
// survive normalization and make two runs' graphs differ.
type graphBuilder struct {
	hostID string
	nodes  map[string]schema.Node
	edges  map[[3]string]schema.Edge
	// conns is the state of every connected edge written, by process and
	// conn id: what lets connected skip a repeat (see there). One entry
	// per connected edge, so it grows with the graph and no faster.
	conns map[connEdge]bool
}

func newGraphBuilder(hostID string) *graphBuilder {
	g := &graphBuilder{hostID: hostID, nodes: map[string]schema.Node{},
		edges: map[[3]string]schema.Edge{}, conns: map[connEdge]bool{}}
	host := schema.HostNodeID(hostID)
	g.nodes[host] = schema.Node{Type: schema.NodeHost, ID: host}
	return g
}

// process adds a process node and its runs_on edge.
func (g *graphBuilder) process(pid uint32, inc uint64, comm string) {
	if g == nil {
		return
	}
	id := schema.ProcessNodeID(g.hostID, pid, inc)
	node := schema.Node{Type: schema.NodeProcess, ID: id}
	if comm != "" {
		node.Attrs = map[string]string{"comm": comm}
	}
	g.nodes[id] = node
	g.edge(schema.Edge{Type: schema.EdgeRunsOn, From: id, To: schema.HostNodeID(g.hostID)})
}

// renamed sets a process node's comm attr to the name the process got
// from an exec. The node is the process incarnation, which an exec does
// not change, so there is one node and one comm: the newest, which is
// the program the process runs for the rest of its life (a forked child
// that execs is known by its new program, not by its parent's name) and
// what ps shows. The events keep each moment's comm, so the old name is
// not lost. The node exists: proc() added it.
func (g *graphBuilder) renamed(pid uint32, inc uint64, comm string) {
	if g == nil {
		return
	}
	id := schema.ProcessNodeID(g.hostID, pid, inc)
	node := g.nodes[id]
	node.Attrs = map[string]string{"comm": comm}
	g.nodes[id] = node
}

// incarnation adds the app node and its incarnation edge to one process
// (M2 step 3). The process node itself comes from process().
func (g *graphBuilder) incarnation(app string, pid uint32, inc uint64) {
	if g == nil {
		return
	}
	g.nodes[app] = schema.Node{Type: schema.NodeApp, ID: app}
	g.edge(schema.Edge{Type: schema.EdgeIncarnation, From: app,
		To: schema.ProcessNodeID(g.hostID, pid, inc)})
}

// forked adds the edge from a parent process to the child it forked (M2
// step 6). Both process nodes exist: newTask registered both.
func (g *graphBuilder) forked(parent uint32, parentInc uint64, child uint32, childInc uint64) {
	if g == nil {
		return
	}
	g.edge(schema.Edge{Type: schema.EdgeForked,
		From: schema.ProcessNodeID(g.hostID, parent, parentInc),
		To:   schema.ProcessNodeID(g.hostID, child, childInc)})
}

// signaled adds the edge from a traced sender to the traced process it
// signalled (M2 step 7). Both process nodes exist: proc() registered both.
func (g *graphBuilder) signaled(sender uint32, senderInc uint64, target uint32, targetInc uint64) {
	if g == nil {
		return
	}
	g.edge(schema.Edge{Type: schema.EdgeSignaled,
		From: schema.ProcessNodeID(g.hostID, sender, senderInc),
		To:   schema.ProcessNodeID(g.hostID, target, targetInc)})
}

// opened adds a file node and the process's opened edge. The file id uses
// the path exactly as the open event reports it, so the normalizer's
// bracket pruning finds the node from the event (internal/normalize).
func (g *graphBuilder) opened(pid uint32, inc uint64, path string) {
	if g == nil {
		return
	}
	file := schema.FileNodeID(g.hostID, path)
	g.nodes[file] = schema.Node{Type: schema.NodeFile, ID: file}
	g.edge(schema.Edge{Type: schema.EdgeOpened,
		From: schema.ProcessNodeID(g.hostID, pid, inc), To: file})
}

// connEdge names one connected edge: a process and a conn id.
type connEdge struct {
	pid    uint32
	inc    uint64
	connID string
}

// connected adds a socket node for connID and the process's connected
// edge, fused when both ends were traced on this host. It runs for every
// socket event emitted (emit, queue.go), and nearly all of them repeat a
// pair the graph holds: building the two node ids again to write the
// same node and edge was a third of the correlator's time and four of
// the six allocations of an emitted socket write (task 6v4). So a repeat
// is answered from conns, a lookup without an allocation. The graph is
// the same as with every call written: the socket node depends on connID
// alone, and the edge's only other content is its state, which conns
// holds as last written, so a call is skipped only when it would write
// what is there. Nothing else writes socket nodes or connected edges,
// and the builder is never cleared, so conns cannot go stale.
func (g *graphBuilder) connected(pid uint32, inc uint64, connID string, fused bool) {
	if g == nil {
		return
	}
	k := connEdge{pid, inc, connID}
	if was, ok := g.conns[k]; ok && was == fused {
		return
	}
	g.conns[k] = fused
	g.addConnected(pid, inc, connID, fused)
}

// addConnected writes the socket node and the connected edge, whatever
// the graph holds: connected without its memo.
func (g *graphBuilder) addConnected(pid uint32, inc uint64, connID string, fused bool) {
	sock := schema.SocketNodeID(connID)
	g.nodes[sock] = schema.Node{Type: schema.NodeSocket, ID: sock}
	state := schema.StateUnresolved
	if fused {
		state = schema.StateFused
	}
	g.edge(schema.Edge{Type: schema.EdgeConnected,
		From: schema.ProcessNodeID(g.hostID, pid, inc), To: sock, State: state})
}

func (g *graphBuilder) edge(e schema.Edge) {
	g.edges[[3]string{e.Type, e.From, e.To}] = e
}

// build returns the sorted graph; with the graph off, an empty one (no
// nodes, not even the host's).
func (g *graphBuilder) build() schema.Graph {
	if g == nil {
		return schema.Graph{SchemaVersion: schema.Version}
	}
	gr := schema.Graph{SchemaVersion: schema.Version,
		Nodes: slices.Collect(maps.Values(g.nodes)),
		Edges: slices.Collect(maps.Values(g.edges))}
	gr.Sort()
	return gr
}
