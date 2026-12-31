// Live presentation state uses names, never a build's numeric route IDs.
function createLiveMesh(ui, api) {
  'use strict';
  const { el, add, button, svg, clean, mesh, byApp, appView, apps, model } = ui;
  let hidden = new Set(), pinned = new Set(), aliases = new Map(), classified = new Map();
  let positions = new Map(), metric = 'connections', sample, previous, comparing = false;
  const modes = ['connections', 'throughput', 'HTTP events'];
  const labels = ['Connections', 'Client bytes/s', 'HTTP request events'];
  const key = name => {
    const n = byApp() && apps().nodes.get(name);
    if (n?.peer) {return 'group/'+n.peer.key;}
    return n ? (n.external ? 'peer/' : n.unknown ? 'unknown/' : 'app/') + n.label : 'svc/' + name;
  };
  const display = name => byApp() ? ui.appLabel(name) : ui.peerLabel(name);
  const namesOf = name => byApp() ? Array.from(apps().nodes.get(name)?.services || []) : [name];
  function hostsOf(name) {
    const hosts = new Set(namesOf(name).flatMap(ui.hostsOfService));
    if (byApp()) {
      for (const e of appView().edges) {
        if (e.to === name) {
          for (const t of e.targets) { if (t.host) { hosts.add(ui.hostNames().get(t.host) || t.host); } }
        }
      }
    }
    return Array.from(hosts);
  }

  // A workspace label for one destination must not rename every
  // service at that IP. Preserve whole-IP assignments from address view.
  const targetKey = t => 'target/' + JSON.stringify([t.address, t.port, t.hostname]);
  function projection() {
    const m = model(), rows = [];
    for (const e of m.app_edges || m.applications || []) {
      const from = aliases.get('app/' + e.from) || e.from;
      const name = aliases.get((e.external ? 'peer/' : 'app/') + e.to);
      const groups = new Map();
      for (const t of e.targets) {
        const to = name || (e.external && aliases.get(targetKey(t)));
        if (!groups.has(to)) {
          const row = { source:e.from, from, to:to || e.to, external:e.external && !to, targets:[] };
          groups.set(to, row);
          rows.push(row);
        }
        groups.get(to).targets.push(t);
      }
    }
    return { ...m, app_edges: rows };
  }
  function apply() { sample = null; ui.resetApps(projection()); }

  function choices() {
    return { hidden: [...hidden], pins: [...pinned], positions: [...positions], names: [...aliases],
      peers: [...classified], metric };
  }
  function save() {
    return { ...choices(), tools:ui.panes.tools, by: mesh.by, unknowns:mesh.unknowns, numeric: ui.getNumeric(), filters: { ...ui.filter },
      panes: { filters: ui.panes.filters, only: ui.panes.only } };
  }
  function setChoices(s) {
    const strings = xs => Array.isArray(xs) ? xs.filter(x => typeof x === 'string') : [];
    const pairs = xs => Array.isArray(xs) ? xs.filter(x => Array.isArray(x) && typeof x[0] === 'string') : [];
    hidden = new Set(strings(s.hidden)); pinned = new Set(strings(s.pins));
    positions = new Map(pairs(s.positions).filter(([,p]) => p && [p.x,p.y].every(x => Number.isFinite(x) && x >= 0 && x < 100000)));
    aliases = new Map(pairs(s.names).filter(([,v]) => typeof v === 'string'));
    classified = new Map(pairs(s.peers).filter(([,v]) => v === 'external' || v === 'ignored'));
    metric = modes.includes(s.metric) ? s.metric : modes[0];
    sample = null;
  }
  function restore(s) {
    setChoices(s);
    mesh.by = ['app','address','name','host','off'].includes(s.by) ? s.by : 'app';
    mesh.unknowns=['one','all'].includes(s.unknowns)?s.unknowns:'busy';
    ui.setNumeric(!!s.numeric);
    for (const k in ui.filter) {
      ui.fields[k].value = typeof s.filters?.[k] === 'string' ? s.filters[k] : '';
      ui.filter[k] = ui.fields[k].value;
    }
    ui.panes.tools = s.tools !== false;
    ui.panes.filters = s.panes?.filters !== false;
    ui.panes.only = ['view','detail'].includes(s.panes?.only) ? s.panes.only : '';
    ui.filterChanged(); apply();
  }

  // Aggregated over the displayed trace span. Use the client side once
  // and only if a socket can be assigned to one directed service pair.
  function samples() {
    if (sample) { return sample; }
    const m = model(), byPair = new Map();
    const duration = (Date.parse(m.run?.last) - Date.parse(m.run?.first)) / 1000;
    for (const p of m.processes || []) {
      for (const s of p.sockets || []) {
        if (s.role !== 'client' || !s.service) { continue; }
        const k = JSON.stringify([p.service,s.service]);
        if (!byPair.has(k)) { byPair.set(k, []); }
        byPair.get(k).push({ remote: s.remote, bytes: (s.sent_bytes || 0) + (s.recv_bytes || 0), events: s.requests || 0 });
      }
    }
    sample = { duration, rows: (m.edges || []).map(e => byPair.get(JSON.stringify([e.from,e.to])) || []) };
    return sample;
  }
  function measure(line) {
    if (metric === modes[0]) { return line.conns; }
    const x = samples(), sum = new Set();
    for (const i of line.edges) {
      if (byApp()) {
        for (const t of appView().edges[i].targets) {
          for (const r of x.rows[t.edge] || []) {
            if (r.remote === (t.address || '').split('@')[0]) { sum.add(r); }
          }
        }
      } else { for (const r of x.rows[i] || []) { sum.add(r); } }
    }
    if (!sum.size || (metric === modes[1] && !(x.duration > 0))) { return null; }
    let v = 0;
    for (const r of sum) { v += metric === modes[1] ? r.bytes / x.duration : r.events; }
    return v;
  }
  const pair = e => JSON.stringify([e.from, e.to]);
  function snapshot(m) {
    return { edges: new Map((m.edges || []).map(e => [pair(e),e.conns])),
      services: new Set((m.services || []).map(s => s.name)), events: m.run?.events || 0 };
  }
  function compare(m, explicit) {
    previous = m ? snapshot(m) : null; comparing = !!explicit;
    if (!previous) { return ''; }
    const now = snapshot(model());
    const added = [...now.services].filter(n => !previous.services.has(n));
    const gone = [...previous.services].filter(n => !now.services.has(n));
    const changed = [...now.edges].filter(([k,v]) => previous.edges.get(k) !== v);
    const removed = [...previous.edges.keys()].filter(k => !now.edges.has(k));
    const delta = now.events - previous.events;
    return [added.length + ' new services', gone.length + ' removed', changed.length + ' new or changed links',
      removed.length + ' removed links', (delta > 0 ? '+' : '') + delta + ' events'].join(' · ');
  }
  function changed(e) { return previous && previous.edges.get(pair(e)) !== e.conns; }
  function stable(b) { return ui.groupedBy() + '/' + (b.kind === 'svc' ? key(b.name) : b.key); }
  function prepare(lay) {
    for (const l of lay.links) { l.weight = measure(l); }
    // Reserve pins first. Keep stable slots for surviving nodes across
    // refreshes, and find an unoccupied row for each new box.
    const placed = [];
    const boxes = lay.boxes.slice().sort((a,b) => rank(b) - rank(a));
    function rank(b) { return pinned.has(key(b.name)) ? 2 : positions.has(stable(b)) ? 1 : 0; }
    for (const b of boxes) {
      const k = stable(b), pin = pinned.has(key(b.name));
      const remember = !mesh.walk && !mesh.open.size;
      const slot = (pin || remember) && positions.get(k);
      const p = { ...(slot || lay.pos.get(b.key)) };
      while (placed.some(q => Math.abs(q.x-p.x) < 205 && Math.abs(q.y-p.y) < 44)) { p.y += 64; }
      placed.push(p); lay.pos.set(b.key,p);
      if (remember || pin) { positions.set(k,p); }
    }
    if (positions.size > 800) { positions = new Map(boxes.map(b => [stable(b),lay.pos.get(b.key)])); }
  }
  const dots = new Map();
  function paintDots() {
    const s = api.state();
    for (const [g,row] of dots) {
      if (!g.isConnected) { dots.delete(g); continue; }
      const states = (s.States || []).filter(t => row.hosts.includes(t.Entry));
      const deploying = (s.Activity || []).some(j => j.State === 'running' && j.Action === 'deploy' && row.hosts.includes(j.Target));
      const status = api.past() ? 'snapshot' : deploying ? 'deploying' : states.some(t => t.Failed) ? 'error'
        : states.some(t => t.State === 'running') ? 'running' : states.length ? 'inactive' : 'unchecked';
      row.dot.setAttribute('class','tracer-dot ' + status);
      row.title.textContent = clean(status + (row.hosts.length ? ' · ' + row.hosts.join(', ') : ''));
    }
  }
  function node(g,b,p) {
    if (b.kind !== 'svc') { return; }
    const name = b.name;
    const dot = svg('circle',{cx:p.x+187,cy:p.y+25,r:5}), title = svg('title',{});
    dot.appendChild(title); g.appendChild(dot);
    dots.set(g,{ dot, title, hosts: hostsOf(name) });
    if (previous && namesOf(name).some(n => !previous.services.has(n))) { g.classList.add('new-service'); }
    if (pinned.has(key(name))) { g.classList.add('pinned'); }
    g.addEventListener('contextmenu', function (ev) { ev.preventDefault(); menu(name); });
    g.addEventListener('keydown', function (ev) {
      if (ev.key === 'ContextMenu' || (ev.shiftKey && ev.key === 'F10')) { ev.preventDefault(); menu(name); }
    });
    if (!node.due) { node.due = requestAnimationFrame(() => { node.due = 0; paintDots(); }); }
  }
  function wire(g,l) {
    const raw = l.edges.flatMap(i => byApp() ? appView().edges[i].targets.map(t => model().edges[t.edge]) : [model().edges[i]]).filter(Boolean);
    const recent = raw.some(e => Date.now()-Date.parse(e.last) < 60000 && Date.now() >= Date.parse(e.last));
    if (!api.past() && recent) {
      g.classList.add('recent');
      const until = Math.max(...raw.map(e=>Date.parse(e.last)).filter(t=>t<=Date.now()))+60000;
      setTimeout(()=>{g.classList.remove('recent');if (!g.classList.contains('changed')) {g.classList.add('quiet');}},Math.max(0,until-Date.now()));
    }
    if (!recent && !raw.some(changed)) { g.classList.add('quiet'); }
    if (raw.some(changed)) { g.classList.add('changed'); }
    const t = l.weight == null ? 'unavailable' : Number(l.weight.toFixed(2)).toLocaleString();
    if (metric !== modes[0]) {
      g.querySelector('title').textContent += ' · ' + labels[modes.indexOf(metric)] + ' ' + t;
      const label = g.querySelector('.volume');
      if (label) { label.textContent = l.weight == null ? '—' : t; }
    }
  }
  function cycle() { metric = modes[(modes.indexOf(metric)+1)%modes.length]; ui.render(); }
  function legend() {
    const extra = metric === modes[0] ? '' : ' · client socket sample over trace span, — unavailable';
    return 'Width by ' + labels[modes.indexOf(metric)] + extra + (previous ? ' · blue = changed' : '');
  }

  function actionList(name) {
    const k = key(name), app = byApp(), n = app && apps().nodes.get(name);
    const selection = app ? ['app',name] : ['svc',ui.serviceIndex(name)];
    const hosts = hostsOf(name);
    const go = () => { location.hash = ui.route(['mesh',...selection]); };
    const list = [['Inspect details',go],['Direct connections',()=>ui.startWalk([name],selection,'both')],
      ['Incoming only',()=>ui.startWalk([name],selection,'in')],['Outgoing only',()=>ui.startWalk([name],selection,'out')]];
    if (mesh.walk) { list.push([mesh.walk.open.has(name) ? 'Collapse branch' : 'Expand branch',()=>ui.branch(name)]); }
    list.push(['Discover observed peers',()=>peers(name)]);
    if (!api.past()) {
      const registrations = (api.state().Hosts || []).filter(h => hosts.includes(h.Target));
      for (const h of registrations) {
        const label = h.Target + ' · ' + h.Project;
        list.push(['Manage ' + label,()=>api.host(h.Target,h.Project)]);
        if (!h.Pod) { list.push(['Collect from ' + label,()=>api.collect(h)]); }
        if (api.state().Terminal) { list.push(['Open ' + label + ' in TUI',()=>api.focus(h,true)]); }
      }
      if (!registrations.length) { list.push(['Manage registered hosts',()=>api.host()]); }
    }
    list.push(['Show command output',()=>api.activity(true)]);
    if (!n?.unknown && !(n?.peer && (n.peer.caller || n.peer.rest || n.peer.pool || n.peer.loop))) {
      list.push([app ? 'Rename or assign application' : 'Assign application',async function () {
        const label = await api.ask('Application name in this workspace. Use an existing name to group services.','Assign',display(name));
        if (!label || label.length>120) { return; }
        const ids = n?.peer ? new Set(n.peer.targets.map(targetKey)) : new Set([app ? k : 'app/' + name]);
        const m = model();
        if (!app) {
          for (const e of m.app_edges || m.applications || []) {
            if (e.targets.some(t=>m.edges[t.edge]?.to===name)) {
              ids.add((e.external ? 'peer/' : 'app/')+e.to);
            }
          }
        }
        for (const [id,old] of aliases) {if (old===display(name)) {ids.add(id);}}
        for (const id of ids) {aliases.set(id,label);}
        mesh.by='app'; apply();
      }]);
    }
    list.push([pinned.has(k) ? 'Unpin from canvas' : 'Pin to canvas',function () {
      if (!pinned.delete(k)) { pinned.add(k); }
      ui.render();
    }],['Hide from view',function () { hidden.add(k); mesh.walk=null; ui.redrawMesh([]); }]);
    return list;
  }
  function menu(name) {
    if (name === undefined) { api.message('Select an app or service first.'); return; }
    api.choices(display(name),actionList(name),true);
  }
  function collectPeers(name) {
    const rows = new Map(), selected = name === undefined ? null : new Set(namesOf(name));
    const node = byApp() && apps().nodes.get(name);
    const targets = node?.peer && new Set(appView().edges
      .filter(e => e.to === name || e.from === name).flatMap(e => e.targets));
    for (const e of model().app_edges || model().applications || []) {
      for (const t of e.targets) {
        const edge = model().edges[t.edge];
        if (!t.address) { continue; }
        if (targets ? !targets.has(t) : node?.unknown ? !e.external :
          selected && !selected.has(e.from) && !selected.has(edge.to)) { continue; }
        if (!rows.has(t.address)) {
          const ip = t.address.split('@')[0].replace(/:\d+$/,'').replace(/^\[|\]$/g,'');
          rows.set(t.address,{ ip, addr:t.address, dns:ui.names().get(ip), hosts:new Set(), from:new Set(), conns:0, missing:0 });
        }
        const r = rows.get(t.address);
        r.conns += t.conns; r.missing += t.unresolved; r.from.add(e.from);
        if (t.host) { r.hosts.add(ui.hostNames().get(t.host) || t.host); }
      }
    }
    return [...rows.values()].sort((a,b)=>b.conns-a.conns);
  }
  function peers(name) {
    const body = api.open('Observed peers' + (name === undefined ? '' : ' · ' + display(name)));
    const input=el('input'), list=el('div','peer-list'), ignored=el('input');
    input.placeholder='Filter by address, name, caller or port'; input.setAttribute('aria-label',input.placeholder);
    ignored.type='checkbox';
    add(body,[el('p','muted','Observed destinations only · names from DNS are hints. Choose a row to inspect or classify it.'),
      input,el('label','inline',[ignored,' Include ignored']),list]);
    const rows=collectPeers(name);
    let count=40;
    function draw() {
      list.replaceChildren();
      const shown=rows.filter(r => (ignored.checked || classified.get(r.addr)!=='ignored') &&
        [r.addr,r.dns,...r.hosts,...r.from].join(' ').toLowerCase().includes(input.value.toLowerCase()));
      if (!shown.length) { add(list,el('p','empty','No matching destinations in this build.')); }
      for (const r of shown.slice(0,count)) {
        const found=(api.state().Hosts||[]).filter(h => r.hosts.has(h.Target) || h.Target===r.ip);
        const h=found[0], status=h && (api.state().States||[]).find(s=>s.Entry===h.Target && s.Project===h.Project);
        const badge=classified.get(r.addr) || (h ? h.Target+' · '+(status?.State || 'registered') : 'unidentified');
        const b=button(r.dns || r.addr,()=>inspect(r,found));
        add(b,[el('span','peer-count',r.conns+' connections'),el('small','muted',(r.dns ? r.addr+' · ' : '') + [...r.from].join(', ')),el('small','',badge)]);
        add(list,b);
      }
      if (shown.length>count) { add(list,button('Show more',()=>{count+=40;draw();})); }
    }
    function inspect(r,found) {
      const panel=api.open(r.dns || r.addr);
      const back=button('← Observed peers',()=>peers(name));
      back.dataset.viBack='1';
      add(panel,[el('p','',r.addr+' · '+r.conns+' connections · '+r.missing+' unresolved'),
        el('p','muted','From '+[...r.from].join(', ')),back]);
      viFocus(back);
      for (const h of found) {
        if (!api.past()) { add(panel,button('Manage '+h.Target+' · '+h.Project,()=>{api.close();api.host(h.Target,h.Project);})); }
      }
      if (!api.past() && !r.addr.includes('@') && !/^(127\.|::1$|169\.254\.|fe80:)/i.test(r.ip)) {
        if (api.state().DNS) { add(panel,button('Retry DNS',()=>api.run({Action:'dns',Target:r.addr,Revision:ui.revision()}))); }
        add(panel,button('Name service in database',async function () {
          const label=await api.ask('Add a persistent naming rule for '+r.addr+' across projects. Enter the service name.','Review','');
          if (label && await api.ask('Name '+r.addr+' “'+label+'” in the shared service database and rebuild?','Save rule')) {
            api.run({Action:'name',Target:r.addr,Revision:ui.revision(),Label:label});
          }
        }));
      }
      add(panel,el('h3','','In this workspace'));
      for (const [label,value] of [['Mark external','external'],['Ignore peer','ignored'],['Clear classification','']]) {
        add(panel,button(label,()=>{if (value) { classified.set(r.addr,value); } else { classified.delete(r.addr); } peers(name);}));
      }
      add(panel,button('Assign application',async function () {
        const value=await api.ask('Group this peer IP under an application in this workspace','Assign','');
        if (value) { aliases.set('peer/'+r.ip,value); api.close(); mesh.by='app';apply(); }
      }));
    }
    input.oninput=draw;ignored.onchange=draw;draw();viFocus(list.querySelector('button') || input);
  }

  function tools(roots) {
    const b = button('Node actions',()=>menu(roots[0]),'X');
    b.disabled=roots.length!==1;
    b.title='Select a node or right-click it for actions';
    const out=[b,button('Discover peers',()=>peers(),'E'),button('Width · '+labels[modes.indexOf(metric)],cycle,'M')];
    if (hidden.size) { out.push(button('Restore hidden ('+hidden.size+')',()=>{hidden.clear();ui.render();},'u')); }
    if (mesh.walk?.direction && mesh.walk.direction!=='both') { out.push(el('span','muted',mesh.walk.direction==='in'?'Incoming only':'Outgoing only')); }
    return out;
  }
  return { tools, prepare, node, wire, legend, peers:()=>peers(), cycle, menu, actionList, save, restore, apply,
    choices, restoreChoices: s => { setChoices(s); ui.project(projection()); },
    compare, paintDots, visible:n=>!hidden.has(key(n)), pinned:n=>pinned.has(key(n)),
    comparing:()=>comparing, reset:()=>{positions.clear();ui.render();} };
}
