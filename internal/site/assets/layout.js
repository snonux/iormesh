// The mesh's layout (decision #90): which boxes stand for the services,
// and where they go. Pure functions of what they are given. A large mesh
// is drawn as groups that open, and of what is open only the busiest
// boxes, so a drawing has a bounded number of elements whatever the run.
const layout = (function () {
  const MANY = 40;   // more services than this start grouped
  const LIMIT = 48;  // boxes drawn at first, and added by each "more"
  const WIRES = 150; // lines drawn at most, the busiest
  const TALL = 12;   // rows of a column before it is folded into more

  // family is the group of a name: an address's network, else what
  // stands before the name's first separator, digits aside ("payment"
  // for payment-api and payment-db, "node" for node17:8080).
  function family(name) {
    const v4 = /^(\d+\.\d+\.\d+)\.\d+(:\d+)?(@.*)?$/.exec(name);
    if (v4) { return v4[1] + '.*'; }
    if (name[0] === '[') { return name.slice(0, 10) + '…'; }
    const word = /^[^-._\/:@\s]+/.exec(name);
    return ((word && word[0].replace(/\d+$/, '')) || name) + '*';
  }

  // boxes makes the boxes for names ({name, weight, match}). groupOf
  // gives a name's group or ''; a group of one is no group. An open
  // group is drawn as its members. Past limit, the boxes with matches,
  // what a group was opened for and then the busiest stay, and "rest" stands for the others.
  function boxes(names, groupOf, open, limit, keep) {
    const groups = new Map();
    names.forEach(function (n) {
      const g = groupOf(n.name);
      if (g) { groups.set(g, (groups.get(g) || 0) + 1); }
    });
    const out = [], byGroup = new Map();
    names.forEach(function (n) {
      let g = groupOf(n.name);
      if (g && groups.get(g) < 2) { g = ''; }
      if (!g || open.has(g)) {
        out.push({ key: 's:' + n.name, kind: 'svc', name: n.name, group: g, members: [n.name], weight: n.weight, match: n.match ? 1 : 0 });
        return;
      }
      let b = byGroup.get(g);
      if (!b) {
        b = { key: 'g:' + g, kind: 'group', name: g, group: g, members: [], weight: 0, match: 0 };
        byGroup.set(g, b); out.push(b);
      }
      b.members.push(n.name); b.weight += n.weight; b.match += n.match ? 1 : 0;
    });
    if (out.length <= limit) { return out; }
    const kept = new Set(out.slice().sort(function (a, b) {
      return keep(b) - keep(a) || (b.match > 0) - (a.match > 0) || (b.kind === 'svc' && b.group !== '') - (a.kind === 'svc' && a.group !== '') || b.weight - a.weight;
    }).slice(0, limit));
    const rest = { key: 'rest', kind: 'rest', name: '', group: '', members: [], boxes: 0, weight: 0, match: 0 };
    out.forEach(function (b) {
      if (kept.has(b)) { return; }
      b.members.forEach(function (m) { rest.members.push(m); });
      rest.boxes++; rest.weight += b.weight; rest.match += b.match;
    });
    return out.filter(function (b) { return kept.has(b); }).concat(rest);
  }

  // links joins the edges between two boxes into one. Edges inside a
  // group are no line. Not drawn, but counted in cut, are those past
  // WIRES and, as they would hide the others, those of "rest". all is
  // every line, for the layout.
  function links(bs, edges, visible) {
    const at = new Map(), out = new Map();
    let inner = 0;
    bs.forEach(function (b) { b.members.forEach(function (m) { at.set(m, b); }); });
    edges.forEach(function (e, i) {
      if (visible && !visible.has(i)) { return; }
      const a = at.get(e.from), b = at.get(e.to);
      if (!a || !b) { return; }
      if (a === b && a.kind !== 'svc') { inner++; return; }
      const id = JSON.stringify([a.key, b.key]);
      let l = out.get(id);
      if (!l) { l = { id: id, from: a, to: b, edges: [], conns: 0, state: e.state }; out.set(id, l); }
      l.edges.push(i); l.conns += e.conns || 0;
      if (l.state !== e.state) { l.state = 'mixed'; }
    });
    const all = Array.from(out.values());
    let ls = all.filter(function (l) { return l.from.kind !== 'rest' && l.to.kind !== 'rest'; });
    if (ls.length > WIRES) {
      const kept = new Set(ls.slice().sort(function (a, b) { return b.conns - a.conns; }).slice(0, WIRES));
      ls = ls.filter(function (l) { return kept.has(l); });
    }
    return { links: ls, all: all, cut: all.length - ls.length, inner: inner };
  }

  // Follow incident edges in either direction. A line starts with
  // only its two endpoints and the direct links between them (#96).
  // Recompute reachability when folding, so a second open path keeps
  // a shared branch visible. Edge indices stay those of the model.
  function walk(edges, roots, open, direction) {
    const incident = new Map(), nodes = new Set(roots), visible = new Set(), more = new Set();
    edges.forEach(function (e, i) {
      for (const n of direction === 'in' ? [e.to] : direction === 'out' ? [e.from] : [e.from, e.to]) {
        if (!incident.has(n)) { incident.set(n, []); }
        incident.get(n).push(i);
      }
      if (roots.length === 2 && ((e.from === roots[0] && e.to === roots[1]) ||
          (e.to === roots[0] && e.from === roots[1]))) { visible.add(i); }
    });
    // Set iteration visits newly added neighbours once, even in a cycle.
    for (const n of nodes) {
      if (!open.has(n)) { continue; }
      for (const i of incident.get(n) || []) {
        visible.add(i);
        nodes.add(edges[i].from); nodes.add(edges[i].to);
      }
    }
    for (const n of nodes) {
      if ((incident.get(n) || []).some(function (i) { return !visible.has(i); })) { more.add(n); }
    }
    return { nodes: nodes, visible: visible, more: more };
  }

  // The maximum is local to the drawing. Keep a single quiet line
  // thin, and reserve room for the arrow and its click target (#95).
  function lineWidth(count, peak, crowded) {
    return 1.25 + (crowded ? 3 : 7) * Math.sqrt((count || 0) / Math.max(12, peak));
  }

  // ranks puts each box one column right of the farthest of its
  // clients: the longest path, the line that closes a circle left out.
  function ranks(bs, ls) {
    const next = new Map(), state = new Map(), order = [], back = new Set();
    bs.forEach(function (b) { next.set(b, []); });
    ls.forEach(function (l) { next.get(l.from).push(l); });
    for (const root of bs) {
      if (state.has(root)) { continue; }
      const stack = [[root, 0]];
      state.set(root, 1);
      while (stack.length) {
        const top = stack[stack.length - 1], l = next.get(top[0])[top[1]++];
        if (!l) { state.set(top[0], 2); order.push(top[0]); stack.pop(); continue; }
        if (state.get(l.to) === 1) { back.add(l); } else if (!state.has(l.to)) { state.set(l.to, 1); stack.push([l.to, 0]); }
      }
    }
    const rank = new Map();
    order.reverse().forEach(function (b) {
      const r = rank.get(b) || 0;
      rank.set(b, r);
      next.get(b).forEach(function (l) { if (!back.has(l)) { rank.set(l.to, Math.max(rank.get(l.to) || 0, r + 1)); } });
    });
    return rank;
  }

  // steps puts each box as many columns right as it is calls away from
  // a box nobody calls. A crowded mesh is full of circles, in which the
  // longest path would lead through nearly every box.
  function steps(bs, ls) {
    const next = new Map(), rank = new Map(), called = new Set();
    bs.forEach(function (b) { next.set(b, []); });
    ls.forEach(function (l) { next.get(l.from).push(l.to); if (l.from !== l.to) { called.add(l.to); } });
    const walk = function (roots) {
      let at = roots.filter(function (b) { return !rank.has(b); });
      at.forEach(function (b) { rank.set(b, 0); });
      while (at.length) {
        const then = [];
        at.forEach(function (b) {
          next.get(b).forEach(function (t) { if (!rank.has(t)) { rank.set(t, rank.get(b) + 1); then.push(t); } });
        });
        at = then;
      }
    };
    walk(bs.filter(function (b) { return !called.has(b); }));
    // What only circles lead to starts at its busiest box.
    bs.slice().sort(function (a, b) { return b.weight - a.weight; }).forEach(function (b) { walk([b]); });
    return rank;
  }

  // place gives each box its corner. Columns keep the boxes' order (the
  // sorted model's); a crowded drawing orders a column by where its
  // clients are, for fewer crossings, and folds a tall one.
  function place(bs, ls, apps) {
    const rank = apps || bs.length > MANY ? steps(bs, ls) : ranks(bs, ls);
    let cols = [];
    bs.forEach(function (b) {
      const r = rank.get(b);
      if (b.kind !== 'rest') { (cols[r] = cols[r] || []).push(b); }
    });
    // The rest is no caller of anything: it goes last. Without it a
    // column may have come out empty.
    cols = cols.filter(Boolean);
    const rest = bs.find(function (b) { return b.kind === 'rest'; });
    if (rest) { cols.push([rest]); }
    const pos = new Map(), row = new Map();
    // Centre short columns in a small app drawing. The gaps leave room
    // for a self-call above a node and for arrows within one column.
    const small = apps && bs.length <= 12;
    const rows = small ? Math.max(0, ...cols.map(function (c) { return c.length; })) : 0;
    const gap = small && ls.some(function (l) { return rank.get(l.from) === rank.get(l.to); }) ? 154 : 88;
    const above = small && ls.some(function (l) { return rank.get(l.from) >= rank.get(l.to); }) ? 72 : 0;
    let x = 0;
    cols.forEach(function (col, r) {
      if (r > 0 && bs.length > MANY) { untangle(col, ls, row); }
      const tall = bs.length > MANY ? Math.max(TALL, Math.ceil(Math.sqrt(col.length * 2))) : col.length;
      col.forEach(function (b, i) {
        row.set(b, i % tall);
        pos.set(b.key, { x: x + Math.floor(i / tall) * 220, y: small ? above + (i + (rows - col.length) / 2) * gap : (i % tall) * 60 });
      });
      x += (small ? 330 : 280) + (Math.ceil(col.length / tall) - 1) * 220;
    });
    return pos;
  }

  function untangle(col, ls, row) {
    const sum = new Map(col.map(function (b, i) { return [b, { n: 0, y: 0, i: i }]; }));
    ls.forEach(function (l) {
      const s = sum.get(l.to);
      if (s && row.has(l.from)) { s.n++; s.y += row.get(l.from); }
    });
    const mean = function (s) { return s.n ? s.y / s.n : s.i; };
    col.sort(function (a, b) { return mean(sum.get(a)) - mean(sum.get(b)) || sum.get(a).i - sum.get(b).i; });
  }

  return { walk: walk, lineWidth: lineWidth, MANY: MANY, LIMIT: LIMIT, family: family, boxes: boxes, links: links, place: place };
})();
