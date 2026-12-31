// #103. Count targets, not service edges: one edge may span several ports.
// A display group has no bearing on whether a call was matched.
function unknownPeers(edges, dns, all) {
  const groups = new Map(), unnamed = new Map(), targets = new Map();
  const local = ip => /^(?:127\.|::1$|::ffff:127\.)/i.test(ip);
  const endpoint = (host,port) => (host.includes(':') ? '['+host+']' : host)+':'+(port || '?');
  for (const e of edges) {
    if (!e.external) { continue; }
    for (const t of e.targets) {
      const ip = e.to, port = t.port, loop = local(ip);
      const host = loop ? 'local' : t.hostname || dns.get(ip);
      const key = JSON.stringify([loop ? 'local' : host ? 'host' : 'ip', host || ip, port]);
      if (!groups.has(key)) {
        const g = {key, port, loop, host, ips:new Set(), hosts:new Set(), conns:0, targets:[]};
        groups.set(key,g);
        if (!host) {
          if (!unnamed.has(port)) { unnamed.set(port,[]); }
          unnamed.get(port).push(g);
        }
      }
      const g = groups.get(key);
      g.ips.add(ip); g.conns+=t.conns; g.targets.push(t);
      if (t.host) { g.hosts.add(t.host); }
    }
  }
  if (!all) {
    for (const [port,items] of unnamed) {
      if (items.length < 5) { continue; }
      const key='pool/'+port;
      const pool={key, port, ips:new Set(), conns:0, targets:[], pool:true};
      for (const g of items) {
        groups.delete(g.key);pool.conns+=g.conns;
        for (const ip of g.ips) { pool.ips.add(ip); }
        for (const t of g.targets) { pool.targets.push(t); }
      }
      groups.set(key,pool);
    }
  }
  const ranked=[...groups.values()].sort((a,b)=>b.conns-a.conns || (a.key<b.key?-1:1));
  const total=ranked.reduce((sum,g)=>sum+g.conns,0);
  let covered=0, shown=0, count=0;
  const rest = { key:'rest', rest:true };
  for (const g of ranked) {
    const raw=g.ips.size===1 ? [...g.ips][0] : g.ips.size+' addresses';
    g.label=endpoint(g.host || raw,g.port);
    g.numeric=g.loop ? g.label : endpoint(raw,g.port);
    if (!all && (shown===10 || covered*10>=total*9)) {
      count+=g.pool ? g.ips.size : 1;
      for (const t of g.targets) { targets.set(t,rest); }
    } else {
      shown++;covered+=g.conns;
      for (const t of g.targets) { targets.set(t,g); }
    }
  }
  rest.label = 'other unknown (' + count + (count === 1 ? ' destination)' : ' destinations)');
  rest.caption = 'other unknown (' + count + ' dest.)';
  function caller(t) {
    const ip=t.caller_ip;
    if (!ip) { return {key:'caller',label:'untraced callers',caller:true}; }
    const label=local(ip) ? 'local caller' : dns.get(ip) || ip;
    return {key:'caller/'+JSON.stringify([ip,local(ip) ? t.host : '']), label, numeric:ip, localHost:local(ip) && t.host, caller:true};
  }
  return { targets, caller, covered, total, count, pooled: ranked.some(g => g.pool),
    named: ranked.some(g => g.host && !g.loop) };
}

// Keep the original combined and address routes readable. New routes
// carry a prefix so a pasted link also selects the right grouping.
function appGraph(model) {
  const nodes = new Map(), lines = new Map();
  const rows = model.app_edges || model.applications || [];
  const dns = new Map(Object.entries(model.dns_names || {}));
  function graph(mode) {
    const expanded=mode==='address', split=mode==='busy' || mode==='all';
    const prefix=mode==='busy'?'b':'a';
    const summary=split && unknownPeers(rows,dns,mode==='all');
    const names = new Map(), pairs = new Map();
    function node(label, external, peer) {
      const caller = label === '(untraced)';
      const unknown = mode==='one' && (external || caller);
      const key = peer ? 'detail:'+peer.key : unknown ? '?' : (external ? 'peer:' : 'app:') + label;
      if (!names.has(key)) {
        const n = { name: unknown ? 'unknown' : split ? prefix+names.size : String(nodes.size),
          label: peer ? peer.label : unknown ? 'Unknown' : caller ? 'untraced callers' : label,
          unknown, external: external && expanded, expanded, mode, peer,
          services: new Set(), weight: 0, incoming: 0, outgoing: 0 };
        names.set(key, n);
        nodes.set(n.name, n);
      }
      return names.get(key);
    }
    for (const edge of rows) {
      for (const t of edge.targets) {
        const caller=split && edge.from==='(untraced)' && summary.caller(t);
        const a=node(edge.from,false,caller), b=node(edge.to,!!edge.external,split && summary.targets.get(t));
        a.services.add(edge.source || edge.from);
        b.services.add(model.edges[t.edge].to);
        a.weight+=t.conns; a.outgoing+=t.conns;
        if (a!==b) { b.weight+=t.conns; }
        b.incoming+=t.conns;
        const key=a.name+'/'+b.name;
        if (!pairs.has(key)) {
          const line = { id: split ? prefix+pairs.size : String(lines.size), from:a.name, to:b.name, expanded, mode,
            conns:0, unresolved:0, byRule:0, targets:[], ports:new Set(), identities:[], identified:0 };
          pairs.set(key,line);
          lines.set(line.id,line);
        }
        const line=pairs.get(key);
        line.conns+=t.conns; line.unresolved+=t.unresolved;
        if (caller && t.port) { line.ports.add(t.port); }
        if (t.by_rule) { line.byRule+=t.conns; }
        line.identified += t.identified || 0;
        for (const row of t.identities || []) {
          line.identities.push(row);
          if (caller && (row.user || row.subject) && (!a.callerIdentity || a.callerIdentity.calls < row.calls)) {
            a.callerIdentity = row;
          }
        }
        line.targets.push(t);
      }
    }
    for (const line of pairs.values()) {
      line.state = !line.unresolved ? 'fused' : line.conns === line.unresolved ? 'unresolved' : 'mixed';
    }
    return { names: [...names.values()], edges: [...pairs.values()].sort((a,b)=>b.conns-a.conns), summary };
  }
  const programs = graph('one');
  const addresses = nodes.has('unknown') ? graph('address') : null;
  const peers = addresses ? addresses.names.filter(function (n) { return n.external; }) : [];
  peers.sort(function (a, b) { return b.incoming - a.incoming || a.label.localeCompare(b.label); });
  const views=new Map();
  function view(mode) {
    if (!addresses || mode==='one') {return programs;}
    if (!views.has(mode)) {views.set(mode,graph(mode));}
    return views.get(mode);
  }
  return { nodes, lines, programs, addresses, peers, view };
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
