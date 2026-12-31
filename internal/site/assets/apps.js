// Only the address view separates unknown callers and destinations.
// Both views have stable routes independent of labels (#93).
function appGraph(model) {
  const nodes = new Map(), lines = new Map();
  function graph(expanded) {
    const names = new Map(), pairs = new Map();
    function node(label, external) {
      const caller = label === '(untraced)';
      const unknown = !expanded && (external || caller);
      const key = unknown ? '?' : (external ? 'peer:' : 'app:') + label;
      if (!names.has(key)) {
        const n = { name: unknown ? 'unknown' : String(nodes.size),
          label: unknown ? 'Unknown' : caller ? 'untraced callers' : label,
          unknown: unknown, external: external && expanded, expanded: expanded,
          services: new Set(), weight: 0, incoming: 0, outgoing: 0 };
        names.set(key, n);
        nodes.set(n.name, n);
      }
      return names.get(key);
    }
    for (const edge of model.app_edges || model.applications || []) {
      const a = node(edge.from, false), b = node(edge.to, !!edge.external);
      a.services.add(edge.source || edge.from);
      a.weight += edge.conns; a.outgoing += edge.conns;
      if (a !== b) { b.weight += edge.conns; }
      b.incoming += edge.conns;
      const key = a.name + '/' + b.name;
      if (!pairs.has(key)) {
        const line = { id: String(lines.size), from: a.name, to: b.name, expanded: expanded,
          conns: 0, unresolved: 0, byRule: 0, targets: [] };
        pairs.set(key, line);
        lines.set(line.id, line);
      }
      const line = pairs.get(key);
      line.conns += edge.conns; line.unresolved += edge.unresolved;
      for (const t of edge.targets) {
        b.services.add(model.edges[t.edge].to);
        if (t.by_rule) { line.byRule += t.conns; }
        line.targets.push(t);
      }
      line.state = !line.unresolved ? 'fused' : line.conns === line.unresolved ? 'unresolved' : 'mixed';
    }
    return { names: Array.from(names.values()),
      edges: Array.from(pairs.values()).sort(function (a, b) { return b.conns - a.conns; }) };
  }
  const programs = graph(false);
  const addresses = nodes.has('unknown') ? graph(true) : null;
  const peers = addresses ? addresses.names.filter(function (n) { return n.external; }) : [];
  peers.sort(function (a, b) { return b.incoming - a.incoming || a.label.localeCompare(b.label); });
  return { nodes: nodes, lines: lines, programs: programs, addresses: addresses, peers: peers };
}

// Group only the selection. For a node these are all its incoming
// lines, for a line just that one (possibly a folded set of peers).
function appPorts(edges) {
  const ports = new Map();
  for (const e of edges) {
    for (const t of e.targets) {
      if (!ports.has(t.port)) {
        ports.set(t.port, { number: t.port, conns: 0, unresolved: 0, callers: new Map(), targets: [], reasons: new Set() });
      }
      const p = ports.get(t.port);
      p.conns += t.conns; p.unresolved += t.unresolved;
      p.callers.set(e.from, (p.callers.get(e.from) || 0) + t.conns);
      p.targets.push(t);
      if (t.by_rule) { p.reasons.add('destination named by rule'); }
      if (t.why) { p.reasons.add(t.why); }
    }
  }
  return Array.from(ports.values()).sort(function (a, b) { return a.number - b.number; });
}
