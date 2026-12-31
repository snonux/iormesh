// iormesh explorer (internal/site; docs/visualization.md "The local
// site"). Hand-written, no dependencies, one script with store.js and
// layout.js and apps.js, which go before it, inlined into
// index.html and allowed there by its sha256 in the page's CSP.
//
// Every string of the model came from the traced servers and is
// hostile: it reaches the page only through textContent and DOM
// attributes this file chooses (createElement / createElementNS). No
// HTML parsing of data, no string-built markup, no eval, no URL from data
// except "#/…" routes whose parts are encodeURIComponent'd. The page
// makes no request: the model is read from the inert JSON block the
// build embedded, and the CSP (default-src 'none') would refuse any
// request anyway.
'use strict';
(function () {
  const SVGNS = 'http://www.w3.org/2000/svg';
  // The insides of its conversations, threads and processes are read
  // when they are asked for (store.js): to test or list many of them,
  // go in slices (bigList, slowList), and leave them alone where the
  // head's fields and counts (n_steps, n_entries, …) will do.
  let M = store.model;
  let revision = typeof liveRevision === 'number' ? liveRevision : null;
  // DNS names are presentation hints. Every key, filter and route can
  // still use the recorded address, even for peers sharing a name.
  let dnsNames = new Map(Object.entries(M.dns_names || {}));
  let dnsLabels = new Map(Object.entries(M.dns_labels || {}));
  let numeric = false;
  function peerLabel(name) { return numeric ? name : dnsLabels.get(name) || name; }
  function peerDetail(name) { return peerLabel(name) === name ? name : peerLabel(name) + ' (' + name + ')'; }
  function edgeLabel(e) { return peerLabel(e.from) + ' → ' + peerLabel(e.to); }
  function dnsButton() {
    return button(numeric ? 'Show DNS names' : 'Show IPs', function () { numeric = !numeric; render(); }, 'D');
  }
  const filter = { authType: '', authOutcome: '', host: '', text: '', from: '', to: '' };
  const fields = {};         // the filter's inputs
  let litNow = new Map();    // what the filter says of the mesh's names (lit)
  const tabs = [['mesh', 'Mesh'], ['convs', 'Conversations'], ['threads', 'Threads'],
    ['procs', 'Processes'], ['health', 'Health'], ['code', 'Code']];

  // ---- data access -------------------------------------------------

  function diagram(path) {
    return revision === null ? path : revision + '/' + path;
  }

  function arr(x) { return Array.isArray(x) ? x : []; }

  // clean makes invisible or reordering characters visible, as the
  // text views' termsafe does: a control or bidi character in a trace
  // string must not hide or reorder what the page shows.
  function clean(s) {
    return String(s === undefined || s === null ? '' : s).replace(
      /[\u0000-\u001f\u007f-\u009f\u200b-\u200f\u2028\u2029\u202a-\u202e\u2066-\u2069\ufeff]/g,
      function (c) { return '\\u' + c.charCodeAt(0).toString(16).padStart(4, '0'); });
  }

  function short(s, n) {
    s = clean(s);
    return s.length > n ? s.slice(0, n - 1) + '…' : s;
  }

  function dur(ns) {
    if (!ns) { return '-'; }
    if (ns >= 1e9) { return (ns / 1e9).toFixed(2) + 's'; }
    if (ns >= 1e6) { return (ns / 1e6).toFixed(2) + 'ms'; }
    return (ns / 1e3).toFixed(1) + 'µs';
  }

  // num shortens a count that is large.
  function num(n) {
    n = n || 0;
    return n >= 1e10 ? (n / 1e9).toFixed(0) + 'G' : n >= 1e7 ? (n / 1e6).toFixed(0) + 'M' : n >= 1e4 ? (n / 1e3).toFixed(0) + 'k' : String(n);
  }

  // ---- DOM helpers -------------------------------------------------

  // el makes an element with a fixed class and text content; kids are
  // nodes or strings (strings become text nodes, never markup).
  function el(tag, cls, kids) {
    const n = document.createElement(tag);
    if (cls) { n.className = cls; }
    add(n, kids);
    return n;
  }

  function add(n, kids) {
    if (kids === undefined || kids === null) { return n; }
    if (!Array.isArray(kids)) { kids = [kids]; }
    for (const k of kids) {
      if (k === undefined || k === null) { continue; }
      n.appendChild(typeof k === 'object' ? k : document.createTextNode(clean(k)));
    }
    return n;
  }

  // link is an in-page route: its parts are encoded, so a hostile ID
  // cannot leave the "#/" namespace.
  function link(parts, text) {
    const a = el('a', '', text);
    a.href = route(parts);
    return a;
  }

  function route(parts) { return '#/' + parts.map(function (p) { return encodeURIComponent(String(p)); }).join('/'); }

  function svg(tag, attrs, cls) {
    const n = document.createElementNS(SVGNS, tag);
    for (const k in attrs) { n.setAttribute(k, String(attrs[k])); }
    if (cls) { n.setAttribute('class', cls); }
    return n;
  }

  function stext(x, y, s, anchor, cls) {
    const t = svg('text', { x: x, y: y, 'text-anchor': anchor || 'start' }, cls);
    t.textContent = clean(s);
    return t;
  }

  function table(head, rows) {
    if (rows.length === 0) { return el('p', 'empty', 'none'); }
    const t = el('table');
    t.appendChild(el('tr', '', head.map(function (h) { return el('th', '', h); })));
    grow(t, rows.length, 100, function (i) {
      return el('tr', rows[i].sel ? 'sel' : '', rows[i].cells.map(function (c) { return el('td', '', c); }));
    }, function (b) {
      const td = el('td', '', b);
      td.colSpan = head.length;
      return el('tr', 'grow', td);
    });
    return t;
  }

  function more(n, what) { return n > 0 ? el('p', 'more', 'truncated: ' + n + ' more ' + what) : null; }

  // partial says the processes list is partial when the rollup hit its
  // tracking cap (the model's untracked, task 2i4), as `show processes`
  // does (viewmodel.PartialLine); nothing for a complete rollup.
  function partial(n) {
    return n > 0 ? el('p', 'warn', 'partial: ' + n + ' events past the rollup’s tracking cap are not in it') : null;
  }

  function kv(pairs) {
    return el('table', 'kv', pairs.filter(function (p) { return p[1] !== undefined && p[1] !== ''; })
      .map(function (p) { return el('tr', '', [el('td', '', p[0]), el('td', '', p[1])]); }));
  }

  // stateTag is an edge's state as a coloured tag; a state this file
  // does not know keeps its text and gets no colour.
  function stateTag(state) {
    return el('span', 'tag' + (['fused', 'unresolved', 'mixed'].indexOf(state) >= 0 ? ' ' + state : ''), state);
  }

  // tile is one of the health screen's numbers: what the run did not
  // see, so anything but 0 is marked.
  function tile(label, n) {
    const b = el('b', '', String(n || 0));
    countUp(b, n);
    return el('div', 'tile ' + (n ? 'bad' : 'ok'), [b, label]);
  }

  // ---- filter ------------------------------------------------------

  // hit says whether any of strs contains the filter text (case-blind).
  function hit(strs) {
    if (!filter.text) { return true; }
    const q = filter.text.toLowerCase();
    return strs.some(function (s) { return String(s || '').toLowerCase().indexOf(q) >= 0; });
  }

  // inTime compares a model instant with the from/to filter: a full
  // RFC 3339 value compares as a string (all UTC), a bare HH:MM[:SS]
  // against the instant's time of day.
  function inTime(t) {
    if (!t) { return !filter.from && !filter.to; }
    // The model leaves out a fraction's last zeros: put back, instants
    // compare as strings to the last digit given.
    const dot = t.indexOf('.'), full = (dot < 0 ? t.slice(0, -1) + '.' : t.slice(0, -1)).padEnd(29, '0');
    const pick = function (f) { return f.length <= 12 ? full.slice(11, 11 + f.length) : full.slice(0, f.length); };
    const from = filter.from.replace(/Z$/, ''), to = filter.to.replace(/Z$/, '');
    return !(from && pick(from) < from) && !(to && pick(to) >= to);
  }

  // hostsOfService are the host directories of a service's processes,
  // each once however many run there, looked up once for all.
  const serviceHosts = new Map();
  function indexProcesses() {
    serviceHosts.clear();
    arr(M.processes).forEach(function (p) {
      for (const n of new Set([p.service].concat(arr(p.serves)))) {
        if (!serviceHosts.has(n)) { serviceHosts.set(n, new Set()); }
        serviceHosts.get(n).add(p.host);
      }
    });
  }
  indexProcesses();
  function hostsOfService(name) { return Array.from(serviceHosts.get(name) || []); }

  // serviceShown filters a mesh service. Under a host filter it is
  // shown when a process of it runs in that host directory, or one of
  // its endpoints is on that host (endpointOn).
  function serviceShown(s) {
    if (filter.host && hostsOfService(s.name).indexOf(filter.host) < 0 &&
      !arr(s.endpoints).some(endpointOn)) { return false; }
    return hit([s.name].concat(arr(s.endpoints), arr(s.endpoints).map(peerLabel), arr(s.top_paths).map(function (p) { return p.method + ' ' + p.path; })));
  }

  // endpointOn says whether endpoint label e — host:port, ip:port or
  // [ip6]:port, plus @<host id> for a loopback or link-local address
  // scoped to the traced host it was seen on (servicedb
  // Endpoint.Label) — is on the filter's host. A scoped endpoint is
  // that host's by its scope alone: the host id (/etc/machine-id, a
  // pod's own id), matched against the host id of the directory's
  // sessions. Any other is by its whole address equal to the directory
  // or one of its sessions' FQDNs, never by a prefix (h1 is not h10,
  // and the directory is no FQDN: task mj4). Two directories sharing
  // an FQDN both own an unscoped endpoint naming it: the label cannot
  // tell them apart.
  function endpointOn(e) {
    e = String(e || '');
    const at = e.lastIndexOf('@');
    if (at >= 0) {
      const id = e.slice(at + 1);
      return hostSessions().some(function (s) { return !!s.host_id && s.host_id === id; });
    }
    const colon = e.lastIndexOf(':');
    return colon > 0 && hostMatch(e.slice(0, colon).replace(/^\[(.*)\]$/, '$1'));
  }

  // hostMatch says whether name — a step's, lifeline's or thread's
  // host (a session's FQDN), or an endpoint's — is the filter's host.
  // The dropdown lists the store's host directories (run.hosts), which
  // are not the FQDNs, so the sessions link the two (task 4i4); the
  // directory itself still matches, for a session that named no FQDN.
  function hostMatch(name) {
    if (name === filter.host) { return true; }
    return hostSessions().some(function (s) { return !!s.fqdn && s.fqdn === name; });
  }

  // hostSessions are the sessions recorded in the filter's host
  // directory.
  function hostSessions() {
    if (hostNow.host !== filter.host) {
      hostNow = { host: filter.host, sessions: arr((M.health || {}).sessions).filter(function (s) { return s.host === filter.host; }) };
    }
    return hostNow.sessions;
  }
  let hostNow = { host: null, sessions: [] };

  // refOnHost says whether ref — a raw event's
  // <project>/<host dir>/<fqdn>-<session>/<seq> (federate sessionKey) —
  // was recorded in the filter's host directory: the exact directory,
  // so two directories sharing one FQDN keep apart (task mj4).
  function refOnHost(ref) {
    ref = String(ref || '');
    return hostSessions().some(function (s) { return ref.indexOf(s.project + '/' + filter.host + '/') === 0; });
  }

  // onHost says whether a step or thread — its refs, and its hosts,
  // which are sessions' FQDNs — is the filter host's: by its refs when
  // it has any, else by a host that hostMatch links to the directory
  // (an FQDN two directories share then matches both).
  function onHost(refs, hosts) {
    const rs = refs.filter(Boolean);
    return rs.length ? rs.some(refOnHost) : hosts.some(hostMatch);
  }

  function convShown(c) {
    if (!inTime(c.start)) { return false; }
    if (filter.host && !arr(c.steps).some(function (s) { return onHost([s.ref], [s.host, hostOfLane(c, s.lane)]); })) {
      return false;
    }
    return hit([c.id, c.entry, c.label].concat(arr(c.services))) || arr(c.steps).some(function (s) { return hit([stepWords(s)]); });
  }

  function hostOfLane(c, i) { const l = arr(c.lifelines)[i]; return l ? l.host : ''; }

  function stepWords(s) {
    return [s.label, s.service, s.to, s.thread, s.host, s.ref].concat(arr(s.stack)).join(' ');
  }

  // ownActs are the thread story acts whose entry carries the thread's
  // own ref; a receive or response entry carries the step's, which is
  // the peer's (viewmodel storyBook.mark), so it never places the
  // thread on a host.
  const ownActs = ['send', 'reply', 'file'];

  function storyShown(t) {
    if (filter.host) {
      const own = arr(t.entries).filter(function (e) { return ownActs.indexOf(e.act) >= 0; });
      if (!onHost(own.map(function (e) { return e.ref; }), [t.host])) { return false; }
    }
    return hit([t.service, t.thread, t.host, String(t.pid), String(t.tid)]) ||
      arr(t.entries).some(function (e) { return hit([e.label + ' ' + e.peer]); });
  }

  function procShown(p) {
    if (filter.host && p.host !== filter.host) { return false; }
    return hit([p.host, p.fqdn, String(p.pid), p.comm, p.app, p.service, p.container, p.container_id].concat(arr(p.serves))) ||
      hit(arr(p.threads).map(function (t) { return t.name; })) || hit(arr(p.files).map(function (f) { return f.path; }));
  }

  // filterChanged forgets what the last filter said.
  function filterChanged() { litNow = new Map(); rowAt = {}; }

  // buildFilters makes the filter bar. The host dropdown lists the
  // store's host directories (run.hosts); refOnHost matches one to the
  // conversations' and threads' refs, hostMatch to its sessions' FQDNs
  // for what has no ref and for the mesh's endpoints.
  let typing = 0;
  function buildFilters() {
    const box = document.getElementById('filters');
    const host = el('select');
    host.appendChild(option('', 'all hosts'));
    for (const h of arr(M.run && M.run.hosts)) { host.appendChild(option(h, h)); }
    const text = input('service, thread, pid, path, method, frame', 42);
    const from = input('from (HH:MM:SS or RFC 3339)', 28);
    const to = input('to', 12);
    const bind = function (n, key) {
      fields[key] = n;
      n.addEventListener('input', function () {
        trailBack.field(n);
        filter[key] = n.value.trim(); filterChanged();
        // Not at every letter: a large mesh takes a while to draw.
        clearTimeout(typing); typing = setTimeout(render, names.length > layout.MANY ? 150 : 30);
      });
    };
    const scheme = el('select'), outcome = el('select');
    bind(scheme, 'authType'); bind(outcome, 'authOutcome');
    bind(host, 'host'); bind(text, 'text'); bind(from, 'from'); bind(to, 'to');
    // A host picked from the open list gives the keys back to the page;
    // one stepped to with the arrows keeps the focus to step on.
    let picked = false;
    host.addEventListener('pointerdown', function () { picked = true; });
    host.addEventListener('keydown', function () { picked = false; });
    host.addEventListener('focus', function () { picked = picked || byKey; });
    host.addEventListener('change', function () {
      if (filter.host !== host.value) { trailBack.field(host); }
      filter.host = host.value; filterChanged(); render();
      if (picked) { host.blur(); }
    });
    const field = function (n, key, name) {
      n.setAttribute('aria-label', name);
      return el('span', 'field', [cap(key), bindKey(n, key)]);
    };
    add(box, [el('span', 'muted', 'filter'), field(host, 'o', 'host'), field(text, '/', 'text'),
      field(from, 'f', 'from'), field(to, 't', 'to'), field(scheme, '(', 'identity scheme'),
      field(outcome, ')', 'identity outcome')]);
    refreshIdentityFilters();
  }

  function option(v, label) { const o = el('option', '', label); o.value = v; return o; }

  function input(ph, size) { const i = el('input'); i.placeholder = ph; i.size = size; return i; }

  // ---- pane controls (#95) -----------------------------------------

  // Hold on to both DOM trees so collapsing a pane preserves selection,
  // scroll position and filters. Never leave a screen with no content.
  const panes = { only: '', filters: !matchMedia('(max-width: 800px)').matches, saved: null, controls: {}, tools: !matchMedia('(max-width: 600px)').matches };
  function updatePanes() {
    const view = document.getElementById('view'), detail = document.getElementById('detail');
    const both = !!(view.firstChild && detail.firstChild);
    if (!both && panes.only === 'detail') { panes.only = ''; }
    for (const id of ['view', 'detail', 'filters']) {
      const control = panes.controls[id], panel = document.getElementById(id);
      control.hidden = id !== 'filters' && !both;
      panel.hidden = id === 'filters' ? !panes.filters : both && !!panes.only && panes.only !== id;
      control.setAttribute('aria-expanded', String(!panel.hidden));
      const name = id === 'detail' ? 'details' : id;
      const arrow = { filters: ['↑', '↓'], view: ['←', '→'], detail: ['→', '←'] }[id];
      control.title = (panel.hidden ? 'Show ' : 'Hide ') + name;
      control.firstChild.textContent = arrow[Number(panel.hidden)] + ' ' + control.title;
      control.setAttribute('aria-label', control.title);
    }
    panes.controls.filters.classList.toggle('active', Object.values(filter).some(Boolean));
    const full = !!panes.saved;
    document.body.classList.toggle('full', full);
    if (typeof startLive === 'function') { document.body.dispatchEvent(new Event('panechange')); }
    panes.full.setAttribute('aria-pressed', String(full));
    panes.full.firstChild.textContent = full ? '↙ Exit full screen' : '⛶ Full screen';
  }

  function togglePane(id) {
    if (id === 'filters') { panes.filters = !panes.filters; }
    else if (document.getElementById(id).hidden) { panes.only = ''; }
    else { panes.only = id === 'view' ? 'detail' : 'view'; }
    updatePanes();
    if (panes.only === 'detail' && id === 'view') { enterDetail(); }
    if (lister) { lister.draw(); }
    keyBar();
  }

  function restorePanes() {
    if (!panes.saved) { return; }
    panes.filters = panes.saved.filters; panes.only = panes.saved.only; panes.saved = null;
    updatePanes();
  }

  function fullScreen() {
    if (panes.saved) {
      restorePanes();
      if (document.fullscreenElement) { document.exitFullscreen().catch(function () {}); }
      return;
    }
    panes.saved = { filters: panes.filters, only: panes.only };
    panes.filters = false;
    panes.only = panes.only === 'detail' ? 'detail' : 'view';
    updatePanes();
    // In a browser that denies full screen the layout still fills the tab.
    if (document.fullscreenEnabled && !document.fullscreenElement && !patient) {
      document.documentElement.requestFullscreen().catch(function () {});
    }
  }

  function paneControls() {
    const group = el('div', 'panes');
    group.setAttribute('role', 'group'); group.setAttribute('aria-label', 'Layout');
    for (const [id, label, key] of [['filters', 'Filters', 'F'], ['view', 'View', 'V'], ['detail', 'Details', 'd']]) {
      const b = button(label, function () { togglePane(id); }, key);
      b.setAttribute('aria-controls', id);
      panes.controls[id] = b;
      group.appendChild(b);
    }
    panes.full = button('Full screen', fullScreen, 'm');
    group.appendChild(panes.full);
    document.addEventListener('fullscreenchange', function () {
      if (!document.fullscreenElement && panes.saved) { trailBack.back(); }
    });
    return group;
  }

  // ---- pan and zoom ------------------------------------------------

  // lastView is the pan and zoom of the drawing last shown and its key:
  // selecting something in it renders it anew, and must not move it.
  let lastView = { key: '', st: null, pz: null };
  // views keeps the pan and zoom of the drawings seen before, so the
  // way out of one leads back to where it was left.
  const views = new Map();
  // Fit again on a real change of viewport, including the completion
  // of a browser's asynchronous transition to full screen.
  const sizeObserver = new ResizeObserver(function () {
    const v = lastView, root = v.root;
    if (!root || !root.isConnected || !root.clientWidth || !root.clientHeight) { return; }
    if (v.width !== root.clientWidth || v.height !== root.clientHeight) {
      v.width = root.clientWidth; v.height = root.clientHeight;
      v.pz.reset();
    }
  });

  // panZoom makes svg pannable (drag) and zoomable (wheel, buttons);
  // g carries the transform. Clicks after a drag are swallowed, so a
  // pan never selects the node it ended on.
  function panZoom(root, g, start, fit, pin) {
    const st = { x: start.x, y: start.y, k: start.k, drag: null, moved: false };
    const apply = function () {
      g.setAttribute('transform', 'translate(' + st.x + ' ' + st.y + ') scale(' + st.k + ')');
      if (pin) { pin.setAttribute('transform', 'translate(0 ' + Math.max(0, (6 - st.y) / st.k) + ')'); }
    };
    // goal is where the drawing is gliding to, null when it rests.
    let goal = null, frame = 0;
    const rest = function () { cancelAnimationFrame(frame); goal = null; };
    // to glides to x, y at scale k; from anywhere, so a held key flows.
    const to = function (x, y, k) {
      rest();
      if (still()) { st.x = x; st.y = y; st.k = k; apply(); return; }
      goal = { x: x, y: y, k: k };
      const x0 = st.x, y0 = st.y, k0 = st.k, t0 = performance.now();
      const tick = function (t) {
        const p = Math.max(0, Math.min(1, (t - t0) / 220)), e = 1 - Math.pow(1 - p, 3);
        st.x = x0 + (x - x0) * e; st.y = y0 + (y - y0) * e; st.k = k0 + (k - k0) * e;
        apply();
        if (p < 1 && root.isConnected) { frame = requestAnimationFrame(tick); } else { goal = null; }
      };
      frame = requestAnimationFrame(tick);
    };
    const aim = function () { return goal || st; };
    root.addEventListener('wheel', function (ev) {
      ev.preventDefault(); rest();
      zoomAt(st, ev.deltaY < 0 ? 1.15 : 1 / 1.15, ev.offsetX, ev.offsetY); apply();
    }, { passive: false });
    root.addEventListener('pointerdown', function (ev) {
      rest();
      st.drag = { x: ev.clientX, y: ev.clientY, ox: st.x, oy: st.y }; st.moved = false;
    });
    root.addEventListener('pointermove', function (ev) {
      if (!st.drag) { return; }
      const dx = ev.clientX - st.drag.x, dy = ev.clientY - st.drag.y;
      if (Math.abs(dx) + Math.abs(dy) > 4) { st.moved = true; root.classList.add('drag'); }
      st.x = st.drag.ox + dx; st.y = st.drag.oy + dy; apply();
    });
    const end = function () { st.drag = null; root.classList.remove('drag'); };
    root.addEventListener('pointerup', end);
    root.addEventListener('pointerleave', end);
    root.addEventListener('click', function (ev) { if (st.moved) { ev.stopPropagation(); ev.preventDefault(); } }, true);
    apply();
    return {
      zoom: function (f) {
        const v = { x: aim().x, y: aim().y, k: aim().k };
        zoomAt(v, f, root.clientWidth / 2, root.clientHeight / 2); to(v.x, v.y, v.k);
      },
      pan: function (dx, dy) { to(aim().x + dx, aim().y + dy, aim().k); },
      // reveal pans content point x, y to the middle, unless it is in
      // sight: below the pinned heads and off the borders.
      reveal: function (x, y) {
        const v = aim(), sx = v.x + x * v.k, sy = v.y + y * v.k, w = root.clientWidth, h = root.clientHeight;
        const nx = sx < 24 || sx > w - 24 ? w / 2 - x * v.k : v.x;
        const ny = sy < (pin ? 80 : 24) || sy > h - 24 ? h / 2 - y * v.k : v.y;
        if (nx !== v.x || ny !== v.y) { to(nx, ny, v.k); }
      },
      atFit: function () {
        const v = fit();
        return !st.drag && !goal && st.k === v.k && st.x === v.x && st.y === v.y;
      },
      reset: function () { const v = fit(); to(v.x, v.y, v.k); },
      aim,
      place: function (x,y,k) { rest(); Object.assign(st, {x,y,k}); apply(); },
      st: st
    };
  }

  function zoomAt(st, f, cx, cy) {
    const k = Math.min(8, Math.max(0.1, st.k * f));
    st.x = cx - (cx - st.x) * (k / st.k); st.y = cy - (cy - st.y) * (k / st.k); st.k = k;
  }

  // arrowhead is one marker; its colour is the stylesheet's, by id. The
  // size is the drawing's, not the line width's: a busy edge is wide.
  function arrowhead(id) {
    const mk = svg('marker', { id: id, viewBox: '0 0 10 10', refX: 9, refY: 5, markerWidth: 11,
      markerHeight: 11, markerUnits: 'userSpaceOnUse', orient: 'auto-start-reverse' });
    mk.appendChild(svg('path', { d: 'M0,0 L10,5 L0,10 z' }));
    return mk;
  }

  // canvas is an SVG viewport of the given content size with zoom
  // buttons; returns the group to draw into. key names the drawing: the
  // same one keeps its pan and zoom from render to render. A new one
  // starts whole ("fit"), but no smaller than opt.min, then from its
  // top; opt.focus is a y of the content to bring into view, opt.pin a
  // group at its top that stays in sight when the rest scrolls up.
  function canvas(parent, w, h, key, opt) {
    const root = svg('svg', {}, 'canvas');
    root.appendChild(add(svg('defs', {}), ['arrow', 'arrow-warn', 'arrow-route', 'arrow-sel'].map(arrowhead)));
    const g = svg('g', {}); root.appendChild(g);
    const bar = el('div', 'toolbar');
    add(bar, [button('zoom in', function () { pz.zoom(1.25); }, '+'), button('zoom out', function () { pz.zoom(0.8); }, '-'),
      button('fit', function () { pz.reset(); }, '0'),
      el('span', 'muted pan-note', 'Drag to pan · scroll to zoom')].concat(opt.tools || []));
    parent.appendChild(bar); parent.appendChild(root);
    const fit = function (min) {
      const vw = root.clientWidth || 900, vh = root.clientHeight || 600;
      const wide = (vw - 48) / Math.max(w, 1), high = (vh - 48) / Math.max(h, 1);
      const k = Math.max(0.1, Math.min(1.5, wide, Math.max(min || 0, high)));
      return { k: k, x: Math.max(24, (vw - w * k) / 2), y: Math.max(24, Math.min(opt.centre ? vh : 60, (vh - h * k) / 2)) };
    };
    if (lastView.st) { views.set(lastView.key, { st: lastView.st, width: lastView.width, height: lastView.height }); }
    const previous = views.get(key);
    // Selecting a node can add a breadcrumb or another toolbar row.
    // Keep the user's zoom through those changes within a drawing.
    const kept = previous && previous.width === root.clientWidth && (lastView.key === key || previous.height === root.clientHeight);
    const start = kept ? previous.st : fit(opt.min);
    const vh = root.clientHeight || 600;
    if (opt.focus !== undefined && (fresh || !kept)) {
      const y = start.y + opt.focus * start.k;
      if (y < 80 || y > vh - 40) { start.y = vh / 2 - opt.focus * start.k; }
    }
    const pz = panZoom(root, g, start, fit, opt.pin);
    lastView = { key: key, st: pz.st, pz: pz, root: root, width: root.clientWidth, height: root.clientHeight };
    sizeObserver.observe(root);
    return g;
  }

  // button is labelled with its key, if it has one.
  function button(label, fn, key) {
    const b = el('button', '', label);
    b.type = 'button'; b.addEventListener('click', fn);
    return key ? hint(b, key) : b;
  }

  // ---- apps --------------------------------------------------------

  let apps = appGraph(M);
  function byApp() { return ['app', 'address'].includes(groupedBy()); }
  function appView() { return groupedBy() === 'address' ? apps.addresses : apps.view(mesh.unknowns); }
  function appLabel(id) {
    const n = apps.nodes.get(id);
    if (n.peer) {
      const host = n.peer.localHost;
      const label = numeric && n.peer.numeric || n.label;
      return host ? label + ' · ' + (hostNames.get(host) || host) : label;
    }
    return n.external && !numeric ? dnsNames.get(n.label) || n.label : n.label;
  }
  function calledPorts(e) {
    return [...e.ports].sort((a,b)=>a-b).join(', ');
  }
  function pairLabel(e) {
    return appLabel(e.from) + ' → ' + appLabel(e.to) + (e.ports.size ? ' · TCP ' + calledPorts(e) : '');
  }

  function unknowns(mode) {
    mesh.unknowns = mode;
    mesh.walk = null;
    redrawMesh([]);
  }
  function unknownTools(tools, summary) {
    const single = mesh.unknowns === 'one';
    tools.push(button(single ? 'Show busy peers' : 'Combine as Unknown', () => unknowns(single ? 'busy' : 'one'), 's'));
    if (!single && (summary.count || summary.pooled || mesh.unknowns==='all')) {
      const all = mesh.unknowns==='all';
      tools.push(button(all ? 'Show busiest only' : 'Expand unknowns', () => unknowns(all ? 'busy' : 'all'), 'p'));
    }
  }
  function connections(n) { return n + (n === 1 ? ' connection' : ' connections'); }
  function portLabel(n) { return n ? 'TCP ' + n : 'port unknown'; }

  function drawApps(sel) {
    const current = appView(), want = new Set(selNames(sel));
    const matches = function (n) {
      for (const s of n.services) { if (lit(s)) { return true; } }
      return !filter.host && hit([n.label, appLabel(n.name)]);
    };
    for (const n of current.names) { n.match = matches(n); }
    const bs = layout.boxes(inScope(current.names), function () { return ''; }, mesh.open, mesh.limit, function (b) {
      if (live && live.pinned(b.name)) { return 5; }
      if (mesh.walk && mesh.walk.roots.includes(b.name)) { return 4; }
      if (want.has(b.name)) { return 3; }
      const n = apps.nodes.get(b.name);
      if (n.unknown || n.peer?.rest || (n.peer && !n.peer.caller && mesh.unknowns==='busy')) { return 2; }
      return n.match && !n.external ? 1 : 0;
    });
    const ls = layout.links(bs, current.edges, mesh.walk && mesh.walk.scope.visible);
    const pos = layout.place(bs, ls.all, true);
    // Leave room for the returning arrow above a program, even in
    // the first row or when two programs in a column call themselves.
    if (bs.length > 12 && ls.links.some(function (l) { return l.from === l.to; })) {
      pos.forEach(function (p) { p.y = 42 + p.y * 1.6; });
    }
    return { boxes: bs, links: ls.links, all: ls.all, cut: ls.cut, pos: pos };
  }

  function appBox(b, p, selected) {
    const n = apps.nodes.get(b.name);
    const cls = 'node ' + (n.incoming ? 'svc' : 'client') + (b.match ? '' : ' dim');
    const note = num(n.incoming) + ' in · ' + num(n.outgoing) + ' out';
    let subtitle = note;
    if (n.peer?.caller && n.callerIdentity) {
      subtitle = short('calls as ' + identityName(n.callerIdentity) + ' · ' + n.callerIdentity.outcome, 31);
    }
    const expand = n.peer?.rest || n.peer?.pool;
    const title = appLabel(n.name);
    const width = mesh.walk ? 23 : 28;
    let caption = short(title, width);
    if (n.peer?.rest) {
      caption = n.peer.caption;
    } else if (n.peer?.port && title.length > width) {
      const suffix = ':' + n.peer.port;
      caption = short(title.slice(0, -suffix.length), width - suffix.length) + suffix;
    }
    return box(p, 200, cls, title, expand ? num(n.incoming)+' in · expand' : subtitle,
      selected, boxRoute(b), expand ? () => unknowns('all') : enterDetail, caption);
  }

  // Only scheme and outcome are filters. A user name never becomes an
  // application key, including on an untraced incoming connection.
  let hasIdentities = false;
  function refreshIdentityFilters() {
    const rows = arr(M.unlinked_identities).slice();
    for (const e of M.app_edges || M.applications || []) {
      for (const t of e.targets) {
        for (const r of arr(t.identities)) { rows.push(r); }
      }
    }
    hasIdentities = rows.length > 0;
    for (const [k, key, label] of [['authType','type','schemes'],['authOutcome','outcome','outcomes']]) {
      const field = fields[k];
      const values = new Set(rows.map(r => r[key]).filter(Boolean));
      field.replaceChildren(option('', 'all identity ' + label));
      for (const value of [...values].sort()) { field.appendChild(option(value, value)); }
      if (!values.has(filter[k])) { filter[k] = ''; }
      field.value = filter[k];
      field.parentNode.hidden = field.disabled = !hasIdentities;
    }
  }

  function identityMatch(r) {
    return (!filter.authType || filter.authType === r.type) && (!filter.authOutcome || filter.authOutcome === r.outcome);
  }
  function identityLine(e) {
    return !(filter.authType || filter.authOutcome) || e.identities.some(identityMatch);
  }
  function identityName(r) {
    return (r.user || '') + (r.subject ? (r.user ? ' · ' : '') + 'id ' + r.subject : '') || 'no identity observed';
  }
  function identityRows(d, title, rows) {
    const groups = new Map();
    for (const r of rows.filter(identityMatch)) {
      const id = JSON.stringify([r.user, r.subject, r.type, r.outcome, r.direction, r.missing, r.process]);
      if (!groups.has(id)) { groups.set(id, {...r, calls:0}); }
      groups.get(id).calls += r.calls;
    }
    const items = [...groups.values()].sort((a,b) => b.calls - a.calls);
    if (!items.length) { return; }
    add(d, [title ? el('h3', '', title) : '', longList(items.length, i => {
      const r = items[i];
      return [el('span', ['verified','sent'].includes(r.outcome) ? '' : 'warn', r.outcome),
        ' · ' + identityName(r) + (r.type ? ' · ' + r.type : '') + ' × ' + r.calls,
        r.process ? el('div', 'muted', r.process) : '',
        r.missing ? el('div', 'warn', 'Missing rules · ' + r.missing) : ''];
    })]);
  }
  function identityDetail(d, title, edges) {
    if (!hasIdentities || !edges.length) { return; }
    let seen = 0, total = 0;
    const rows = [];
    for (const e of edges) {
      seen += e.identified;
      total += e.conns;
      for (const r of e.identities) { rows.push(r); }
    }
    add(d, el('h3', '', title));
    add(d, el('p', 'muted', 'identities seen for ' + seen + ' of ' + total + ' connections'));
    identityRows(d, '', rows);
  }

  function appList(d, title, edges) {
    edges = edges.filter(identityLine);
    if (!edges.length && (filter.authType || filter.authOutcome)) {
      add(d, el('p','muted','No connections match the identity filters.'));
      return;
    }
    add(d, [el('h2', '', title), longList(edges.length, function (i) {
      const e = edges[i];
      return [link(['mesh', 'pair', e.id], pairLabel(e)), el('div', 'counts', [
        connections(e.conns) + ' · ', el('span', e.unresolved ? 'warn' : 'muted', e.unresolved + ' unresolved'),
        e.byRule ? ' · ' + e.byRule + ' named by rule' : '',
        hasIdentities ? ' · identities seen for ' + e.identified + ' of ' + e.conns + ' connections' : ''])];
    })]);
  }

  function appDetail(d, parts) {
    const node = parts[1] === 'app' && apps.nodes.get(parts[2]);
    const line = parts[1] === 'pair' && apps.lines.get(parts[2]);
    if (!node && !line) { return add(d, el('p', 'empty', 'no such app or line')); }
    const es = node ? appView().edges.filter(function (e) { return e.to === node.name; }) : [line];
    const title = node ? appLabel(node.name) : pairLabel(line);
    if (parts[3] !== 'port') { add(d, el('h2', '', title)); }
    if (node && !node.peer && title !== node.label) { add(d, el('p', 'muted', 'Reverse DNS for ' + node.label)); }
    if (hasIdentities && parts[3] !== 'port') {
      identityDetail(d, 'Called as', es);
      if (node) { identityDetail(d, 'Calls as', appView().edges.filter(e => e.from === node.name)); }
    }
    if (live && node && node.unknown) { add(d, button('Investigate observed peers →', live.peers)); }
    if (node ? node.unknown : line.from === 'unknown' || line.to === 'unknown') {
      add(d, link(['mesh', 'addresses'], 'View addresses'));
      if (node) {
        if (node.incoming) {
          add(d, el('p', '', 'For calls to Unknown, check the busiest destinations in the address view. Run iormeshctl expand to list possible peers.'));
        }
        if (node.outgoing) {
          add(d, el('p', '', 'For calls from Unknown, check client sessions and build both projects together. Naming a server cannot identify a caller.'));
        }
        appList(d, 'Calls in', es);
        return appList(d, 'Calls out', appView().edges.filter(function (e) { return e.from === node.name; }));
      }
      add(d, el('p', '', connections(line.conns) + ' · ' + line.unresolved + ' unresolved'));
      const reasons = new Set(line.targets.map(function (t) { return t.why; }).filter(Boolean));
      return add(d, el('p', 'warn', Array.from(reasons).join(' · ')));
    }
    const ports = appPorts(es);
    if (parts[3] === 'port') {
      const port = ports.find(function (p) { return String(p.number) === parts[4]; });
      if (!port) { return add(d, el('p', 'empty', 'no such port')); }
      return portDetail(d, title, port);
    }
    if (node && node.peer) {
      const peer=node.peer;
      if (peer.rest || peer.pool) {
        add(d, button('Expand unknowns', () => unknowns('all')));
      }
      if (peer.loop) {
        add(d, el('p','muted','Local to each host · '+[...peer.hosts].map(h=>hostNames.get(h)||h).join(', ')));
      } else if (peer.caller) {
        add(d, el('p','muted','Untraced caller'+(peer.numeric ? ' · '+peer.numeric : ' · address unavailable')));
      } else if (peer.host) {
        add(d, el('p','muted','Addresses · '+[...peer.ips].join(', ')));
      }
      if (!peer.caller) { add(d,link(['mesh','addresses'],'View addresses')); }
    }
    if (line) {
      add(d, el('p', '', [connections(line.conns) + ' · ', stateTag(line.state), ' · ' + line.unresolved + ' unresolved']));
    }
    if (ports.length) {
      add(d, [el('h3', '', node ? 'Ports served and callers' : 'Destination ports'), longList(ports.length, function (i) {
        const p = ports[i];
        const row = [link(parts.slice(0, 3).concat('port', p.number), portLabel(p.number)), ' · ' + connections(p.conns),
          el('div', 'counts', [String(p.conns - p.unresolved) + ' matched · ',
            el('span', p.unresolved ? 'warn' : 'muted', p.unresolved + ' unresolved')])];
        if (node) {
          const callers = Array.from(p.callers);
          row.push(longList(callers.length, function (k) {
            const c = callers[k];
            return [link(['mesh', 'app', c[0]], appLabel(c[0])), ' · ' + c[1]];
          }));
        }
        if (p.reasons.size) { row.push(el('div', 'warn', Array.from(p.reasons).join(' · '))); }
        return row;
      })]);
    }
    if (node) {
      const out = appView().edges.filter(function (e) { return e.from === node.name; });
      if (out.length) { appList(d, 'Calls out', out); }
      const i = serviceIndex(node.label);
      if (!node.peer && !node.external && i >= 0) { add(d, link(['svc', i], 'Service details')); }
    }
  }

  // One contribution per original service edge, host and address.
  // The links retain all the service, request and process views.
  let hostNames = new Map(arr((M.health || {}).sessions).map(function (s) { return [s.host_id, s.host]; }));
  function portDetail(d, title, p) {
    add(d, [el('h2', '', title + ' · ' + portLabel(p.number)),
      el('p', '', connections(p.conns) + ' · ' + p.unresolved + ' unresolved'), el('h3', '', 'Hosts and addresses')]);
    const rows = new Map();
    for (const t of p.targets) {
      const key = JSON.stringify([t.host, t.address]);
      if (!rows.has(key)) { rows.set(key, { host: t.host, address: t.address, conns: 0, unresolved: 0, edges: new Set(), reasons: new Set() }); }
      const r = rows.get(key);
      r.conns += t.conns; r.unresolved += t.unresolved; r.edges.add(t.edge);
      if (t.by_rule) { r.reasons.add('destination named by rule'); }
      if (t.why) { r.reasons.add(t.why); }
    }
    const hosts = Array.from(rows.values()).sort(function (a, b) { return b.conns - a.conns; });
    add(d, longList(hosts.length, function (i) {
      const r = hosts[i], host = hostNames.get(r.host) || r.host;
      const edges = Array.from(r.edges);
      return [live && host ? live.host(host) : null,
        el('b', '', (host ? (live ? ' · ' : host + ' · ') : '') + (peerDetail(r.address.split('@')[0]) || 'address unknown')),
        el('div', 'counts', connections(r.conns) + ' · ' + r.unresolved + ' unresolved'),
        el('div', 'warn', Array.from(r.reasons).join(' · ')),
        longList(edges.length, function (k) {
          const e = arr(M.edges)[edges[k]], si = serviceIndex(e.to);
          return [link(['mesh', 'edge', edges[k]], edgeLabel(e)), si < 0 ? null : ' · ',
            si < 0 ? null : link(['svc', si], 'service & processes')];
        })];
    }));
  }

  // ---- mesh --------------------------------------------------------

  // mesh is how the mesh is drawn: by app, address, service name, host or
  // ungrouped, which groups are open, and how many boxes.
  const mesh = { by: 'app', unknowns: 'busy', walk: null, serviceDetail: false, open: new Set(), limit: layout.LIMIT, refit: false, was: null };

  // A walk belongs to one graph. The drawing is a subset, while
  // links and detail panels still refer to the original model.
  function startWalk(roots, selection, direction) {
    const open = new Set(roots.length === 1 ? roots : []);
    const edges = (!selection || direction) && byApp() ? appView().edges : arr(M.edges);
    mesh.walk = { roots: roots, edges: edges, open: open, direction: direction, scope: layout.walk(edges, roots, open, direction) };
    redrawMesh(selection || here().slice(1));
  }

  function branch(name) {
    const w = mesh.walk;
    if (!w || !w.scope.nodes.has(name)) { return; }
    if (!w.open.delete(name)) {
      if (!w.scope.more.has(name)) { return; }
      w.open.add(name);
    }
    w.scope = layout.walk(w.edges, w.roots, w.open, w.direction);
    for (const n of w.open) { if (!w.scope.nodes.has(n)) { w.open.delete(n); } }
    const i = serviceIndex(name);
    redrawMesh(byApp() ? ['app', name] : i >= 0 ? ['svc', i] : []);
  }

  function branchControl(g, b, p) {
    const w = mesh.walk;
    if (!w || b.kind !== 'svc') { return; }
    const open = w.open.has(b.name);
    if (!open && !w.scope.more.has(b.name)) { return; }
    const label = (open ? 'Collapse ' : 'Expand ') + (byApp() ? appLabel(b.name) : peerLabel(b.name));
    const turn = svg('g', { role: 'button', tabindex: 0, 'aria-expanded': open, 'aria-label': label }, 'branch');
    const t = svg('title', {}); t.textContent = clean(label) + ' (z)';
    add(turn, [svg('circle', { cx: p.x + 184, cy: p.y + 18, r: 12 }),
      stext(p.x + 184, p.y + 23, open ? '−' : '+', 'middle'), t]);
    turn.addEventListener('click', function (ev) { ev.stopPropagation(); branch(b.name); });
    turn.addEventListener('keydown', function (ev) {
      if (ev.key === 'Enter' || ev.key === ' ' || ev.key === 'z') { ev.preventDefault(); branch(b.name); }
    });
    g.appendChild(turn);
  }

  function inScope(ns) {
    return ns.filter(function (n) {
      return (!mesh.walk || mesh.walk.scope.nodes.has(n.name)) && (!live || live.visible(n.name));
    });
  }

  // names are the mesh's: the services, then what only an edge names,
  // each with the connections of its edges.
  function meshNames() {
    const weight = new Map(arr(M.services).map(function (s) { return [s.name, 0]; }));
    arr(M.edges).forEach(function (e) {
      for (const n of [e.from, e.to]) { weight.set(n, (weight.get(n) || 0) + (e.conns || 0)); }
    });
    return Array.from(weight.keys()).map(function (n) { return { name: n, weight: weight.get(n), match: true }; });
  }
  let names = meshNames();

  function groupedBy() { return mesh.serviceDetail && ['app', 'address'].includes(mesh.by) ? 'off' : mesh.by; }

  // groupOf is the group a name is in, '' for none. By host it is the
  // one host its processes run on.
  function groupOf(name) {
    const by = groupedBy();
    if (mesh.walk) { return ''; }
    if (by === 'name') { return layout.family(name); }
    if (by !== 'host') { return ''; }
    const hs = hostsOfService(name);
    return hs.length === 1 ? hs[0] : hs.length ? 'several hosts' : 'not traced';
  }

  // lit says whether the filter keeps a name of the mesh.
  function lit(name) {
    if (!litNow.has(name)) {
      const s = arr(M.services)[serviceIndex(name)];
      litNow.set(name, s ? serviceShown(s) : hit([name]));
    }
    return litNow.get(name);
  }

  // drawn is the mesh as it is drawn now: its boxes, the lines between
  // them and where the boxes are. sel's box is always among them.
  function drawn(sel) {
    if (byApp()) { return drawApps(sel); }
    names.forEach(function (n) { n.match = lit(n.name); });
    const want = selNames(sel);
    const bs = layout.boxes(inScope(names), groupOf, mesh.open, mesh.limit, function (b) {
      if (live && live.pinned(b.name)) { return 5; }
      if (mesh.walk && mesh.walk.roots.includes(b.name)) { return 2; }
      return b.members.some(function (m) { return want.indexOf(m) >= 0; }) || (sel && sel.key === b.key) ? 1 : 0;
    });
    const ls = layout.links(bs, arr(M.edges), mesh.walk && mesh.walk.scope.visible);
    return { boxes: bs, links: ls.links, all: ls.all, cut: ls.cut, inner: ls.inner, pos: layout.place(bs, ls.all) };
  }

  // selNames are the services a selection is about.
  function selNames(sel) {
    if (!sel) { return []; }
    if (sel.kind === 'app') { return [sel.id]; }
    if (sel.kind === 'pair') { const l = apps.lines.get(sel.id); return l ? [l.from, l.to] : []; }
    if (sel.kind === 'svc') { const s = arr(M.services)[sel.i]; return s ? [s.name] : []; }
    if (sel.kind === 'edge') { const e = arr(M.edges)[sel.i]; return e ? [e.from, e.to] : []; }
    return [];
  }

  function boxSelected(b, sel) {
    if (!sel) { return false; }
    return sel.kind === 'svc' || sel.kind === 'app' ? b.members.indexOf(selNames(sel)[0]) >= 0 : sel.key === b.key;
  }

  function linkSelected(l, sel) {
    if (!sel) { return false; }
    if (sel.kind === 'pair') { return appView().edges[l.edges[0]].id === sel.id; }
    return sel.kind === 'edge' ? l.edges.indexOf(sel.i) >= 0 : sel.kind === 'bundle' && sel.from === l.from.key && sel.to === l.to.key;
  }

  // boxRoute and linkRoute are where a click on one goes; null for a
  // name that is no service.
  function boxRoute(b) {
    if (b.kind === 'group') { return ['mesh', 'group', b.name]; }
    if (b.kind === 'rest') { return ['mesh', 'rest']; }
    if (byApp()) { return ['mesh', 'app', b.name]; }
    const i = serviceIndex(b.name);
    return i >= 0 ? ['mesh', 'svc', i] : null;
  }

  function linkRoute(l) {
    if (byApp()) { return ['mesh', 'pair', appView().edges[l.edges[0]].id]; }
    return l.edges.length === 1 ? ['mesh', 'edge', l.edges[0]] : ['mesh', 'bundle', l.from.key, l.to.key];
  }

  // meshSel is the selection the route's parts name.
  function meshSel(parts) {
    if (!parts[1]) { return null; }
    const sel = { kind: parts[1], id: parts[2], i: Number(parts[2]) };
    if (sel.kind === 'group') { sel.key = 'g:' + parts[2]; }
    if (sel.kind === 'rest') { sel.key = 'rest'; }
    if (sel.kind === 'bundle') { sel.from = parts[2]; sel.to = parts[3]; }
    return sel;
  }

  // renderMesh draws the services and edges, and below them the routed
  // edges (routedBand). Without routes or flags there is no band and no
  // extra legend.
  function renderMesh(view, sel) {
    const lay = drawn(sel), rs = showRoutes(sel) ? arr(M.routes) : [];
    if (live) { live.prepare(lay); }
    let w = 0, h = 0;
    lay.pos.forEach(function (p) { w = Math.max(w, p.x + 200); h = Math.max(h, p.y + 40); });
    const small = byApp() && lay.boxes.length <= 12;
    if (small && lay.links.some(function (l) {
      const a = lay.pos.get(l.from.key), b = lay.pos.get(l.to.key);
      return b.x - a.x > 330 || (a.x > b.x && a.y > b.y);
    })) { h += 72; }
    const top = h + (h > 0 ? 40 : 0);
    if (rs.length > 0) {
      for (const r of rs) { w = Math.max(w, routedHops(r).length * HOPSTEP + 400); }
      h = top + 30 + Math.min(rs.length, ROUTES + 1) * 44;
    }
    const grouped = !mesh.walk && !byApp() && groupedBy() !== 'off';
    const current = byApp() ? appView() : null;
    const walk = mesh.walk;
    const heading = walk ? walk.scope.nodes.size + ' nodes, ' + walk.scope.visible.size + ' edges in focus'
      : current ? current.names.length + ' nodes, ' + current.edges.length + ' edges'
      : names.length + ' services, ' + arr(M.edges).length + ' edges';
    const head = el('div', 'mesh-heading');
    const toolsToggle = button('Tools', function () {
      panes.tools = !panes.tools; paintTools();
    }, 'Q');
    function paintTools() {
      const toolbar = view.querySelector('.toolbar');
      if (toolbar) { toolbar.hidden = !panes.tools; toolbar.id = 'mesh-tools'; }
      toolsToggle.firstChild.textContent = panes.tools ? '↑ Hide tools' : '↓ Show tools';
      toolsToggle.setAttribute('aria-controls', 'mesh-tools');
      toolsToggle.setAttribute('aria-expanded', String(panes.tools));
    }
    add(head, [el('h2', '', 'Mesh — ' + heading + (rs.length ? ', ' + rs.length + ' routed' : '')), toolsToggle]);
    add(view, head);
    if (current || walk) {
      const health = M.health || {}, missing = (current ? current.edges : arr(M.edges)).reduce(function (n, e) { return n + e.unresolved; }, 0);
      add(head, el('p', 'quality', [link(['health'], walk ? 'Whole run' : 'Health'), ' · ',
        live && !health.lost ? null : el('span', health.lost ? 'warn' : '', (health.lost || 0) + ' lost events · '),
        live && !health.skipped_runs ? null : el('span', health.skipped_runs ? 'warn' : '', (health.skipped_runs || 0) + ' skipped probe runs · '),
        el('span', missing ? 'warn' : '', missing + ' unresolved connections')]));
    }
    add(view, el('p', 'muted', (live ? live.legend() : 'Wider lines mean more connections') + ' · ' +
      (walk ? 'Use + or − on a node to explore · details include hidden links' :
        current ? 'select for TCP ports · amber indicates unresolved calls' : 'solid: fused · dashed: unresolved') +
      (rs.length ? ' · purple dashed: routed, completed from the route map (not traced)' : '')));
    if (lay.cut) { add(view, el('p', 'more', lay.cut + ' quieter lines are not drawn')); }
    flagNote(view);
    const roots = selNames(sel);
    const direct = button(walk ? 'Whole mesh' : 'Direct connections', function () {
      if (mesh.walk) {
        const raw = mesh.walk.edges === M.edges;
        mesh.walk = null;
        if (raw && ['app', 'address'].includes(mesh.by)) { mesh.by = 'off'; }
        redrawMesh([]);
      } else { startWalk(roots); }
    }, 'c');
    direct.disabled = !walk && !roots.length;
    direct.title = walk ? 'Return to the whole mesh' : 'Select a node or a line, then show its direct connections';
    const tools = [direct];
    if (current && !walk && groupedBy()==='app' && apps.addresses) {
      unknownTools(tools,current.summary);
      const summary=current.summary;
      if (summary?.total && mesh.unknowns==='busy') {
        add(head,el('span','muted',summary.covered+' of '+summary.total+' unknown destination connections shown separately'));
      }
    }
    if (live) { tools.push(...live.tools(roots)); }
    if (dnsNames.size || current?.summary?.named) { tools.push(dnsButton()); }
    if (!walk) { tools.push(button('group by: ' + groupedBy(), nextGrouping, 'b')); }
    if (walk && roots.length === 1 && (walk.open.has(roots[0]) || walk.scope.more.has(roots[0]))) {
      tools.push(button(walk.open.has(roots[0]) ? 'Collapse' : 'Expand', function () { branch(roots[0]); }, 'z'));
    }
    if (!walk && current && arr(M.routes).length) {
      tools.push(button(rs.length ? 'fold routes' : 'routes (' + M.routes.length + ')', function () {
        redrawMesh(rs.length ? [] : ['routes']);
      }, 'r'));
    }
    if (grouped) {
      tools.push(button(mesh.open.size ? 'close all groups' : 'open all groups', foldAll, 'Z'));
      Array.from(mesh.open).slice(0, 8).forEach(function (g) {
        const b = button('▾ ' + short(g, 18), function () { toggleGroup(g); });
        b.title = 'close this group';
        tools.push(b);
      });
    }
    const g = canvas(view, w, h, current ? (rs.length ? 'apps-routes' : 'apps') : 'mesh', { tools: tools, centre: small });
    paintTools();
    const plain = lay.links.length > 100;
    const peak = lay.links.reduce(function (max, l) { return Math.max(max, live ? l.weight : l.conns); }, 0);
    // Among many lines those of the selected box stand out.
    const about = plain && sel ? lay.boxes.find(function (b) { return boxSelected(b, sel); }) : null;
    const wires = svg('g', {}, plain ? 'crowd' : '');
    lay.links.forEach(function (l) {
      const e = (current ? current.edges : arr(M.edges))[l.edges[0]], one = l.edges.length === 1;
      const wire = meshEdge({
        weight: live ? l.weight : l.conns,
        a: lay.pos.get(l.from.key), b: lay.pos.get(l.to.key), state: l.state, conns: l.conns, peak: peak, plain: plain,
        ports: current && one && calledPorts(e),
        small: small, label: small && lay.links.length <= 12, dim: !lineShown(l), sel: linkSelected(l, sel),
        near: about && (l.from === about || l.to === about),
        title: current ? pairLabel(e) + ' · ' + connections(e.conns) + ' · ' + e.unresolved + ' unresolved'
          : one ? edgeLabel(e) + ' · ' + connections(e.conns) + ' (' + e.state + ')' : l.edges.length + ' edges, ' + l.conns + ' connections',
        to: linkRoute(l) });
      if (live) { live.wire(wire, l); }
      wires.appendChild(wire);
    });
    g.appendChild(wires);
    const boxes = lay.boxes.map(function (b) {
      const n = meshBox(b, lay.pos.get(b.key), boxSelected(b, sel));
      branchControl(n, b, lay.pos.get(b.key));
      if (live) { live.node(n, b, lay.pos.get(b.key)); }
      g.appendChild(n);
      return n;
    });
    if (rs.length > 0) { routedBand(g, top, sel); }
    settle(lay, boxes, wires);
    if (mesh.refit) { mesh.refit = false; lastView.pz.reset(); }
  }

  // settle lets the boxes glide from where they were to where they are:
  // out of the group that opened, or together into the one that closed.
  function settle(lay, boxes, wires) {
    const was = mesh.was;
    mesh.was = lay;
    if (!was || still()) { return; }
    const home = function (b) {
      if (was.pos.has(b.key)) { return was.pos.get(b.key); }
      if (b.group && was.pos.has('g:' + b.group)) { return was.pos.get('g:' + b.group); }
      const m = b.members.find(function (n) { return was.pos.has('s:' + n); });
      return m === undefined ? was.pos.get('rest') : was.pos.get('s:' + m);
    };
    let moved = false;
    lay.boxes.forEach(function (b, i) {
      const p = lay.pos.get(b.key), q = home(b);
      if (q && was.pos.has(b.key) && q.x === p.x && q.y === p.y) { return; }
      moved = true;
      if (q) { glide(boxes[i], q.x - p.x, q.y - p.y); } else { fade(boxes[i]); }
    });
    if (moved) { fade(wires); }
  }

  function nextGrouping() {
    const by = apps.addresses ? ['app', 'address', 'name', 'host', 'off'] : ['app', 'name', 'host', 'off'];
    mesh.by = by[(by.indexOf(groupedBy()) + 1) % by.length];
    mesh.open.clear();
    redrawMesh([]);
  }

  function toggleGroup(g) {
    if (!mesh.open.delete(g)) { mesh.open.add(g); }
    const at = here();
    redrawMesh(mesh.open.has(g) ? [] : at[1] === 'svc' || at[1] === 'group' ? ['group', g] : at.slice(1));
  }

  // redrawMesh shows the mesh anew with the selection sel, whole.
  function redrawMesh(sel) { mesh.refit = true; goTo(['mesh'].concat(sel), true); }

  // drawMore draws more of the quieter boxes.
  function drawMore() { mesh.limit += layout.LIMIT; redrawMesh([]); }

  // into goes into a box that is selected: a group opens, a service
  // gets the screen to itself.
  function into(b) {
    if (b.kind === 'group') { toggleGroup(b.name); return; }
    if (b.kind === 'rest') { drawMore(); return; }
    const i = serviceIndex(b.name);
    if (i >= 0) { location.hash = route(['svc', i]); }
  }

  // ---- routed edges (route map, docs/milestones.md M7) -------------

  // A routed edge is one row: client → FQDN → ingress → Service →
  // workload (→ pod), the hops no tracer saw drawn as boxes of their
  // own kind. Only a fused edge (both ends traced) is drawn solid; one
  // the route map completed is dashed, so it never reads as traced.
  // Past ROUTES rows the details list the rest.
  const HOPSTEP = 230, ROUTES = 60;
  const HOPKINDS = ['client', 'fqdn', 'ingress', 'service', 'workload', 'pod'];

  // routedHops are r's hops with their kinds, the empty ones left out.
  function routedHops(r) {
    const vals = [r.from, r.fqdn, r.ingress, r.service, r.workload, r.pod], out = [];
    vals.forEach(function (v, i) { if (i === 0 || v) { out.push({ kind: HOPKINDS[i], name: v || '' }); } });
    return out;
  }

  // routeNote and flagText are the Go twins viewmodel.RouteNote and
  // viewmodel.FlagText (what `build` prints): keep their wording in step.
  function routeNote(r) {
    let s = r.basis + ', ' + (r.conns || 0) + ' connections';
    if (r.basis === 'service' && !r.pod && r.endpoints > 1) { s += '; ' + r.endpoints + ' endpoints, pod unknown'; }
    return s;
  }

  function flagText(f) {
    return f.kind + ' ' + f.subject + ': ' + f.detail + (f.conns > 0 ? ' (' + f.conns + ' connections)' : '');
  }

  // flagsOf are the route flags about r: subject one of its hops past
  // the client (viewmodel.FlagsOf).
  function flagsOf(r) {
    const hops = routedHops(r).slice(1).map(function (h) { return h.name; });
    return arr((M.health || {}).route_flags).filter(function (f) { return f.subject && hops.indexOf(f.subject) >= 0; });
  }

  function routeShown(r) { return hit(routedHops(r).map(function (h) { return h.name; })); }

  // flagNote puts a warning above the mesh when the route map and the
  // traces disagree somewhere: a flag is never left to the health
  // screen alone.
  function flagNote(view) {
    const fs = arr((M.health || {}).route_flags);
    if (fs.length === 0) { return; }
    add(view, el('p', 'warn', [fs.length + ' route flag' + (fs.length > 1 ? 's' : '') +
      ' — where the route map and the traces disagree: ', link(['mesh', 'flag', 0], 'see them')]));
  }

  function routedBand(g, top, sel) {
    const is = routesDrawn(sel), all = arr(M.routes).length;
    g.appendChild(stext(0, top + 14, 'routed edges (route map)' + (is.length < all ? ', ' + is.length + ' of ' + all +
      ': the details list the rest' : ''), 'start', 'label'));
    is.forEach(function (i, row) { g.appendChild(routedRow(arr(M.routes)[i], i, top + 30 + row * 44, sel)); });
  }

  function showRoutes(sel) {
    if (mesh.walk) { return false; }
    return !byApp() || (sel && (sel.kind === 'routes' || sel.kind === 'route'));
  }

  // routesDrawn are the first ROUTES routed edges, and the selected one.
  function routesDrawn(sel) {
    if (!showRoutes(sel)) { return []; }
    const is = arr(M.routes).slice(0, ROUTES).map(function (r, i) { return i; });
    if (sel && sel.kind === 'route' && sel.i >= ROUTES && arr(M.routes)[sel.i]) { is.push(sel.i); }
    return is;
  }

  function routedRow(r, i, y, sel) {
    const basis = ['fused', 'service', 'route'].indexOf(r.basis) >= 0 ? r.basis : 'other';
    let cls = 'routed ' + basis;
    if (!routeShown(r)) { cls += ' dim'; }
    if (sel && sel.kind === 'route' && sel.i === i) { cls += ' sel'; }
    const g = svg('g', {}, cls), hops = routedHops(r);
    hops.forEach(function (h, k) {
      const x = k * HOPSTEP;
      if (k > 0) {
        g.appendChild(svg('line', { x1: x - (HOPSTEP - 200), y1: y + 18, x2: x, y2: y + 18, 'marker-end': 'url(#arrow)' }, 'hopline'));
      }
      const b = svg('g', {}, 'hop ' + h.kind);
      b.appendChild(svg('rect', { x: x, y: y, width: 200, height: 36, rx: 4 }));
      b.appendChild(stext(x + 8, y + 15, short(h.name, 28)));
      b.appendChild(stext(x + 8, y + 29, h.kind, 'start', 'label'));
      g.appendChild(b);
    });
    g.appendChild(stext(hops.length * HOPSTEP - 22, y + 22, short(routeNote(r), 60), 'start', 'label'));
    const t = svg('title', {}); t.textContent = clean(hops.map(function (h) { return h.name; }).join(' → ')); g.appendChild(t);
    g.addEventListener('click', function () { location.hash = route(['mesh', 'route', i]); });
    return g;
  }

  function routeDetail(d, i) {
    const r = arr(M.routes)[i];
    if (!r) { return add(d, el('p', 'empty', 'no such routed edge')); }
    const hops = routedHops(r);
    add(d, [el('h2', '', hops.map(function (h) { return h.name; }).join(' → ')),
      kv(hops.map(function (h) { return [h.kind, h.name]; }).concat([['basis', r.basis],
        ['connections', String(r.conns || 0)], ['endpoints', r.endpoints ? String(r.endpoints) : ''],
        ['map', r.origin], ['first', r.first], ['last', r.last]]))]);
    if (r.basis !== 'fused') {
      add(d, el('p', 'warn', 'completed from the route map: no tracer saw the hops past ' + r.from));
    }
    if (r.basis === 'service' && !r.pod && r.endpoints > 1) {
      add(d, el('p', 'muted', r.endpoints + ' endpoints: the traces cannot say which pod answered'));
    }
    const si = serviceIndex(r.from);
    add(d, el('p', '', ['client: ', si >= 0 ? link(['mesh', 'svc', si], r.from) : r.from]));
    add(d, [el('h3', '', 'route flags'), flagList(flagsOf(r))]);
  }

  // flagList links each flag to its detail.
  function flagList(fs) {
    const all = arr((M.health || {}).route_flags);
    return list(fs.map(function (f) { return link(['mesh', 'flag', all.indexOf(f)], flagText(f)); }));
  }

  function flagDetail(d, i) {
    const f = arr((M.health || {}).route_flags)[i];
    if (!f) { return add(d, el('p', 'empty', 'no such route flag')); }
    add(d, [el('h2', '', 'route flag ' + f.kind), kv([['subject', f.subject], ['detail', f.detail],
      ['connections', f.conns ? String(f.conns) : '']]),
    el('p', 'warn', 'the route map and the traces disagree here, or the map left it open')]);
    add(d, [el('h3', '', 'all route flags'), flagList(arr((M.health || {}).route_flags))]);
  }

  // routedList links each routed edge.
  function routedList() {
    return longList(arr(M.routes).length, function (i) {
      const r = arr(M.routes)[i];
      return [link(['mesh', 'route', i], routedHops(r).map(function (h) { return h.name; }).join(' → ')), ' ' + routeNote(r)];
    });
  }

  const serviceAt = new Map();
  arr(M.services).forEach(function (s, i) { if (!serviceAt.has(s.name)) { serviceAt.set(s.name, i); } });
  function serviceIndex(name) { const i = serviceAt.get(name); return i === undefined ? -1 : i; }

  // meshBox draws a service, a group (a stack of cards) or the rest.
  function meshBox(b, p, selected) {
    if (byApp() && b.kind !== 'rest') { return appBox(b, p, selected); }
    const s = b.kind === 'svc' ? arr(M.services)[serviceIndex(b.name)] : null;
    let cls = 'node ' + b.kind + (b.kind === 'svc' && !(s && arr(s.endpoints).length > 0) ? ' client' : '');
    if (!b.match) { cls += ' dim'; }
    const n = b.members.length;
    let title = peerLabel(b.name), note = s ? num(s.requests) + ' req · ' + num(s.conns) + ' conns' : '';
    if (b.kind === 'group') { title = '▸ ' + b.name; note = n + ' services · ' + num(b.weight) + ' conns'; }
    if (b.kind === 'rest') { title = '+ ' + b.boxes + ' quieter boxes'; note = n + (byApp() ? ' nodes · ' : ' services · ') + num(b.weight) + ' conns'; }
    if (b.kind !== 'svc' && b.match < n) { note = b.match + ' of ' + n + ' match the filter'; }
    return box(p, 200, cls, title, note, selected, boxRoute(b), function () { into(b); });
  }

  // box is a node of a drawing. A click selects it (to), a click on the
  // selected one goes into it.
  function box(p, w, cls, title, note, selected, to, enter, caption) {
    const g = svg('g', {}, cls + (selected ? ' sel' : ''));
    if (/\b(group|rest)\b/.test(cls)) {
      g.appendChild(svg('rect', { x: p.x + 8, y: p.y + 8, width: w, height: 36, rx: 6 }, 'card'));
      g.appendChild(svg('rect', { x: p.x + 4, y: p.y + 4, width: w, height: 36, rx: 6 }, 'card'));
    }
    g.appendChild(svg('rect', { x: p.x, y: p.y, width: w, height: 36, rx: 6 }, 'halo'));
    g.appendChild(svg('rect', { x: p.x, y: p.y, width: w, height: 36, rx: 6 }));
    g.appendChild(stext(p.x + 8, p.y + 15, short(caption || title, Math.floor(w / 7) - (mesh.walk ? 5 : 0))));
    g.appendChild(stext(p.x + 8, p.y + 29, mesh.walk ? short(note, 22) : note, 'start', 'label'));
    const t = svg('title', {}); t.textContent = clean(title); g.appendChild(t);
    g.addEventListener('click', function () {
      if (selected) { enter(); } else if (to) { location.hash = route(to); }
    });
    return g;
  }

  // meshEdge draws the line w from box corner w.a to w.b; a plain one
  // has no glow, for a crowded drawing.
  function meshEdge(w) {
    const x1 = w.a.x + (w.a.w || 200), y1 = w.a.y + 18, x2 = w.b.x, y2 = w.b.y + 18, mid = (x1 + x2) / 2;
    let d = w.a === w.b ? 'M' + (x2 + 60) + ',' + w.a.y + ' c-36,-46 116,-46 80,0'
      : x2 > x1 ? 'M' + x1 + ',' + y1 + ' C' + mid + ',' + y1 + ' ' + mid + ',' + y2 + ' ' + x2 + ',' + y2
      : 'M' + x1 + ',' + y1 + ' C' + (x1 + 80) + ',' + (y1 - 60) + ' ' + (x2 - 80) + ',' + (y2 - 60) + ' ' + x2 + ',' + y2;
    // Adjacent ranks use the normal horizontal curve. Give opposing
    // calls distinct paths, and route long calls around intervening boxes.
    if (w.small && w.a !== w.b) {
      if (w.a.x === w.b.x) {
        const down = y2 > y1, x = x2 + (down ? 172 : 28);
        const bend = Math.abs(y2 - y1) > 154 ? (down ? 95 : -95) : 0;
        d = 'M' + x + ',' + (y1 + (down ? 18 : -18)) + ' C' + (x + bend) + ',' + (y1 + (y2 - y1) / 3)
          + ' ' + (x + bend) + ',' + (y2 + (y1 - y2) / 3) + ' ' + x + ',' + (y2 + (down ? -18 : 18));
      } else if (x2 < x1 || x2 - x1 > 130) {
        const back = x2 < x1, dir = back && y1 <= y2 ? -1 : 1;
        const y = (dir < 0 ? Math.min(y1, y2) : Math.max(y1, y2)) + 100 * dir;
        const start = x1 - (back ? 165 : 45), end = x2 + (back ? 165 : 45);
        d = 'M' + start + ',' + (y1 + dir * 18) + ' C' + start + ',' + y + ' ' + end + ',' + y + ' ' + end + ',' + (y2 + dir * 18);
      }
    }
    const state = ['fused', 'unresolved', 'mixed'].indexOf(w.state) >= 0 ? w.state : 'other';
    const g = svg('g', {}, 'edge ' + state + (w.dim ? ' dim' : '') + (w.sel ? ' sel' : '') + (w.near ? ' near' : ''));
    const width = layout.lineWidth(w.weight === undefined ? w.conns : w.weight, w.peak, w.plain);
    if (!w.plain || w.sel) { g.appendChild(svg('path', { d: d, 'stroke-width': width + 5 }, 'halo')); }
    g.appendChild(svg('path', { d: d, 'stroke-width': width.toFixed(1), 'marker-end': 'url(#arrow)' }, 'wire'));
    g.appendChild(svg('path', { d: d }, 'pulse'));
    const hit = svg('path', { d: d }, 'hit');
    g.appendChild(hit);
    if (w.label || w.ports) {
      const centre = hit.getPointAtLength(hit.getTotalLength() / 2);
      g.appendChild(stext(centre.x, centre.y + 4, w.ports ? 'TCP '+short(w.ports,18) : String(w.conns), 'middle', 'volume'));
    }
    const t = svg('title', {}); t.textContent = clean(w.title); g.appendChild(t);
    g.addEventListener('click', function () { location.hash = route(w.to); });
    return g;
  }

  function lineShown(l) {
    if (byApp()) {
      return (l.from.match || l.to.match) && l.edges.some(i => identityLine(appView().edges[i]));
    }
    return l.edges.some(function (i) { return edgeShown(arr(M.edges)[i]); });
  }

  function edgeShown(e) { return lit(e.from) || lit(e.to); }

  // groupDetail is a group's panel: what it stands for, and its members.
  function groupDetail(d, g) {
    const ms = names.filter(function (n) { return groupOf(n.name) === g; });
    if (!ms.length) { return add(d, el('p', 'empty', 'no such group')); }
    const isIn = new Set(ms.map(function (n) { return n.name; }));
    ms.sort(function (a, b) { return b.weight - a.weight; });
    add(d, [el('h2', '', g), kv([['services', String(ms.length)],
      ['connections', num(ms.reduce(function (n, m) { return n + m.weight; }, 0))]]),
    button(mesh.open.has(g) ? 'close the group' : 'open the group', function () { toggleGroup(g); }, 'z')]);
    add(d, [el('h3', '', 'services, the busiest first'), longList(ms.length, function (k) {
      const i = serviceIndex(ms[k].name);
      return [i >= 0 ? link(['mesh', 'svc', i], peerLabel(ms[k].name)) : ms[k].name, ' ' + num(ms[k].weight) + ' conns'];
    })]);
    add(d, [el('h3', '', 'edges out of and into the group'), edgeList(function (e) { return isIn.has(e.from) !== isIn.has(e.to); })]);
  }

  function restDetail(d) {
    const r = drawn({ kind: 'rest', key: 'rest' }).boxes.find(function (b) { return b.kind === 'rest'; });
    if (!r) { return add(d, el('p', 'empty', 'everything is drawn')); }
    add(d, [el('h2', '', r.boxes + ' quieter boxes'), el('p', 'muted', 'Only the ' + mesh.limit +
      ' busiest are drawn, and those the filter matches first.'), button('draw ' + Math.min(r.boxes, layout.LIMIT) + ' more', drawMore, 'z')]);
    add(d, [el('h3', '', byApp() ? 'nodes' : 'services'), longList(r.members.length, function (k) {
      if (byApp()) { return link(['mesh', 'app', r.members[k]], appLabel(r.members[k])); }
      const i = serviceIndex(r.members[k]);
      return i >= 0 ? link(['mesh', 'svc', i], peerLabel(r.members[k])) : r.members[k];
    })]);
  }

  // bundleDetail lists the edges one line stands for.
  function bundleDetail(d, from, to) {
    const l = drawn(null).all.find(function (x) { return x.from.key === from && x.to.key === to; });
    if (!l) { return add(d, el('p', 'empty', 'no such line in the mesh as it is grouped now')); }
    const label = function (b) { return b.kind === 'rest' ? 'quieter boxes' : b.name; };
    add(d, [el('h2', '', label(l.from) + ' → ' + label(l.to)), kv([['edges', String(l.edges.length)],
      ['state', stateTag(l.state)], ['connections', num(l.conns)]])]);
    const es = l.edges.slice().sort(function (a, b) { return arr(M.edges)[b].conns - arr(M.edges)[a].conns; });
    add(d, [el('h3', '', 'edges, the busiest first'), longList(es.length, function (k) { return edgeItem(es[k]); })]);
  }

  // ---- one service -------------------------------------------------

  // A service on a screen of its own, one step into the mesh: who calls
  // it, its processes, and whom it calls. Going into a neighbour walks
  // on along the edge.
  const AROUND = 30, INSIDE = 12;
  // around is how many neighbours of the service are drawn a side.
  let around = { i: -1, n: AROUND };

  // neighbours are the service's edges, in and out, the busiest first.
  function neighbours(i) {
    const s = arr(M.services)[i], out = { ins: [], outs: [] };
    arr(M.edges).forEach(function (e, k) {
      if (e.from === s.name) { out.outs.push(k); } else if (e.to === s.name) { out.ins.push(k); }
    });
    for (const side of ['ins', 'outs']) {
      out[side].sort(function (a, b) { return arr(M.edges)[b].conns - arr(M.edges)[a].conns || a - b; });
    }
    return out;
  }

  function procsOf(name) {
    const out = [];
    arr(M.processes).forEach(function (p, i) { if (p.service === name || arr(p.serves).indexOf(name) >= 0) { out.push(i); } });
    return out;
  }

  function renderService(view, i, kind, k) {
    const s = arr(M.services)[i];
    if (!s) { return add(view, el('p', 'empty', 'no such service')); }
    if (around.i !== i) { around = { i: i, n: AROUND }; }
    const nb = neighbours(i), ps = procsOf(s.name), W = 280, X = 340;
    add(view, [el('h2', '', peerLabel(s.name) + ' — ' + nb.ins.length + ' in, ' + nb.outs.length + ' out, ' + ps.length + ' processes'),
      el('p', 'muted', 'left: who calls it · right: whom it calls · click a box, click it again to go into it')]);
    const rows = Math.max(1, Math.min(nb.ins.length, around.n + 1), Math.min(nb.outs.length, around.n + 1));
    const inner = 50 + Math.min(ps.length, INSIDE + 1) * 44, h = Math.max(rows * 60, inner);
    const direct = button('Direct connections', function () {
      const e = kind === 'edge' && arr(M.edges)[k];
      if (e) { startWalk([e.from, e.to], ['edge', k]); } else { startWalk([s.name], ['svc', i]); }
    }, 'c');
    const g = canvas(view, 2 * X + W - 80, h, 'svc/' + i, { tools: dnsNames.size ? [direct, dnsButton()] : [direct] });
    const mid = { x: X - 40, y: (h - inner) / 2, w: W };
    // The lines meet the frame at the height of its title.
    const port = { x: mid.x, y: mid.y, w: W };
    const wires = svg('g', {}); g.appendChild(wires);
    const visible = nb.ins.slice(0, around.n).concat(nb.outs.slice(0, around.n));
    const peak = visible.reduce(function (max, k) { return Math.max(max, M.edges[k].conns); }, 0);
    const side = function (es, x, end) {
      const n = Math.min(es.length, around.n), y0 = (h - Math.min(es.length, around.n + 1) * 60) / 2;
      for (let r = 0; r < n; r++) {
        const e = arr(M.edges)[es[r]], at = { x: x, y: y0 + r * 60 }, name = e[end], j = serviceIndex(name);
        const chosen = kind === 'edge' && k === es[r], to = ['svc', i, 'edge', es[r]];
        wires.appendChild(meshEdge({
        a: end === 'from' ? at : port, b: end === 'from' ? port : at, state: e.state, conns: e.conns, peak: peak,
          dim: !lit(name), sel: chosen, title: edgeLabel(e) + ' · ' + connections(e.conns) + ' (' + e.state + ')', to: to }));
        const peer = box(at, 200, 'node svc' + (j < 0 ? ' client' : '') + (lit(name) ? '' : ' dim'), peerLabel(name),
          num(e.conns) + ' conns · ' + e.state, chosen, to, function () { if (j >= 0) { location.hash = route(['svc', j]); } });
        g.appendChild(peer);
        if (!still() && fresh) { glide(peer, end === 'from' ? 60 : -60, 0, true); }
      }
      if (es.length > n) {
        g.appendChild(box({ x: x, y: y0 + n * 60 }, 200, 'node rest', '+ ' + (es.length - n) + ' more', 'click to draw more',
          false, null, null)).addEventListener('click', drawAround);
      }
    };
    side(nb.ins, 0, 'from'); side(nb.outs, 2 * X + W - 280, 'to');
    g.appendChild(svg('rect', { x: mid.x, y: mid.y, width: W, height: inner, rx: 10 }, 'frame'));
    g.appendChild(stext(mid.x + 12, mid.y + 18, short(peerLabel(s.name), 36)));
    g.appendChild(stext(mid.x + 12, mid.y + 34, num(s.requests) + ' req · ' + num(s.conns) + ' conns' + (s.tls ? ' · ' + s.tls : ''), 'start', 'label'));
    ps.slice(0, INSIDE).forEach(function (pi, r) {
      const p = arr(M.processes)[pi];
      g.appendChild(box({ x: mid.x + 12, y: mid.y + 48 + r * 44 }, W - 24, 'node proc' + (procShown(p) ? '' : ' dim'),
        p.host + ' pid ' + p.pid, (p.comm || '') + ' · ' + num(p.events) + ' events', kind === 'proc' && k === pi,
        ['svc', i, 'proc', pi], function () { location.hash = route(['proc', pi]); }));
    });
    if (ps.length > INSIDE) {
      g.appendChild(stext(mid.x + 20, mid.y + 66 + INSIDE * 44, '+ ' + (ps.length - INSIDE) + ' more, in the details', 'start', 'label'));
    }
  }

  function drawAround() { around.n += AROUND * 2; goTo(here(), true); }

  function serviceScreenDetail(d, i, kind, k) {
    if (kind === 'edge') {
      const e = arr(M.edges)[k], s = arr(M.services)[i];
      const j = e && s ? serviceIndex(e.from === s.name ? e.to : e.from) : -1;
      if (j >= 0 && j !== i) { add(d, button('go into ' + short(arr(M.services)[j].name, 24), function () { location.hash = route(['svc', j]); }, 'e')); }
      edgeDetail(d, k);
      return;
    }
    if (kind === 'proc') {
      const p = arr(M.processes)[k];
      if (!p) { return add(d, el('p', 'empty', 'no such process')); }
      add(d, [button('go into the process', function () { location.hash = route(['proc', k]); }, 'e'),
        el('h2', '', p.host + ' pid ' + p.pid), kv([['comm', p.comm], ['app', p.app], ['container', containerLabel(p)],
          ['events', num(p.events)], ['threads', String(p.n_threads)], ['files', String(p.n_files)], ['sockets', String(p.n_sockets)]])]);
      return;
    }
    serviceDetail(d, i);
  }

  function serviceDetail(d, i) {
    const s = arr(M.services)[i];
    if (!s) { return add(d, el('p', 'empty', 'no such service')); }
    add(d, [el('h2', '', peerLabel(s.name)), kv([['named', s.named ? 'yes (naming rule)' : s.by_project ? 'after its project' : 'no'], ['TLS', s.tls || 'unknown'],
      ['connections', String(s.conns)], ['unresolved', String(s.unresolved)], ['requests', String(s.requests)],
      ['hosts', hostsOfService(s.name).join(', ')]])]);
    add(d, [el('h3', '', 'endpoints'), list(arr(s.endpoints).map(peerDetail))]);
    add(d, [el('h3', '', 'top paths'), table(['method', 'path', 'count'], arr(s.top_paths).map(function (p) {
      return { cells: [p.method, p.path, String(p.count)] };
    })), more(s.more_paths, 'paths')]);
    add(d, [el('h3', '', 'edges'), edgeList(function (e) { return e.from === s.name || e.to === s.name; })]);
    add(d, [el('h3', '', 'processes'), procLinks(procsOf(s.name))]);
    add(d, [el('h3', '', 'conversations'), convLinks(function (c) { return arr(c.services).indexOf(s.name) >= 0; })]);
  }

  // edgeItem is the entry of edge i in a list.
  function edgeItem(i) {
    const e = arr(M.edges)[i];
    return [link(['mesh', 'edge', i], edgeLabel(e)), ' ', stateTag(e.state)];
  }

  // edgeList links each matching edge; following one walks the
  // connection to its other side (decision #11: "follow a connection
  // across hosts").
  function edgeList(pred) {
    const is = [];
    arr(M.edges).forEach(function (e, i) { if (pred(e, i)) { is.push(i); } });
    return longList(is.length, function (k) { return edgeItem(is[k]); });
  }

  function edgeDetail(d, i) {
    const e = arr(M.edges)[i];
    if (!e) { return add(d, el('p', 'empty', 'no such edge')); }
    const fi = serviceIndex(e.from), ti = serviceIndex(e.to);
    add(d, [el('h2', '', edgeLabel(e)), kv([['state', stateTag(e.state)], ['connections', String(e.conns)],
      ['unresolved', String(e.unresolved)], ['first', e.first], ['last', e.last]])]);
    add(d, el('p', '', ['follow: ', fi >= 0 ? link(['mesh', 'svc', fi], 'client ' + peerDetail(e.from)) : 'client ' + peerDetail(e.from),
      ' → ', ti >= 0 ? link(['mesh', 'svc', ti], 'server ' + peerDetail(e.to)) : 'server ' + peerDetail(e.to)]));
    if (e.state !== 'fused') {
      add(d, el('p', 'warn', e.unresolved + ' of ' + e.conns + ' connections are unresolved: ' + (e.why || 'the far end was not traced (iormeshctl expand)')));
    }
    add(d, [el('h3', '', 'hops on this edge'), hopLinks(e)]);
  }

  // hopLinks are the request steps that cross edge e, each a link to
  // its step in the sequence view.
  function hopLinks(e) {
    // The head names a conversation's services: only one that has both
    // ends is opened.
    const cs = arr(M.conversations).filter(function (c) { return arr(c.services).indexOf(e.from) >= 0 && arr(c.services).indexOf(e.to) >= 0; });
    return slowList(cs.length, function (i) {
      const c = cs[i], out = [];
      if (!convShown(c)) { return out; }
      arr(c.steps).forEach(function (s, n) {
        if (s.kind !== 'request' || s.service !== e.from || s.to !== e.to) { return; }
        const text = ' ' + short(s.label, 50) + ' (' + s.ordering + ')';
        out.push(function () { return [link(['conv', c.id, 'step', n + 1], c.id + ' step ' + (n + 1)), text]; });
      });
      return out;
    });
  }

  function list(items) { return longList(items.length, function (i) { return items[i]; }); }

  function procLinks(is) {
    return longList(is.length, function (k) {
      const p = arr(M.processes)[is[k]];
      return link(['proc', is[k]], p.host + ' pid ' + p.pid + ' ' + (p.comm || ''));
    });
  }

  function convLinks(pred) {
    const cs = arr(M.conversations).filter(pred);
    return longList(cs.length, function (i) {
      return [link(['conv', cs[i].id], cs[i].id + ' ' + short(cs[i].label, 40)), ' ' + cs[i].start];
    });
  }

  // ---- conversations and the sequence view -------------------------

  function renderConvs(view) {
    const cs = arr(M.conversations), sampled = cs.filter(function (c) { return c.sampled; }).length;
    bigList(view, {
      key: 'convs', n: cs.length, by: 'request', cols: ['id', 'start', 'entry', 'request', 'hops', 'services'],
      title: function (n) { return 'Conversations — ' + n + ' of ' + cs.length + ' shown'; },
      extra: timeline(),
      test: function (i) { return convShown(cs[i]); },
      group: function (i) { return cs[i].entry + '  ' + family(cs[i].label); },
      sum: function (is) { return 'newest ' + cs[is[0]].start; },
      cells: function (i) {
        const c = cs[i];
        return [link(['conv', c.id], c.id), c.sampled ? [c.start + ' ', tag(c.sampled)] : c.start, c.entry, short(c.label, 50), String(c.hops),
          short(arr(c.services).join(' → '), 80)];
      },
      after: [sampled ? el('p', 'more', 'the newest ' + (cs.length - sampled) + ' are complete; the other ' + sampled +
        ' are a sample of the older ones: failed, slow, and spread evenly over the run') : null,
      more(M.more_conversations, 'conversations (older, not in the model)')],
    });
  }

  // tag marks a sampled conversation with why it was taken.
  function tag(why) { return el('span', 'tag' + (why === 'failed' || why === 'slow' ? ' mixed' : ''), why); }

  // family is a request without what differs from call to call: the ids
  // in its path.
  function family(label) {
    return String(label || '').replace(/\?.*$/, '').replace(/\/(?=[^\/]*\d)[^\/]+/g, '/…');
  }

  let convAt = new Map(arr(M.conversations).map(function (c) { return [c.id, c]; }));
  function convByID(id) { return convAt.get(id); }

  const LANE = 230, ROW = 30, TOP = 64;

  // ---- folding a conversation --------------------------------------

  // folds are what of a conversation can be closed: a call, over the
  // steps between the request and its answer, and a run of file work on
  // one lifeline, over all but its first step. An entry of the map is
  // the step it hangs on (from 0) with the last step it hides.
  function foldsOf(c) {
    const steps = arr(c.steps), out = new Map();
    for (let n = 0; n < steps.length; n++) {
      const s = steps[n];
      if (s.kind === 'request' && s.to_lane >= 0) {
        let deep = 0;
        for (let k = n + 1; k < steps.length; k++) {
          const r = steps[k];
          if (r.kind === 'request' && r.lane === s.lane && r.to_lane === s.to_lane) { deep++; }
          if (r.kind !== 'response' || r.lane !== s.to_lane || r.to_lane !== s.lane) { continue; }
          if (deep-- > 0) { continue; }
          if (k > n + 1) { out.set(n, { to: k - 1, files: false }); }
          break;
        }
      }
      if (s.kind === 'file' && !(n > 0 && steps[n - 1].kind === 'file' && steps[n - 1].lane === s.lane)) {
        let k = n;
        while (k + 1 < steps.length && steps[k + 1].kind === 'file' && steps[k + 1].lane === s.lane) { k++; }
        if (k - n >= 2) { out.set(n, { to: k, files: true }); }
      }
    }
    return out;
  }

  // shut are, per conversation, the folds that are closed. A long one
  // opens with its file work closed, so the calls can be seen.
  let shut = new Map();
  const LONG = 60;
  function shutOf(c, folds) {
    // Its steps are still coming in: not settled yet.
    if (!arr(c.steps).length) { return new Set(); }
    if (!shut.has(c.id)) {
      const s = new Set();
      if (arr(c.steps).length > LONG) { folds.forEach(function (f, n) { if (f.files) { s.add(n); } }); }
      shut.set(c.id, s);
    }
    return shut.get(c.id);
  }

  // openSteps are the steps to draw. The selected one is never hidden:
  // what covers it opens.
  function openSteps(c, folds, stepNo) {
    const s = shutOf(c, folds), out = [];
    folds.forEach(function (f, n) { if (s.has(n) && stepNo - 1 > n && stepNo - 1 <= f.to) { s.delete(n); } });
    for (let n = 0; n < arr(c.steps).length; n++) {
      out.push(n);
      if (s.has(n) && folds.has(n)) { n = folds.get(n).to; }
    }
    return out;
  }

  function toggleFold(c, n) {
    const s = shutOf(c, foldsOf(c));
    if (!s.delete(n)) { s.add(n); }
    goTo(['conv', c.id, 'step', n + 1], true);
  }

  // foldAtStep opens or closes the fold on step stepNo, or closes the
  // innermost one it is in.
  function foldAtStep(c, stepNo) {
    if (!c || !stepNo) { return; }
    const folds = foldsOf(c);
    let at = folds.has(stepNo - 1) ? stepNo - 1 : -1;
    if (at < 0) { folds.forEach(function (f, n) { if (n < stepNo - 1 && f.to >= stepNo - 1) { at = Math.max(at, n); } }); }
    if (at >= 0) { toggleFold(c, at); }
  }

  function foldSteps(c) {
    if (!c || !arr(c.steps).length) { return; }
    const folds = foldsOf(c), s = shutOf(c, folds);
    if (s.size) { s.clear(); } else { folds.forEach(function (f, n) { s.add(n); }); }
    goTo(['conv', c.id], true);
  }

  // drawnSteps is where each step of the conversation last drawn was.
  let drawnSteps = { id: '', y: new Map() };

  function renderSequence(view, id, stepNo) {
    const c = convByID(id);
    if (!c) { return add(view, el('p', 'empty', 'no conversation ' + id)); }
    add(view, el('h2', '', 'Conversation ' + c.id + ' — ' + c.label + ' (' + c.hops + ' hops)'));
    const exp = el('p', 'muted', ['solid: causal · dashed: time-ordered · dotted: unordered · ']);
    if (/^[0-9]+$/.test(c.id) && !c.sampled) {
      const a = el('a', '', 'static SVG'); a.hidden = revision === -1; a.href = diagram('sequence/' + c.id + '.svg'); exp.appendChild(hint(a, 'v'));
    }
    if (c.sampled) { add(exp, sampleNote(c)); }
    add(view, exp);
    const lanes = arr(c.lifelines), steps = arr(c.steps);
    // Before any fold is looked at: which start closed is settled once.
    if (!steps.length && c.n_steps) { return add(view, el('p', 'empty', 'loading its ' + c.n_steps + ' steps…')); }
    const folds = foldsOf(c), open = openSteps(c, folds, stepNo), closed = shutOf(c, folds);
    // The last lifeline's file notes reach half a lane past it.
    const heads = svg('g', {}), w = (Math.max(1, lanes.length) + 0.5) * LANE;
    heads.appendChild(svg('rect', { x: 0, y: -6, width: w, height: 50 }, 'headback'));
    const row = open.indexOf(stepNo - 1);
    const g = canvas(view, w, TOP + open.length * ROW + 20, 'conv/' + c.id,
      { min: 1, pin: heads, focus: row >= 0 ? TOP + row * ROW + 14 : undefined,
        tools: folds.size ? [button(closed.size ? 'open all calls' : 'close all calls', foldAll, 'Z')] : [] });
    const bottom = TOP + open.length * ROW;
    lanes.forEach(function (l, i) {
      const x = i * LANE + LANE / 2;
      g.appendChild(svg('line', { x1: x, y1: 40, x2: x, y2: bottom }, 'life'));
      heads.appendChild(laneHead(l, i));
    });
    const was = drawnSteps.id === c.id ? drawnSteps.y : null, ys = new Map();
    open.forEach(function (n, r) {
      const fold = folds.get(n), s = seqStep(c, steps[n], n, r, stepNo === n + 1, fold, closed.has(n));
      g.appendChild(s);
      ys.set(n, r);
      if (!was) { if (r < 30) { fade(s, r * 14, -10); } } else if (!was.has(n)) { fade(s, 0, -14); } else if (was.get(n) !== r) { glide(s, 0, (was.get(n) - r) * ROW); }
    });
    drawnSteps = { id: c.id, y: ys };
    g.appendChild(heads);
    add(view, more(c.more_steps, 'steps'));
  }

  // sampleNote says that a conversation is one of the older ones' sample
  // and why it was taken.
  function sampleNote(c) {
    const why = { failed: 'it failed', slow: 'it was slow', spread: 'picked evenly over the run' }[c.sampled] || c.sampled;
    return 'one of the sample of older conversations: ' + why;
  }

  function laneHead(l, i) {
    const x = i * LANE, g = svg('g', {}, 'lanehead' + (l.carrier ? ' carrier' : ''));
    g.appendChild(svg('rect', { x: x + 6, y: 2, width: LANE - 12, height: 38, rx: 3 }));
    g.appendChild(stext(x + LANE / 2, 17, short(l.service, 24), 'middle'));
    g.appendChild(stext(x + LANE / 2, 32, short(l.thread ? l.thread + (l.carrier ? ' (virtual)' : '') : l.host || '', 24), 'middle', 'label'));
    const si = storyIndex(l);
    if (si >= 0) { g.addEventListener('click', function () { location.hash = route(['thread', si]); }); }
    return g;
  }

  const laneKey = function (l) {
    return JSON.stringify([l.service, l.host, l.pid, l.pid_incarnation, l.tid, l.thread, !!l.carrier]);
  };
  const storyAt = new Map();
  arr(M.threads).forEach(function (t, i) { if (!storyAt.has(laneKey(t))) { storyAt.set(laneKey(t), i); } });
  function storyIndex(l) { const i = storyAt.get(laneKey(l)); return i === undefined ? -1 : i; }

  // seqStep draws step n: an arrow between two lifelines, or a file
  // note on its own; the ordering picks the line style. row is where it
  // is drawn; fold is what hangs on it, closed or not.
  function seqStep(c, s, n, row, selected, fold, closed) {
    const y = TOP + row * ROW + 14, x1 = s.lane * LANE + LANE / 2;
    const ord = ['causal', 'time-ordered', 'unordered'].indexOf(s.ordering) >= 0 ? s.ordering : 'unordered';
    const g = svg('g', {}, 'step' + (selected ? ' sel' : ''));
    if (s.to_lane >= 0 && s.kind !== 'file') {
      const x2 = s.to_lane * LANE + LANE / 2;
      g.appendChild(svg('rect', { x: Math.min(x1, x2), y: y - 13, width: Math.max(Math.abs(x2 - x1), 4), height: 18 }, 'hit'));
      g.appendChild(svg('line', { x1: x1, y1: y, x2: x2, y2: y, 'marker-end': 'url(#arrow)' }, 'arrow ' + ord));
      const lbl = (n + 1) + ' ' + short(s.label, 34) + (ord === 'unordered' ? ' ?' : '') +
        (closed ? ' · ' + (fold.to - n) + ' steps inside' : '');
      g.appendChild(stext((x1 + x2) / 2, y - 4, lbl, 'middle'));
    } else {
      const note = svg('g', {}, 'note');
      note.appendChild(svg('rect', { x: x1 + 6, y: y - 12, width: LANE - 20, height: 18, rx: 2 }));
      note.appendChild(stext(x1 + 10, y + 1, closed ? (n + 1) + '–' + (fold.to + 1) + ' ' + (fold.to - n + 1) + ' file steps'
        : (n + 1) + ' ' + short(s.label, 26)));
      g.appendChild(svg('rect', { x: x1 + 6, y: y - 12, width: LANE - 20, height: 18 }, 'hit'));
      g.appendChild(note);
    }
    g.addEventListener('click', function () { location.hash = route(['conv', c.id, 'step', n + 1]); });
    if (fold) {
      const right = s.to_lane >= 0 && s.to_lane < s.lane, x = right ? x1 + 6 : x1 - 20;
      const f = svg('g', {}, 'twist' + (closed ? ' closed' : ''));
      f.appendChild(svg('rect', { x: x, y: y - 9, width: 14, height: 14, rx: 3 }));
      f.appendChild(stext(x + 7, y + 2, closed ? '+' : '−', 'middle'));
      const t = svg('title', {}); t.textContent = closed ? 'open' : 'close'; f.appendChild(t);
      f.addEventListener('click', function (ev) { ev.stopPropagation(); toggleFold(c, n); });
      g.appendChild(f);
    }
    return g;
  }

  function stepDetail(d, id, stepNo) {
    const c = convByID(id);
    if (!c) { return; }
    const s = arr(c.steps)[stepNo - 1];
    if (!s) {
      add(d, [el('h2', '', 'Conversation ' + c.id), kv([['start', c.start], ['entry', c.entry], ['request', c.label],
        ['hops', String(c.hops)], ['services', arr(c.services).join(' → ')]]),
      el('p', 'muted', 'click a step for its Java stack and code')]);
      return;
    }
    // A folded run (count > 1, task vg4): its bytes and latency are sums,
    // its stack and ref its first call's, and each label says so.
    const n = s.count > 1 ? s.count : 0;
    add(d, [el('h2', '', 'Step ' + stepNo + ': ' + s.kind), kv([['label', s.label], ['service', s.service],
      ['host', s.host], ['thread', s.thread ? s.thread + (s.carrier ? ' (virtual, on its carrier)' : '') : 'untraced'],
      ['to', s.to], [n ? 'bytes (' + n + ' calls)' : 'bytes', s.bytes ? String(s.bytes) : ''],
      [n ? 'latency (sum of ' + n + ' calls)' : 'latency', s.latency_ns ? dur(s.latency_ns) : ''],
      ['ordering', s.ordering], ['hop', s.hop]])]);
    add(d, el('h3', '', n ? 'Java stack (first call)' : 'Java stack (top first)'));
    if (arr(s.stack).length) { stackList(d, s); } else { add(d, el('p', 'empty', 'no Java frames')); }
    const peer = arr(c.lifelines)[s.to_lane];
    const si = storyIndex(arr(c.lifelines)[s.lane] || {}), pi = peer ? storyIndex(peer) : -1;
    add(d, el('p', '', [si >= 0 ? link(['thread', si], 'this thread’s story') : null,
      pi >= 0 ? ' · ' : null, pi >= 0 ? link(['thread', pi], 'peer thread’s story') : null]));
    if (s.ref) { refBox(d, s.ref, n ? 'raw event (first of ' + n + ')' : 'raw event', 'y'); }
    if (n && s.run_query) {
      add(d, kv([['last ref', s.last_ref]]));
      cmdBox(d, 'every call of the run', clean(s.run_query), 'Y');
    }
  }

  // refBox shows the query command for the raw event: the static site
  // cannot run a query (docs/visualization.md "Detail on demand").
  function refBox(d, ref, title, key) {
    cmdBox(d, title, 'iormeshctl query -ref ' + shellQuote(clean(ref)), key);
  }

  // cmdBox shows a ready-made command under title with a copy button. A
  // folded run's query comes quoted from the model (viewmodel
  // runQuery: escaped globs, inert shell words, printable runes only,
  // so clean leaves it unchanged).
  function cmdBox(d, title, cmd, key) {
    const pre = el('pre', 'cmd', cmd);
    const msg = el('span', 'muted');
    add(d, [el('h3', '', title), pre, button('copy', function () { copy(cmd, pre, msg); }, key), ' ', msg]);
  }

  // shellQuote makes a ref one inert shell word: the command is meant to
  // be pasted into a shell, and the ref came from a server. clean has
  // already made control characters visible text.
  function shellQuote(s) {
    return /^[A-Za-z0-9._\/:@+=-]+$/.test(s) ? s : "'" + s.replace(/'/g, "'\\''") + "'";
  }

  // copy uses the clipboard when the browser grants it from file://,
  // else selects the text for Ctrl+C; a refusal never becomes a
  // console error.
  function copy(text, node, msg) {
    const select = function () {
      const r = document.createRange(); r.selectNodeContents(node);
      const sel = window.getSelection(); sel.removeAllRanges(); sel.addRange(r);
      msg.textContent = 'selected — press Ctrl+C';
    };
    try {
      if (!navigator.clipboard) { select(); return; }
      navigator.clipboard.writeText(text).then(function () { msg.textContent = 'copied'; }, select);
    } catch (e) {
      select();
    }
  }

  // ---- threads, processes, health -----------------------------------

  function laneName(t) {
    return t.service + ' / ' + (t.thread || '?') + (t.carrier ? ' (virtual)' : '');
  }

  function renderThreads(view) {
    const ts = arr(M.threads);
    bigList(view, {
      key: 'threads', n: ts.length, by: 'service', cols: ['service / thread', 'host', 'pid', 'tid', 'entries'],
      title: function (n) { return 'Threads — ' + n + ' of ' + ts.length + ' shown'; },
      test: function (i) { return storyShown(ts[i]); },
      group: function (i) { return ts[i].service; },
      cells: function (i) {
        const t = ts[i];
        return [link(['thread', i], laneName(t)), t.host || '', String(t.pid || ''), String(t.tid || ''),
          String((t.n_entries || 0) + (t.more_entries || 0))];
      },
    });
  }

  function renderThread(view, i) {
    const t = arr(M.threads)[i];
    if (!t) { return add(view, el('p', 'empty', 'no such thread')); }
    add(view, [el('h2', '', laneName(t)), el('p', 'muted', (t.host || '') + ' pid ' + t.pid + ' tid ' + t.tid +
      ' — ordered by this host’s clock only')]);
    add(view, more(t.more_entries, 'older entries'));
    add(view, table(['#', 'ordering', 'act', 'what', 'peer', 'step'], arr(t.entries).map(function (e, n) {
      return { cells: [String(n + 1), e.ordering, e.act, short(e.label, 60), e.peer || '',
        link(['conv', e.conversation, 'step', e.step], e.conversation + '/' + e.step)] };
    })));
    if (t.carrier) { add(view, el('p', 'warn', 'a virtual thread’s I/O named by its carrier: never causal')); }
  }

  function renderProcs(view) {
    const ps = arr(M.processes);
    bigList(view, {
      key: 'procs', n: ps.length, by: 'host', cols: ['host pid', 'comm', 'app', 'service', 'incarnations', 'threads', 'files', 'sockets'],
      title: function (n) { return 'Processes — ' + n + ' of ' + ps.length + ' shown'; },
      extra: partial(M.untracked),
      test: function (i) { return procShown(ps[i]); },
      group: function (i) { return ps[i].host; },
      sum: function (is) { return num(is.reduce(function (n, i) { return n + ps[i].events; }, 0)) + ' events'; },
      cells: function (i) {
        const p = ps[i];
        return [link(['proc', i], p.host + ' ' + p.pid), p.comm, p.app || '', p.service || '',
          String(p.incarnations > 1 ? p.incarnations + ' (restart)' : 1), String(p.n_threads), String(p.n_files), String(p.n_sockets)];
      },
      after: more(M.more_processes, 'processes'),
    });
  }

  // containerLabel is viewmodel.ContainerLabel (task jk4): "NAME (ID12)"
  // when the pod's container map names the container, the whole id when
  // it does not, '' outside a container.
  function containerLabel(p) {
    if (!p.container_id) { return ''; }
    if (!p.container) { return p.container_id; }
    return p.container + ' (' + p.container_id.slice(0, 12) + ')';
  }

  function renderProc(view, i) {
    const p = arr(M.processes)[i];
    if (!p) { return add(view, el('p', 'empty', 'no such process')); }
    add(view, [el('h2', '', p.host + ' pid ' + p.pid + ' ' + (p.comm || '')), kv([['fqdn', p.fqdn],
      ['project', p.project], ['container', containerLabel(p)], ['app', p.app], ['service', p.service],
      ['serves', arr(p.serves).join(', ')],
      ['incarnation', String(p.pid_incarnation) + ' of ' + p.incarnations], ['events', String(p.events)],
      ['java events', String(p.java_events)], ['language', p.language || ''],
      ['events with code', p.code_events ? String(p.code_events) : '']])]);
    if (arr(p.code).length) {
      add(view, [el('h3', '', 'code behind the I/O'),
        p.n_calls ? el('p', '', button('its call tree and source', function () { location.hash = route(['code', i]); }, 'e')) : null, table(['method or function', 'events', 'bytes'],
        arr(p.code).map(function (c) { const k = frameIndex(p.project, c.name);
          return { cells: [k >= 0 ? link(['source', k], c.name) : c.name, String(c.events), String(c.bytes)] };; })),
      more(p.more_code, 'methods or functions')]);
    }
    add(view, [el('h3', '', 'threads'), table(['name', 'tid', 'events', 'bytes', 'calls', 'carried (virtual threads)'],
      arr(p.threads).map(function (t) {
        return { cells: [t.name, String(t.tid), String(t.events), String(t.bytes), String(t.calls),
          t.carried || t.carried_calls ? t.carried + ' events, ' + t.carried_calls + ' calls' : ''] };
      })), more(p.more_threads, 'threads')]);
    add(view, [el('h3', '', 'files'), table(['path', 'read', 'written', 'ops', 'by'], arr(p.files).map(function (f) {
      return { cells: [f.path, String(f.read_bytes), String(f.write_bytes), arr(f.ops).join(', ') + (f.more_ops ? ' +' + f.more_ops : ''),
        arr(f.by).join(', ')] };
    })), more(p.more_files, 'files')]);
    add(view, [el('h3', '', 'sockets'), table(['conn', 'fd', 'role', 'local → remote', 'service', 'peer', 'sent', 'received', 'requests'],
      arr(p.sockets).map(socketRow)), more(p.more_sockets, 'sockets')]);
  }

  function socketRow(s) {
    const si = serviceIndex(s.service);
    return { cells: [s.id, s.fd >= 0 ? String(s.fd) : '-', s.role, peerDetail(s.local || '-') + ' → ' + peerDetail(s.remote || '-'),
      si >= 0 ? link(['mesh', 'svc', si], peerLabel(s.service)) : peerLabel(s.service || '-'),
      s.peer_state === 'traced' ? arr(s.peers).join(', ') : 'untraced', String(s.sent_bytes), String(s.recv_bytes),
      String(s.requests)] };
  }

  function renderHealth(view) {
    const h = M.health || {}, r = M.run || {};
    add(view, [el('h2', '', 'Health — what the run could not see'), el('div', 'tiles', [tile('lost records', h.lost),
      tile('skipped BPF runs', h.skipped_runs), tile('unattributed calls', h.unattributed),
      tile('attach gap', h.attach_gap), tile('requests cut', h.requests_cut),
      el('div', 'tile', [el('b', '', (r.fused_conns || 0) + ' / ' + (r.unresolved_conns || 0)),
        'fused / unresolved conns'])])]);
    add(view, [el('h3', '', 'sessions'), table(['project', 'host', 'fqdn', 'id', 'segments', 'events', 'first', 'last', 'end'],
      arr(h.sessions).map(function (s) {
        return { cells: [s.project, live ? live.host(s.host, s.project) : s.host, s.fqdn, s.id, String(s.segments), String(s.events), s.first, s.last,
          s.end || 'no end recorded (running, or cut short)'] };
      }))]);
    add(view, [el('h3', '', 'clock bounds'), table(['host A', 'host B', 'windows', 'empty', 'one-sided', 'width'],
      arr(h.clocks).map(function (c) {
        return { cells: [c.host_a, c.host_b, String(c.windows), String(c.empty), String(c.one_sided),
          c.max_width_ns ? dur(c.min_width_ns) + '–' + dur(c.max_width_ns) : 'none'] };
      }))]);
    add(view, [el('h3', '', 'bad segments (left out)'), table(['segment', 'error'], arr(h.bad_segments).map(function (b) {
      return { cells: [b.name, b.error] };
    })), el('h3', '', 'ignored store entries'), list(arr(h.ignored))]);
    // Only a build with a route map has flags; a routeless run's health
    // screen stays as it was.
    const fs = arr(h.route_flags);
    if (fs.length) {
      add(view, [el('h3', '', 'route flags (route map vs traces)'), table(['kind', 'subject', 'detail', 'conns'],
        fs.map(function (f, i) {
          return { cells: [link(['mesh', 'flag', i], f.kind), f.subject, f.detail, f.conns ? String(f.conns) : '-'] };
        }))]);
    }
  }

  // ---- code: call trees and source ---------------------------------

  // A process's calls (viewmodel Call) are its call tree in reading
  // order: what a function called follows it, one deeper. F are the
  // functions they point into, M.sources the files of the operator's own
  // copy of the source that those are in (decision #92).
  let F = arr(M.functions);
  const frameKey = function (project, text) { return project + '\u0000' + text; };
  let frameAt = new Map(F.map(function (f, i) { return [frameKey(f.project, f.text), i]; }));
  function frameIndex(project, text) { const i = frameAt.get(frameKey(project, text)); return i === undefined ? -1 : i; }
  function projectOf(ref) { return String(ref || '').split('/')[0]; }

  const code = {
    whole: new Set(),    // the processes whose tree is drawn from its first row
    runtime: false,      // the language's own code is listed too
    shut: new Map(),     // process → the calls closed in its tree
    span: new Map(),     // function → the lines its file is open at
  };
  // picker selects the call of a row in the tree on the screen.
  let picker = null;

  // ownCalls lists the calls to show, each {at, depth, did, more}: all,
  // or without the language's own, as viewmodel.OwnCalls does.
  function ownCalls(calls) {
    const own = [], out = [], up = [];
    if (code.runtime) { return calls.map(function (c, i) { return { at: i, depth: c.d, did: arr(c.did), more: c.more_did }; }); }
    for (let i = calls.length - 1; i >= 0; i--) {
      own[i] = own[i] || !F[calls[i].f].runtime;
      const p = own[i] ? callerOf(calls, i) : -1;
      if (p >= 0) { own[p] = true; }
    }
    calls.forEach(function (c, i) {
      while (up.length && calls[up[up.length - 1].at].d >= c.d) { up.pop(); }
      const above = up[up.length - 1];
      if (F[c.f].runtime && (above || own[i])) {
        if (above) {
          arr(c.did).forEach(function (x) { if (above.did.indexOf(x) < 0) { above.did.push(x); } });
          above.more = above.more || c.more_did;
        }
        return;
      }
      const x = { at: i, depth: up.length, did: arr(c.did).slice(), more: c.more_did };
      up.push(x); out.push(x);
    });
    return out;
  }

  function callerOf(calls, i) {
    for (let j = i - 1; j >= 0; j--) { if (calls[j].d < calls[i].d) { return j; } }
    return -1;
  }

  function calledBy(calls, i) {
    const out = [];
    for (let j = i + 1; j < calls.length && calls[j].d > calls[i].d; j++) { if (calls[j].d === calls[i].d + 1) { out.push(j); } }
    return out;
  }

  function didText(did, more) { return did.join(', ') + (more ? ', …' : ''); }

  const NOCODE = 'no call stacks: register the project with -java (Java) or -stacks (Go, Rust, C, C++, Python, Ruby, Bash) and deploy it';
  const NOSOURCE = 'no source: name its directories on this machine with “iormeshctl source -project P DIR”, then build';

  function renderCode(view) {
    const ps = arr(M.processes), is = ps.map(function (p, i) { return i; }).filter(function (i) { return ps[i].n_calls > 0; })
      .sort(function (a, b) { return (ps[b].n_sourced > 0) - (ps[a].n_sourced > 0) || a - b; });
    if (!is.length) { add(view, [el('h2', '', 'Code'), el('p', 'empty', NOCODE)]); return; }
    bigList(view, {
      key: 'code', n: is.length, by: 'host', cols: ['process', 'service', 'language', 'source', 'busiest functions', 'events'],
      title: function (n) { return 'Code — the calls behind the I/O of ' + n + ' of ' + is.length + ' processes'; },
      extra: arr(M.sources).length ? null : el('p', 'muted', NOSOURCE),
      test: function (k) {
        const p = ps[is[k]];
        if (filter.host && p.host !== filter.host) { return false; }
        return procShown(p) || arr(p.calls).some(function (c) { return hit([F[c.f].text]); });
      },
      group: function (k) { return ps[is[k]].host; },
      cells: function (k) {
        const p = ps[is[k]];
        return [link(['code', is[k]], p.host + ' ' + p.comm + '[' + p.pid + ']'), p.service || '', p.language || (p.java_events ? 'java' : ''),
          p.n_sourced ? 'here' : '',
          short(arr(p.code).slice(0, 3).map(function (c) { return c.name; }).join(', '), 90), num(p.events)];
      },
    });
  }

  // renderCalls is one process's tree, a function a row.
  function renderCalls(view, d, i, node) {
    const p = arr(M.processes)[i];
    if (!p) { add(d, el('p', 'empty', 'no such process')); return; }
    const calls = arr(p.calls), shut = shutCalls(i);
    if (!calls.length) { add(view, el('p', 'empty', NOCODE)); return; }
    if (calls[node] && F[calls[node].f].runtime && !ownCalls(calls).some(function (c) { return c.at === node; })) { code.runtime = true; }
    let list = ownCalls(calls);
    const sum = list.filter(function (c) { return c.depth === 0; }).reduce(function (n, c) { return n + calls[c.at].events; }, 0);
    list = searched(list, calls);
    add(view, [el('h2', '', 'Calls of ' + p.host + ' ' + p.comm + '[' + p.pid + ']'),
      el('p', 'muted', num(sum) + ' of ' + num(p.events) + ' events, by the functions they were made from: each calls those below it'),
      arr(M.sources).length ? null : el('p', 'muted', NOSOURCE),
      el('div', 'toolbar', [button((code.runtime ? 'hide' : 'show') + ' the language’s own code', function () { code.runtime = !code.runtime; goTo(here(), true); placeCursor(); }, 'i'),
        button('open or close all', foldAll, 'Z'), hint(link(['proc', i], 'the process'), 'p')])]);
    const t = el('table', 'calls'), rows = [];
    let under = -1; // the depth below which a closed call hides its own
    list.forEach(function (c, k) {
      if (under >= 0 && c.depth > under) { return; }
      const kids = k + 1 < list.length && list[k + 1].depth > c.depth;
      under = kids && shut.has(c.at) ? c.depth : -1;
      rows.push({ c: c, kids: kids });
    });
    t.appendChild(el('tr', '', ['function', 'events', 'bytes', 'did'].map(function (h) { return el('th', '', h); })));
    const at = rows.findIndex(function (r) { return r.c.at === node; });
    const wide = function (b) { const td = el('td', '', b); td.colSpan = 4; return el('tr', 'grow', td); };
    // Far down a long tree, the rows from shortly above the call on.
    const from = at > 300 && !code.whole.has(i) ? at - 100 : 0;
    if (from) { t.appendChild(wide(button('the ' + from + ' functions above', function () { code.whole.add(i); goTo(here(), true); placeCursor(); }))); }
    grow(t, rows.length - from, Math.max(200, at - from + 40), function (k) { return callRow(i, calls, rows[from + k], node, shut); }, wide);
    t.addEventListener('click', function (ev) {
      const r = ev.target.closest('tr[data-call]');
      if (!r || ev.target.closest('button') || ev.ctrlKey || ev.metaKey || ev.shiftKey) { return; }
      ev.preventDefault();
      picker(r);
    });
    add(view, [t, rows.length ? null : el('p', 'empty', 'no function matches the filter'), more(p.more_stacks, 'call stacks, the rarest'),
      more(p.unlisted_stack_events, 'events of further call stacks')]);
    picker = function (r) {
      const n = Number(r.dataset.call);
      for (const x of t.querySelectorAll('tr.sel')) { x.classList.remove('sel'); }
      r.classList.add('sel');
      const parts = ['code', String(i), String(n)];
      if (here().join('/') === parts.join('/') && d.firstChild) { return; }
      pendingHash = route(parts);
      clearTimeout(syncTimer); syncTimer = setTimeout(syncURL, 150);
      d.replaceChildren(); d.scrollTop = 0;
      callDetail(d, i, n); foldable(d);
    };
    callDetail(d, i, node);
  }

  function shutCalls(i) {
    if (!code.shut.has(i)) { code.shut.set(i, new Set()); }
    return code.shut.get(i);
  }

  // searched keeps the calls the filter's text is in, and their callers.
  function searched(list, calls) {
    if (!filter.text) { return list; }
    const keep = new Set();
    for (let k = list.length - 1; k >= 0; k--) {
      const c = list[k];
      if (keep.has(c) || hit([F[calls[c.at].f].text, F[calls[c.at].f].file].concat(c.did))) {
        keep.add(c);
        for (let j = k - 1; j >= 0; j--) { if (list[j].depth < c.depth) { keep.add(list[j]); break; } }
      }
    }
    return list.filter(function (c) { return keep.has(c); });
  }

  function callRow(i, calls, r, node, shut) {
    const c = calls[r.c.at], f = F[c.f], cell = el('td', 'fn');
    cell.style.paddingLeft = (8 + Math.min(r.c.depth, 40) * 16) + 'px';
    const open = !shut.has(r.c.at), turn = button('', function () { toggleCall(i, r.c.at); });
    turn.className = 'fold';
    turn.setAttribute('aria-label', open ? 'close' : 'open');
    turn.setAttribute('aria-expanded', String(open));
    add(turn, el('span', 'turn' + (open ? ' open' : ''), '▸'));
    add(cell, [r.kids ? turn : el('span', 'leaf', '·'), ' ']);
    const a = link(['code', i, r.c.at], shortName(f));
    if (f.runtime) { a.className = 'runtime'; }
    add(cell, [a, el('span', 'muted', ' ' + placeOf(f))]);
    const tr = el('tr', r.c.at === node ? 'sel' : '', [cell, el('td', '', num(c.events)), el('td', '', num(c.bytes)),
      el('td', 'did', short(didText(r.c.did, r.c.more), 90))]);
    tr.dataset.call = r.c.at;
    cell.title = f.text; tr.lastChild.title = didText(r.c.did, r.c.more);
    return tr;
  }

  // shortName is a function without the directories or packages before its
  // class, which the details have.
  function shortName(f) {
    const n = String(f.name || f.text);
    if (f.lang === 'java') { return n.slice(n.lastIndexOf('.', n.indexOf('#')) + 1); }
    return f.lang === 'go' ? n.slice(n.lastIndexOf('/') + 1) : n;
  }

  function placeOf(f) { return f.file ? f.file.slice(f.file.lastIndexOf('/') + 1) + (f.line ? ':' + f.line : '') : ''; }

  function toggleCall(i, at) {
    const s = shutCalls(i);
    if (!s.delete(at)) { s.add(at); }
    goTo(['code', i, at], true);
    placeCursor();
  }

  function foldCalls(i) {
    const s = shutCalls(i), calls = arr((arr(M.processes)[i] || {}).calls);
    if (s.size) { s.clear(); } else { calls.forEach(function (c, k) { if (calls[k + 1] && calls[k + 1].d > c.d) { s.add(k); } }); }
    goTo(['code', i], true);
    placeCursor();
  }

  // callDetail is the function of a call: its source, the stack it was
  // called through, and what it called.
  function callDetail(d, i, node) {
    const calls = arr((arr(M.processes)[i] || {}).calls), c = calls[node];
    if (!c) { add(d, el('p', 'muted', 'pick a function for its source, its callers and what it called')); return; }
    const f = F[c.f];
    functionHead(d, f, [['events', String(c.events) + ' in it and all it called'], ['bytes', String(c.bytes)], ['did here', didText(arr(c.did), c.more_did)]]);
    sourceBox(d, c.f);
    const stack = [];
    for (let j = callerOf(calls, node); j >= 0; j = callerOf(calls, j)) { stack.push(j); }
    const nodeLink = function (j) { return frameLink(F[calls[j].f], ['code', i, j]); };
    add(d, [el('h3', '', 'called from (innermost first)'), stack.length ? list(stack.map(nodeLink)) : el('p', 'empty',
      f.lang === 'java' ? 'no caller recorded: the Java agent keeps the 10 innermost frames' : 'nothing: the program starts here')]);
    const kids = calledBy(calls, node);
    add(d, [el('h3', '', 'called'), kids.length ? list(kids.map(nodeLink)) : el('p', 'empty', 'nothing further: the system call is made here')]);
    methodBox(d, f);
  }

  function frameLink(f, parts) { const a = link(parts, f.text); if (f.runtime) { a.className = 'runtime'; } return a; }

  function functionHead(d, f, pairs) {
    add(d, [el('h2', '', f.name || f.text), kv([['at', f.file ? f.file + (f.line ? ':' + f.line : '') : ''],
      ['language', f.lang ? f.lang + (f.runtime ? ', its own code' : '') : '']].concat(pairs))]);
  }

  // methodBox is the query for the events a function made.
  function methodBox(d, f) {
    const glob = String(f.text).replace(/[\[\\]/g, '\\$&');
    cmdBox(d, 'its raw events', 'iormeshctl query -project ' + shellQuote(clean(f.project)) + ' -method ' + shellQuote(clean(glob)) + ' -frames', 'y');
  }

  // sourceNote is viewmodel.SourceNote: what to know of a function's
  // source before reading it, '' when nothing.
  function sourceNote(f) {
    const s = arr(M.sources)[f.source - 1];
    if (!f.source) {
      return !f.file ? 'the program does not say where this function’s source is' : !arr(M.sources).length ? NOSOURCE
        : 'its file is not among the project’s source directories (iormeshctl source)';
    }
    if (!s || !arr(s.lines).length) { return 'the file is too large to show here'; }
    return f.from ? '' : 'this copy has no such function at that line: what ran was likely another version';
  }

  // sourceBox shows the function itself, and the way to its whole file.
  function sourceBox(d, k) {
    const f = F[k], s = arr(M.sources)[f.source - 1], note = sourceNote(f);
    add(d, el('h3', '', 'source'));
    if (note) { add(d, el('p', f.source ? 'warn' : 'empty', note)); }
    if (!s || !arr(s.lines).length) { return; }
    const near = function (n) { return Math.max(1, Math.min(s.lines.length, n)); };
    // A long function is shown around the line; e has all of it.
    const from = f.from || near(f.line - 10), to = f.to || near(f.line + 10), long = to - from > 160;
    const a = long ? Math.max(from, f.line - 60) : from, b = long ? Math.min(to, f.line + 60) : to;
    add(d, [el('p', '', [button('whole file', function () { location.hash = route(['source', k]); }, 'e'), ' ',
      el('span', 'muted', s.path + (long ? ' · lines ' + a + '–' + b + ' of the function’s ' + from + '–' + to : ''))]),
    sourceTable(s, f, a, b, function (n) { return n === f.line ? 'sel' : ''; })]);
  }

  // sourceTable is lines a to b of a file; cls gives a line's class, and
  // mark, if any, what stands behind its number.
  function sourceTable(s, f, a, b, cls, mark) {
    const t = el('table', 'source'), paint = painter(f.lang);
    for (let n = a; n <= b; n++) {
      const text = el('td', 'line');
      paint(s.lines[n - 1]).forEach(function (p) { add(text, p[0] ? el('span', p[0], p[1]) : p[1]); });
      const tr = el('tr', cls(n), [el('td', 'no', [String(n), mark ? mark(n) : null]), text]);
      tr.dataset.line = n;
      t.appendChild(tr);
    }
    return el('div', 'code', t);
  }

  const WORDS = new Set(('and as assert async await begin break case catch chan class const continue def default defer do done elif else elsif end ' +
    'ensure enum esac except extends extern false fi final finally fn for from func function go goto if impl implements import in interface let ' +
    'local loop match mod module mut namespace new nil None not null of or package pass pub public private protected raise range rescue return self ' +
    'select self static struct super switch template then this throw throws trait true True False try type typedef union unless until use using ' +
    'var virtual void when where while with yield').split(' '));

  // painter cuts lines into [class, text] pieces: comments, strings and
  // words of the language. It goes by eye, not by grammar.
  function painter(lang) {
    const hash = ['python', 'ruby', 'bash'].indexOf(lang) >= 0;
    const quote = hash ? "'(?:[^'\\\\]|\\\\.)*'" : "'(?:[^'\\\\]|\\\\.[^']*)'";
    const re = new RegExp((hash ? '(^#.*|\\s#.*)' : '(\\/\\/.*|\\/\\*.*?(?:\\*\\/|$))') + '|("(?:[^"\\\\]|\\\\.)*"|`[^`]*`|' + quote + ')|([A-Za-z_]\\w*)', 'g');
    let inside = false; // a comment over several lines
    return function (line) {
      line = String(line).replace(/\t/g, '    ');
      const out = [];
      let at = 0;
      if (inside) {
        const end = line.indexOf('*/');
        if (end < 0) { return [['rem', line]]; }
        inside = false; at = end + 2;
        out.push(['rem', line.slice(0, at)]);
      }
      re.lastIndex = at;
      for (let m = re.exec(line); m; m = re.exec(line)) {
        const cls = m[1] ? 'rem' : m[2] ? 'str' : WORDS.has(m[3]) ? 'word' : '';
        if (!cls) { continue; }
        if (m.index > at) { out.push(['', line.slice(at, m.index)]); }
        out.push([cls, m[0]]);
        at = m.index + m[0].length;
        if (m[1] && !hash && m[1].slice(0, 2) === '/*' && m[1].slice(-2) !== '*/') { inside = true; }
      }
      if (at < line.length) { out.push(['', line.slice(at)]); }
      return out;
    };
  }

  // renderSource is a function's whole file, the traced lines marked: each
  // leads to the function that was there.
  const SPAN = 150;
  function renderSource(view, d, k) {
    const f = F[k];
    if (!f) { add(d, el('p', 'empty', 'no such function')); return; }
    const s = arr(M.sources)[f.source - 1], note = sourceNote(f);
    functionHead(d, f, []);
    usesOf(d, k);
    if (s) {
      const here = F.map(function (x, i) { return i; }).filter(function (i) { return F[i].source === f.source && i !== k; });
      here.sort(function (a, b) { return (F[a].line || 0) - (F[b].line || 0); });
      add(d, [el('h3', '', 'also traced in this file'), longList(here.length, function (i) { return frameLink(F[here[i]], ['source', here[i]]); })]);
    }
    methodBox(d, f);
    add(view, [el('h2', '', s ? s.path : f.text), note ? el('p', s ? 'warn' : 'empty', note) : null]);
    const n = s ? arr(s.lines).length : 0;
    if (!n) { return; }
    const traced = new Map();
    F.forEach(function (x, i) { if (x.source === f.source && x.line && (i === k || !traced.has(x.line) || x.line !== f.line)) { traced.set(x.line, i); } });
    const line = f.line || f.from || 1;
    const span = code.span.get(k) || [Math.max(1, Math.min(f.from || line, line) - 20), Math.min(n, Math.max(Math.min(f.to || line, line + 2 * SPAN), line) + SPAN)];
    const widen = function (a, b, keep) {
      code.span.set(k, [a, b]);
      goTo(['source', k], true);
      const r = document.querySelector('#view tr[data-line="' + keep + '"]');
      if (r) { r.scrollIntoView({ block: 'center' }); }
    };
    const a = span[0], b = span[1];
    add(view, [a > 1 ? el('p', '', button('the ' + Math.min(SPAN * 2, a - 1) + ' lines above', function () { widen(Math.max(1, a - SPAN * 2), b, a); }, '{')) : null,
      sourceTable(s, f, a, b, function (i) {
        return (i === f.line ? 'sel ' : '') + (traced.has(i) ? 'traced ' : '') + (i >= f.from && i <= f.to ? 'own' : '');
      }, function (i) {
        const x = traced.get(i);
        if (x === undefined) { return null; }
        const l = link(['source', x], '●');
        l.title = F[x].text; l.setAttribute('aria-label', F[x].text);
        return l;
      }),
      b < n ? el('p', '', button('the ' + Math.min(SPAN * 2, n - b) + ' lines below', function () { widen(a, Math.min(n, b + SPAN * 2), b); }, '}')) : null]);
  }

  // usesOf lists where a function was called from and what it called, over
  // all processes.
  function usesOf(d, k) {
    const from = new Set(), to = new Set(), seen = new Set();
    const ps = arr(M.processes);
    const search = function (title, each) {
      add(d, [el('h3', '', title), slowList(ps.length, function (i) {
        if (!ps[i].n_calls || ps[i].project !== F[k].project) { return []; }
        const calls = arr(ps[i].calls), out = [];
        calls.forEach(function (c, j) { if (c.f === k) { each(calls, j, i, out); } });
        return out;
      })]);
    };
    const once = function (set, g, out) {
      if (!set.has(g)) { set.add(g); out.push(function () { return frameLink(F[g], ['source', g]); }); }
    };
    search('called from', function (calls, j, i, out) { const p = callerOf(calls, j); if (p >= 0) { once(from, calls[p].f, out); } });
    search('called', function (calls, j, i, out) { calledBy(calls, j).forEach(function (x) { once(to, calls[x].f, out); }); });
    search('in the call trees of', function (calls, j, i, out) {
      if (seen.has(i)) { return; }
      seen.add(i);
      out.push(function () { return link(['code', i, j], ps[i].host + ' ' + ps[i].comm + '[' + ps[i].pid + ']'); });
    });
  }

  // stackList is a step's stack, each frame whose code is known leading
  // to it, and the source of the innermost of the program's own.
  function stackList(d, s) {
    const project = projectOf(s.ref), at = arr(s.stack).map(function (t) { return frameIndex(project, t); });
    add(d, el('ol', '', arr(s.stack).map(function (t, i) { return el('li', '', at[i] < 0 ? t : frameLink(F[at[i]], ['source', at[i]])); })));
    const own = at.find(function (i) { return i >= 0 && F[i].source && !F[i].runtime; });
    if (own !== undefined) { sourceBox(d, own); }
  }

  // ---- long lists --------------------------------------------------

  // A list of the run can have thousands of rows. bigList has the table
  // hold only those near the window, tests the filter in slices between
  // which the browser stays alive, and folds the rows into groups. st is
  // what a list keeps from one look to the next.
  const CHUNK = 40, FOLD = 40;
  let listState = {};
  let lister = null; // the big list on the screen, null when there is none

  // bigList shows spec's rows: n of them, test(i) says whether the
  // filter keeps row i, cells(i) are its cells, group(i) its group;
  // title(shown) is the heading.
  function bigList(view, spec) {
    const st = listState[spec.key] = listState[spec.key] || { by: null, turned: new Set(), scroll: 0, filter: '' };
    const head = el('h2'), tools = el('div', 'toolbar'), t = el('table', 'big'), found = [], shown = new Map();
    const above = el('tbody'), below = el('tbody'), top = el('td'), bottom = el('td');
    let flat = [], heights = [], at = 0, timer = 0, widths = false, dead = false;
    const isGrouped = function () { return st.by === null ? spec.n > FOLD : st.by; };
    // A list that is searched, or left short, opens its groups: the rows are the
    // answer. turned holds the groups turned against that.
    const openByDefault = function () { return !!filter.text || (at >= spec.n && found.length <= FOLD); };
    const isOpen = function (g) { return st.turned.has(g) !== openByDefault(); };
    const now = JSON.stringify(filter);
    if (st.filter !== now) { st.filter = now; st.scroll = 0; st.turned.clear(); }

    for (const p of [[above, top], [below, bottom]]) { p[1].colSpan = spec.cols.length; p[0].className = 'pad'; add(p[0], el('tr', '', p[1])); }
    add(t, [el('thead', '', el('tr', '', spec.cols.map(function (c) { return el('th', '', c); }))), above, below]);

    // arrange lists the rows as they are folded now, and drops the drawn
    // chunks from the first that changed.
    const arrange = function () {
      const next = [];
      if (isGrouped()) {
        const groups = new Map();
        found.forEach(function (i) {
          const g = spec.group(i);
          if (!groups.has(g)) { groups.set(g, []); }
          groups.get(g).push(i);
        });
        const one = groups.size === 1;
        groups.forEach(function (is, g) {
          next.push({ g: g, is: is, open: one || isOpen(g) });
          if (one || isOpen(g)) { is.forEach(function (i) { next.push({ i: i, in: g }); }); }
        });
      } else { found.forEach(function (i) { next.push({ i: i }); }); }
      let same = 0;
      const like = function (a, b) { return a && b && a.i === b.i && a.g === b.g && a.open === b.open && (!a.is || a.is.length === b.is.length); };
      while (same < flat.length && like(flat[same], next[same])) { same++; }
      const from = Math.floor(same / CHUNK);
      if (same < flat.length || next.length > flat.length) {
        shown.forEach(function (b, c) { if (c >= from) { b.remove(); shown.delete(c); } });
      }
      heights.length = Math.min(heights.length, from);
      flat = next;
    };

    const rowOf = function (pos) {
      const r = flat[pos];
      let tr;
      if (r.is) {
        const b = button('', function () { toggle(r.g); });
        add(b, [el('span', 'turn' + (r.open ? ' open' : ''), '▸'), ' ' + short(r.g, 90)]);
        b.setAttribute('aria-expanded', String(r.open));
        const c = el('td', '', [b, el('span', 'muted', ' ' + r.is.length + (spec.sum ? ' · ' + spec.sum(r.is) : ''))]);
        c.colSpan = spec.cols.length;
        tr = el('tr', 'group', c);
      } else {
        tr = el('tr', r.in === undefined ? '' : 'in', spec.cells(r.i).map(function (c) { return el('td', '', c); }));
      }
      tr.dataset.pos = pos;
      return tr;
    };

    const chunks = function () { return Math.ceil(flat.length / CHUNK); };
    const rowsIn = function (c) { return Math.min(CHUNK, flat.length - c * CHUNK); };
    // height is a chunk's, measured once it was drawn.
    const height = function (c) { return heights[c] || rowsIn(c) * 30; };
    const before = function (c) { let h = 0; for (let k = 0; k < c; k++) { h += height(k); } return h; };

    // draw has the chunks near the window in the table, and pads it for
    // the others.
    const draw = function () {
      if (dead) { return; }
      const y0 = -above.getBoundingClientRect().top - 500, y1 = y0 + window.innerHeight + 1000;
      let y = 0, first = -1, last = -1;
      for (let c = 0; c < chunks(); c++) {
        const h = height(c);
        if (y + h >= y0 && y <= y1) { if (first < 0) { first = c; } last = c; }
        y += h;
      }
      if (first < 0) { first = Math.max(0, chunks() - 1); last = chunks() - 1; }
      const focus = document.activeElement.closest('tr[data-pos]');
      const held = focus && t.contains(focus) ? Math.floor(focus.dataset.pos / CHUNK) : -1;
      shown.forEach(function (b, c) { if ((c < first || c > last) && c !== held) { b.remove(); shown.delete(c); } });
      if (held >= 0) { first = Math.min(first, held); last = Math.max(last, held); }
      if (last - first > 12) { last = first + 12; }
      for (let c = first; c <= last; c++) {
        if (shown.has(c)) { continue; }
        const b = el('tbody', 'rows');
        for (let pos = c * CHUNK; pos < c * CHUNK + rowsIn(c); pos++) { b.appendChild(rowOf(pos)); }
        let next = below;
        shown.forEach(function (n, k) { if (k > c && (next === below || k < next.dataset.c)) { next = n; } });
        b.dataset.c = c;
        t.insertBefore(b, next);
        shown.set(c, b);
      }
      shown.forEach(function (b, c) { heights[c] = b.offsetHeight; });
      top.style.height = before(first) + 'px';
      let rest = 0;
      for (let c = last + 1; c < chunks(); c++) { rest += height(c); }
      bottom.style.height = rest + 'px';
      // The columns stay as wide as the first rows made them.
      if (!widths && chunks() > 1 && window.innerWidth > 800) {
        widths = true;
        const ths = Array.from(t.querySelectorAll('th')), ws = ths.map(function (h) { return h.offsetWidth; });
        ths.forEach(function (h, i) { h.style.width = ws[i] + 'px'; });
        t.classList.add('fixed');
      }
    };

    const caption = function () {
      const part = at < spec.n ? ' · searching, ' + Math.floor(100 * at / spec.n) + '%' : '';
      head.textContent = clean(spec.title(found.length) + part);
      head.classList.toggle('busy', at < spec.n);
      if (at >= spec.n && !found.length && !t.nextSibling) { t.after(el('p', 'empty', 'none')); }
    };

    // search tests rows for as long as a frame has room.
    const search = function () {
      if (dead) { return; }
      const until = patient ? Infinity : performance.now() + 12, had = found.length;
      store.missed();
      while (at < spec.n && performance.now() < until) {
        const ok = spec.test(at);
        if (store.missed()) { break; } // its part is still coming in
        if (ok) { found.push(at); }
        at++;
      }
      if (found.length !== had || had === 0) { arrange(); }
      caption(); draw();
      if (at < spec.n) { timer = setTimeout(search, 4); }
    };

    const toggle = function (g) {
      if (!st.turned.delete(g)) { st.turned.add(g); }
      const pos = flat.findIndex(function (r) { return r.g === g; });
      arrange(); draw();
      const row = lister.reveal(pos);
      if (row) { focusRow(row); }
      // What opened slides in.
      if (row && !still()) {
        for (let r = row.nextElementSibling, k = 0; r && r.classList.contains('in') && k < 25; r = r.nextElementSibling, k++) { fade(r, k * 12, -8); }
      }
    };

    lister = {
      size: function () { return flat.length; },
      // reveal has row pos drawn and gives it back.
      reveal: function (pos) {
        if (pos < 0 || pos >= flat.length) { return null; }
        const c = Math.floor(pos / CHUNK);
        if (!shown.has(c)) {
          scroller().scrollBy(0, above.getBoundingClientRect().top + before(c) - window.innerHeight / 2);
          draw();
        }
        return t.querySelector('tr[data-pos="' + pos + '"]');
      },
      draw: draw,
      grouped: isGrouped,
      // fold turns the group of row pos, head or member.
      fold: function (pos) { const r = flat[pos]; if (r && (r.is || r.in !== undefined)) { toggle(r.is ? r.g : r.in); } },
      foldAll: function () {
        const heads = flat.filter(function (r) { return r.is; }), opened = heads.some(function (r) { return r.open; });
        heads.forEach(function (r) { if (r.open === opened) { if (!st.turned.delete(r.g)) { st.turned.add(r.g); } } });
        rowAt = {}; arrange(); draw(); placeCursor();
      },
      stop: function () { dead = true; clearTimeout(timer); st.scroll = scroller().scrollTop; },
    };
    tools.appendChild(button(isGrouped() ? 'group by: ' + spec.by : 'group by: off', function () {
      st.by = !isGrouped(); rowAt = {}; render();
    }, 'b'));
    if (isGrouped()) { tools.appendChild(button('open or close all', lister.foldAll, 'Z')); }
    add(view, [head, spec.extra, tools, t].concat(spec.after));
    search();
    if (st.scroll) { scroller().scrollTop = st.scroll; draw(); }
  }

  // scroller is what scrolls the view: itself, or a narrow window's page.
  function scroller() {
    const v = document.getElementById('view');
    return getComputedStyle(document.body).display === 'flex' && window.matchMedia('(min-width: 801px) and (min-height: 500px)').matches
      ? v : document.scrollingElement;
  }

  // longList is a list of n items, made as they are asked for: the first
  // FIRST, and more by its button.
  const FIRST = 40, MORE = 200;
  function longList(n, make) {
    if (n === 0) { return el('p', 'empty', 'none'); }
    const ul = el('ul');
    grow(ul, n, FIRST, function (i) { return el('li', '', make(i)); }, function (b) { return el('li', 'grow', b); });
    return ul;
  }

  // grow appends items to box up to a first number and then, on its
  // button, more of them.
  function grow(box, n, first, make, wrap) {
    let at = 0;
    const step = function (k) {
      const to = Math.min(n, at + k), start = at;
      for (; at < to; at++) {
        const x = make(at);
        box.appendChild(x);
        if (start > 0 && at - start < 25) { fade(x, (at - start) * 10, -6); }
      }
      if (n > first) { box.dataset.grown = String(at); }
      if (at >= n) { return; }
      const b = button(Math.min(MORE, n - at) + ' more of ' + (n - at), function () {
        const last = holder.previousSibling, focused = document.activeElement === b;
        holder.remove(); step(MORE);
        const next = last.nextSibling && last.nextSibling.querySelector('a, button');
        if (focused && next) { next.focus(); }
      });
      box.growTo = function (end) {
        if (end > at) { holder.remove(); step(end - at); }
      };
      const holder = wrap(b);
      box.appendChild(holder);
    };
    step(first);
  }

  // slowList fills a list from items that take reading: each(i) gives
  // the entries of item i, and the list grows while the page works on.
  function slowList(n, each) {
    const ul = el('ul'), note = el('p', 'muted', 'searching…'), found = [], box = el('div', '', [ul, note]);
    let at = 0;
    const run = function () {
      const until = patient ? Infinity : performance.now() + 10;
      store.missed();
      while (at < n && performance.now() < until) {
        const some = each(at);
        if (store.missed()) { break; }
        some.forEach(function (x) { found.push(x); });
        at++;
      }
      if (at < n && (ul.isConnected || !ul.dataset.on)) {
        note.textContent = 'searching… ' + Math.floor(100 * at / n) + '%, ' + found.length + ' found';
        ul.dataset.on = '1';
        setTimeout(run, 4);
        return;
      }
      if (found.length) { note.remove(); } else { note.textContent = 'none'; note.className = 'empty'; }
      grow(ul, found.length, FIRST, function (i) { return el('li', '', found[i]()); }, function (b) { return el('li', 'grow', b); });
    };
    run();
    return box;
  }

  // ---- folding sections --------------------------------------------

  // shutSections are the headings the reader closed: they stay closed
  // from one panel to the next.
  let shutSections = new Set();

  // foldable makes each h3 of a panel or a screen a button that closes
  // what is below it.
  function foldable(parent) {
    for (const h of Array.from(parent.children).filter(function (n) { return n.tagName === 'H3'; })) {
      const name = h.textContent, body = el('div', 'section');
      while (h.nextSibling && !/^H[23]$/.test(h.nextSibling.tagName)) { body.appendChild(h.nextSibling); }
      h.after(body);
      const turn = el('span', 'turn', '▸'), b = button('', function () {
        if (!shutSections.delete(name)) { shutSections.add(name); }
        paint();
        if (!body.hidden) { fade(body, 0, -8); }
      });
      const paint = function () {
        body.hidden = shutSections.has(name);
        turn.classList.toggle('open', !body.hidden);
        b.setAttribute('aria-expanded', String(!body.hidden));
      };
      b.className = 'fold';
      add(b, [turn, ' ' + name]);
      h.replaceChildren(b);
      paint();
    }
  }

  // ---- motion ------------------------------------------------------

  const calm = window.matchMedia('(prefers-reduced-motion: reduce)');
  // patient is the selftest's: every list is searched in one go, and
  // nothing moves.
  let patient = false;
  // fresh: the screen being drawn is another than the last one.
  let fresh = false;

  function still() { return patient || calm.matches || document.hidden; }

  const EASE = 'cubic-bezier(0.2, 0.8, 0.2, 1)';

  // glide moves node to its place from dx, dy beside it.
  function glide(node, dx, dy, faded) {
    if (still()) { return; }
    node.animate([{ transform: 'translate(' + dx + 'px, ' + dy + 'px)', opacity: faded ? 0 : 1 }, { transform: 'none', opacity: 1 }],
      { duration: 320, easing: EASE });
  }

  function fade(node, delay, dy) {
    if (still()) { return; }
    node.animate([{ opacity: 0, transform: dy ? 'translateY(' + dy + 'px)' : 'none' }, { opacity: 1, transform: 'none' }],
      { duration: 280, delay: delay || 0, easing: EASE, fill: 'backwards' });
  }

  // zoomScreen has a new screen come towards the reader who goes in, and
  // from behind for one who goes out.
  function zoomScreen(view, by) {
    if (still()) { return; }
    const from = by > 0 ? 'scale(0.94)' : by < 0 ? 'scale(1.05)' : 'translateY(8px)';
    view.animate([{ opacity: 0, transform: from }, { opacity: 1, transform: 'none' }], { duration: 240, easing: EASE });
  }

  // countUp runs a number of the health screen up to its value.
  function countUp(node, n) {
    if (still() || !(n > 0)) { return; }
    const start = performance.now();
    const step = function (t) {
      const k = Math.min(1, (t - start) / 600);
      node.textContent = k < 1 ? String(Math.floor(n * (1 - Math.pow(1 - k, 3)))) : String(n);
      if (k < 1 && node.isConnected) { requestAnimationFrame(step); }
    };
    requestAnimationFrame(step);
  }

  // ---- the way out -------------------------------------------------

  // trail is the way from a tab down to what parts show: each with its
  // route and its name. x goes one up.
  function trail(parts) {
    const n = Number(parts[1]), out = [];
    const tab = { conv: 'convs', thread: 'threads', proc: 'procs', svc: 'mesh', source: 'code' }[parts[0]] || parts[0];
    const t = tabs.find(function (x) { return x[0] === tab; });
    out.push([[tab], t ? t[1] : 'Mesh']);
    const svcName = function (i) { const s = arr(M.services)[i]; return s ? peerLabel(s.name) : '?'; };
    const edgeName = function (i) { const e = arr(M.edges)[i]; return e ? edgeLabel(e) : '?'; };
    if (parts[0] === 'mesh' && parts[1]) {
      const k = Number(parts[2]);
      if (parts[1] === 'app' || parts[1] === 'pair') {
        const node = apps.nodes.get(parts[2]), line = apps.lines.get(parts[2]);
        out.push([parts.slice(0, 3), (parts[1] === 'app' ? node && appLabel(node.name) : line && pairLabel(line)) || '?']);
        if (parts[3] === 'port') { out.push([parts, portLabel(Number(parts[4]))]); }
        return out;
      }
      out.push([parts, { svc: svcName(k), edge: edgeName(k), group: parts[2], rest: 'quieter boxes', bundle: 'edges between two boxes',
        route: 'routed edge', flag: 'route flag' }[parts[1]] || parts[1]]);
    } else if (parts[0] === 'svc') {
      const g = groupOf(svcName(n));
      if (g && !mesh.open.has(g) && names.filter(function (x) { return groupOf(x.name) === g; }).length > 1) { out.push([['mesh', 'group', g], g]); }
      out.push([['svc', n], svcName(n)]);
      if (parts[2] === 'edge') { out.push([parts, edgeName(Number(parts[3]))]); }
      if (parts[2] === 'proc') { const p = arr(M.processes)[Number(parts[3])]; out.push([parts, p ? 'pid ' + p.pid : '?']); }
    } else if (parts[0] === 'conv') {
      const c = convByID(parts[1]);
      out.push([['conv', parts[1]], parts[1] + (c ? ' ' + c.label : '')]);
      if (parts[2] === 'step') { out.push([parts, 'step ' + parts[3]]); }
    } else if (parts[0] === 'thread') {
      const t = arr(M.threads)[n];
      out.push([parts, t ? laneName(t) : '?']);
    } else if (parts[0] === 'proc') {
      const p = arr(M.processes)[n], i = p ? serviceIndex(p.service) : -1;
      if (i >= 0) { out[0] = [['mesh'], 'Mesh']; out.push([['svc', i], p.service]); }
      out.push([parts, p ? p.host + ' pid ' + p.pid : '?']);
    } else if (parts[0] === 'code' && parts[1]) {
      const p = arr(M.processes)[n];
      out.push([['code', n], p ? p.host + ' ' + p.comm + '[' + p.pid + ']' : '?']);
    } else if (parts[0] === 'source') { out.push([parts, F[n] ? shortName(F[n]) : '?']); }
    return out;
  }

  function trailBar(way) {
    const n = el('p', 'trail');
    way.forEach(function (w, i) {
      if (i) { add(n, el('span', 'muted', ' › ')); }
      const name = short(w[1], 48);
      add(n, i === way.length - 1 ? el('b', '', name) : i === way.length - 2 ? hint(link(w[0], name), 'x') : link(w[0], name));
    });
    return n;
  }

  // foldKey is z: it opens or closes what the reader is at.
  function foldKey() {
    const a = document.activeElement, at = here();
    if (inDetail()) {
      const sec = a.closest('#detail .section'), b = sec ? sec.previousElementSibling.querySelector('button') : a.closest('.fold');
      if (b) { b.focus(); b.click(); return; }
    }
    if (lister) { lister.fold(cursor().at); return; }
    if (at[0] === 'conv') { foldAtStep(convByID(at[1]), Number(at[3])); return; }
    if (at[0] === 'code' && picker) { const row = a.closest('tr[data-call]'); if (row) { toggleCall(Number(at[1]), Number(row.dataset.call)); } return; }
    if (at[0] === 'mesh') {
      if (mesh.walk && (at[1] === 'app' || at[1] === 'svc')) { branch(selNames(meshSel(at))[0]); return; }
      const s = at[1] === 'svc' ? arr(M.services)[Number(at[2])] : null, g = at[1] === 'group' ? at[2] : s ? groupOf(s.name) : '';
      if (at[1] === 'rest') { drawMore(); } else if (g) { toggleGroup(g); }
      return;
    }
    const sec = a.closest('.section'), b = sec && sec.previousElementSibling.querySelector('button');
    if (b) { b.click(); b.focus(); }
  }

  // foldAll is Z: it closes everything, or opens it when nothing is open.
  function foldAll() {
    const at = here();
    if (lister) { lister.foldAll(); return; }
    if (at[0] === 'conv') { foldSteps(convByID(at[1])); return; }
    if (at[0] === 'code' && at[1]) { foldCalls(Number(at[1])); return; }
    if (byApp() || mesh.walk) { return; }
    if (mesh.open.size) { mesh.open.clear(); } else { names.forEach(function (n) { const g = groupOf(n.name); if (g) { mesh.open.add(g); } }); }
    redrawMesh([]);
  }

  // ---- time --------------------------------------------------------

  const BARS = 80;

  // span is the time the conversations' timeline shows, in ms: the
  // filter's when from and to are full instants, else all of them.
  function span() {
    const a = Date.parse(filter.from), b = Date.parse(filter.to);
    if (filter.from.length > 12 && filter.to.length > 12 && b > a) { return { from: a, to: b, all: false }; }
    let lo = Infinity, hi = -Infinity;
    arr(M.conversations).forEach(function (c) { const t = Date.parse(c.start); lo = Math.min(lo, t); hi = Math.max(hi, t); });
    return { from: lo, to: hi + 1, all: true };
  }

  // timeline draws when the conversations started; a click on a bar goes
  // into its time, which the bars then divide anew.
  function timeline() {
    const s = span(), step = (s.to - s.from) / BARS;
    if (arr(M.conversations).length < 2 || !(step > 0)) { return null; }
    const counts = new Array(BARS).fill(0);
    arr(M.conversations).forEach(function (c) {
      const k = Math.floor((Date.parse(c.start) - s.from) / step);
      if (k >= 0 && k < BARS) { counts[k]++; }
    });
    const most = Math.max.apply(null, counts.concat(1)), n = svg('svg', { viewBox: '0 0 ' + BARS * 10 + ' 44', preserveAspectRatio: 'none' }, 'timeline');
    counts.forEach(function (c, k) {
      const g = svg('g', {}, c ? 'bar' : 'bar none'), h = c ? 4 + 36 * Math.sqrt(c / most) : 1;
      g.appendChild(svg('rect', { x: k * 10, y: 0, width: 10, height: 44 }, 'hit'));
      g.appendChild(svg('rect', { x: k * 10 + 1, y: 42 - h, width: 8, height: h, rx: 1 }));
      const t = svg('title', {}); t.textContent = c + ' from ' + iso(s.from + k * step); g.appendChild(t);
      if (c && step >= 1) { g.addEventListener('click', function () { setTime(s.from + k * step, s.from + (k + 1) * step); }); }
      n.appendChild(g);
    });
    const bar = el('div', 'toolbar');
    add(bar, [button('earlier', function () { shiftTime(-1); }, '['), button('later', function () { shiftTime(1); }, ']'),
      button('closer', function () { zoomTime(0.25); }, '}'), button('wider', function () { zoomTime(4); }, '{'),
      s.all ? null : button('all times', function () { setTime(NaN, NaN); }, 'a'),
      el('span', 'muted', iso(s.from) + ' – ' + iso(s.to))]);
    return el('div', 'times', [n, bar]);
  }

  function iso(ms) { return new Date(ms).toISOString(); }

  function setTime(from, to) {
    filter.from = from < to ? iso(Math.floor(from)) : '';
    filter.to = from < to ? iso(Math.max(Math.floor(from) + 1, Math.ceil(to))) : '';
    fields.from.value = filter.from; fields.to.value = filter.to;
    filterChanged(); render();
    const n = document.querySelector('#view .timeline');
    if (n) { zoomScreen(n, 1); }
  }

  // shiftTime moves the time on by its own length; of the whole run it
  // takes the last tenth, or the first.
  function shiftTime(by) {
    const s = span(), w = s.all ? (s.to - s.from) / 10 : s.to - s.from;
    if (s.all) { if (by < 0) { setTime(s.to - w, s.to); } else { setTime(s.from, s.from + w); } return; }
    setTime(s.from + by * w, s.to + by * w);
  }

  // zoomTime narrows or widens it around its middle, up to the run's.
  function zoomTime(f) {
    const s = span(), mid = (s.from + s.to) / 2, w = (s.to - s.from) * f;
    if (s.all && f > 1) { return; }
    const saved = [filter.from, filter.to];
    filter.from = ''; filter.to = '';
    const whole = span();
    filter.from = saved[0]; filter.to = saved[1];
    if (w >= whole.to - whole.from) { setTime(NaN, NaN); } else if (w >= 2) { setTime(mid - w / 2, mid + w / 2); }
  }

  // ---- keys --------------------------------------------------------

  // The keys are the terminal UI's (internal/tui/keys.go, decision #84)
  // where both do the same: j/k move, l opens, h goes back, g/G jump,
  // n/N walk the filter's matches, / filters. A control with a key of
  // its own carries it in data-key and shows it on a cap (hint,
  // bindKey), and pressing the key works that control (pressKey): the
  // cap and the key cannot come apart. The browser's own keys stay its
  // own, tab and ctrl+f among them; w stands in for the terminal's
  // ctrl+w, which would close the tab.

  // byKey: the last input was a key, so a new screen gets a cursor.
  let byKey = false;
  // rowAt is the row the cursor was on, per route: h finds it again.
  let rowAt = {};
  // pendingHash is a selection the URL does not show yet (goTo).
  let pendingHash = '', syncTimer = 0;
  // depth is how many of the browser's history entries before this one
  // are this page's: h never leaves the page.
  let depth = 0;

  const PAGE = 10;

  // overview is what ? shows: every key, by what it is for.
  const overview = [
    ['Screens', tabs.map(function (t, i) { return [[String(i + 1)], t[1]]; })
      .concat([[[String(tabs.length + 1)], 'graph.svg, the static overview'], [['?'], 'open this help and search shortcuts by typing']])],
    ['Layout', [[['Q'], 'show or hide mesh tools'], [['F'], 'show or hide filters'], [['V'], 'show or hide the main view'],
      [['d'], 'show or hide the details pane'], [['m'], 'toggle full screen']]],
    ['Mesh', [[['s'], 'combine unknown callers and destinations or show busy peers'],
      [['p'], 'expand unknown destinations or show only the busiest'],
      [['c'], 'direct connections for the selected node or pair, then return to the whole mesh'],
      [['z'], 'expand or collapse a branch at the selected node'], [['b'], 'group by app, address, name, host, or not at all'],
      [['D'], 'switch between DNS names and IP addresses when names are available'],
      [['r'], 'show or fold routed edges in the app mesh']]],
    ['Move', [[['j', 'k'], 'next, previous: service, edge, step or row'], [['g', 'G'], 'first, last'],
      [['ctrl+d', 'ctrl+u'], PAGE + ' down, up (in the details: scroll)'],
      [['l', 'enter'], 'open the row; go into the details; follow a link'], [['h'], 'leave details or follow browser history'],
      [['esc'], 'undo the last navigation or view setting, one step at a time'],
      [['w'], 'switch between the view and its details'], [['↓', '↑', '→', '←'], 'the same as j k l h']]],
    ['Vi navigation', [[[';'], 'visit every control on the page, then escape to return'],
      [['j','k','g','G'], 'move through controls, dialogs and help rows, first or last'],
      [['l','enter','i'], 'activate a control or edit the selected field'],
      [['h','esc'], 'leave editing or go back'], [['h','l'], 'change a choice or move the timeline slider'], [['/'], 'focus the search box in a dialog'],
      [['ctrl+j','ctrl+k'], 'from a search box move into results'],
      [['ctrl+f','ctrl+b'], 'page forward or back'], [['ctrl+d','ctrl+u'], 'half a page down or up']]],
    ['Go in, go out', [[['e'], 'go into what is selected: a service, a neighbour, a process'], [['x'], 'one level up'],
      [['z'], 'open or close: a group, a call, a section'], [['Z'], 'open or close all of them'],
      [['b'], 'toggle list grouping']]],
    ['Filter', [[['(', ')'], 'identity scheme and outcome on app connections'], [['/'], 'service, thread, pid, path, method, frame'], [['o'], 'host'], [['f', 't'], 'from, to (time)'],
      [['n', 'N'], 'next, previous match; in a source file: traced line'], [['enter'], 'in a field: keep it'], [['esc'], 'in a filter: restore its previous value']]],
    ['Time (conversations)', [[['[', ']'], 'earlier, later'], [['}', '{'], 'closer, wider'], [['a'], 'all times']]],
    ['Drawing', [[['+', '-'], 'zoom in, out'], [['0'], 'fit'], [['shift+arrows'], 'pan']]],
    ['Conversation', [[['v'], 'static SVG'], [['y'], 'copy the step’s query command'],
      [['Y'], 'copy the command for every call of a run']]],
    ['Code', [[['e'], 'a process’s call tree; a function’s whole file'], [['i'], 'show or hide the language’s own code'], [['p'], 'the process of a call tree'],
      [['{', '}'], 'more of the file above, below'], [['y'], 'copy the function’s query command']]],
  ];

  function cap(key) {
    const k = el('kbd', '', key === '-' ? '−' : key);
    k.setAttribute('aria-hidden', 'true');
    return k;
  }

  // bindKey makes key work control n: focus a field, click the rest.
  function bindKey(n, key) {
    n.dataset.key = key;
    n.setAttribute('aria-keyshortcuts', /^[A-Z]$/.test(key) ? 'Shift+' + key : key === '+' ? 'Plus' : key);
    return n;
  }

  // hint is bindKey with the cap inside the control.
  function hint(n, key) { return add(bindKey(n, key), cap(key)); }

  function pressKey(key) {
    for (const n of document.querySelectorAll('[data-key]')) {
      if (n.dataset.key !== key) { continue; }
      if (n.hidden || n.disabled) { return false; }
      if (n.closest('#mesh-tools') && !panes.tools) { panes.tools = true; document.getElementById('mesh-tools').hidden = false; render(); return pressKey(key); }
      if (n.closest('#filters') && !panes.filters) { togglePane('filters'); }
      if (n.closest('#detail') && document.getElementById('detail').hidden) { togglePane('detail'); }
      if (n.tagName === 'INPUT') { n.focus(); n.select(); return true; }
      if (n.tagName === 'SELECT') {
        n.focus();
        // Not every browser opens the list; the arrows work either way.
        try { n.showPicker(); } catch (e) { /* the focus is enough */ }
        return true;
      }
      n.click();
      return true;
    }
    return false;
  }

  // Match each word as a subsequence, so "drct cn" finds direct
  // connections. A shortcut also matches its exact, case-sensitive key.
  function helpMatch(query, group, keys, action) {
    const words = (group + ' ' + action).toLowerCase().split(/\s+/);
    const compact = words.join('');
    return query.trim().split(/\s+/).every(function (word) {
      if (keys.includes(word)) { return true; }
      const part = word.toLowerCase();
      if (compact.includes(part)) { return true; }
      return words.some(function (candidate) {
        let at = 0;
        for (const c of part) {
          at = candidate.indexOf(c, at);
          if (at < 0) { return false; }
          at++;
        }
        return true;
      });
    });
  }

  function buildHelp() {
    const d = el('dialog'), search = input('Search shortcuts', 36);
    d.setAttribute('aria-label', 'Keyboard shortcuts');
    search.type = 'search'; search.setAttribute('aria-label', 'Search shortcuts and actions');
    const status = el('span', 'muted');
    status.setAttribute('role', 'status');
    const groups = el('div', '', overview.map(function (g) {
      return el('section', '', [el('h3', '', g[0]), el('table', '', g[1].map(function (k) {
        const caps = k[0].map(function (c) { const n = cap(c); n.removeAttribute('aria-hidden'); return n; });
        return el('tr', '', [el('td', '', caps), el('td', '', k[1])]);
      }))]);
    }));
    const filterHelp = function () {
      let count = 0;
      const key = search.value.trim();
      const exact = key.length === 1 && overview.some(function (g) { return g[1].some(function (k) { return k[0].includes(key); }); });
      overview.forEach(function (g, i) {
        const section = groups.children[i], before = count;
        section.querySelectorAll('tr').forEach(function (row, j) {
          const k = g[1][j];
          row.hidden = exact ? !k[0].includes(key) : !helpMatch(key, g[0], k[0], k[1]);
          if (!row.hidden) { count++; }
        });
        section.hidden = before === count;
      });
      status.textContent = count ? count + (count === 1 ? ' shortcut' : ' shortcuts') : 'No matches';
      groups.parentNode.scrollTop = 0;
    };
    search.addEventListener('input', filterHelp);
    d.addEventListener('close', function () { search.value = ''; filterHelp(); });
    add(d, [el('div', 'help-head', [el('h2', '', 'Keyboard shortcuts'),
      add(button('close', function () { d.close(); }), cap('esc'))]),
      el('div', 'help-search', [search, status]), el('div', 'groups', groups)]);
    d.addEventListener('click', function (ev) { if (ev.target === d) { d.close(); } });
    document.body.appendChild(d);
    filterHelp();
    return d;
  }

  function openHelp() {
    if (!help.open) { help.showModal(); help.querySelector('input').focus(); }
  }

  function buildKeyBar() {
    const b = el('footer');
    b.id = 'keys';
    document.body.appendChild(b);
    return b;
  }

  // keyBar shows the keys that matter where the focus is, as the
  // terminal UI's footer does.
  function keyBar() {
    const a = document.activeElement;
    let ks;
    if (a && a.tagName === 'INPUT') {
      ks = [[['enter'], 'keep the filter'], [['esc'], 'restore previous filter']];
    } else if (a && a.tagName === 'SELECT') {
      ks = [[['↓', '↑'], 'pick a host'], [['enter'], 'done']];
    } else if (inDetail()) {
      ks = [[['j', 'k'], 'next, previous link'], [['l'], 'follow'], [['ctrl+d', 'ctrl+u'], 'scroll'], [['h'], 'leave the details']];
    } else if (onCanvas()) {
      ks = [[['j', 'k'], here()[0] === 'conv' ? 'next, previous step' : byApp() && here()[0] !== 'svc' ? 'next, previous app or edge' : 'next, previous service or edge'],
        [['l'], 'into the details'], [['h'], 'back']];
      if (document.querySelector('#detail [data-key="e"]')) { ks.push([['e'], 'go into it']); }
      if (here()[0] === 'mesh' && mesh.walk) { ks.push([['z'], 'expand or collapse'], [['c'], 'whole mesh']); }
      else if (here()[0] === 'conv' || (here()[0] !== 'svc' && !byApp() && groupedBy() !== 'off')) { ks.push([['z', 'Z'], 'open or close it, all']); }
    } else {
      ks = [[['j', 'k'], 'next, previous row'], [['l'], 'open'], [['h'], 'back']];
      if (picker) { ks = [[['j', 'k'], 'next, previous function'], [['l'], 'into its details'], [['e'], 'whole file'], [['z', 'Z'], 'open or close it, all'], [['i'], 'language’s own code'], [['h'], 'back']]; }
      if (here()[0] === 'source') { ks = [[['j', 'k'], 'next, previous line'], [['n', 'N'], 'next, previous traced line'], [['l'], 'the function traced there'], [['w'], 'callers and calls'], [['h'], 'back']]; }
      if (lister && lister.grouped()) { ks.push([['z', 'Z'], 'open or close the group, all']); }
    }
    if (filter.text && here()[0] !== 'source' && !(a && a.tagName === 'INPUT')) { ks.push([['n', 'N'], 'next, previous match']); }
    if (!a.matches('input,select')) { ks.push([['esc'], 'undo view change']); }
    ks.push([['/'], 'filter'], [['?'], 'all keys']);
    bar.replaceChildren();
    add(bar, ks.map(function (k) { return el('span', '', k[0].map(cap).concat(k[1])); }));
  }

  function here() { return parse(pendingHash || location.hash); }

  function onCanvas() { return !!document.querySelector('#view .canvas'); }

  function inDetail() { return document.getElementById('detail').contains(document.activeElement); }

  // goTo shows a route in place of the current one. The URL follows when
  // the keys rest: browsers refuse a page that rewrites it at the rate a
  // held j repeats.
  function goTo(parts, now) {
    pendingHash = route(parts);
    clearTimeout(syncTimer);
    show(parts.map(String));
    if (now) { syncURL(); } else { syncTimer = setTimeout(syncURL, 150); }
    keyBar();
  }

  function syncURL() {
    clearTimeout(syncTimer);
    if (!pendingHash) { return; }
    const h = pendingHash;
    pendingHash = '';
    history.replaceState({ depth: depth }, '', h);
  }

  // canvasItems are what j and k walk in a drawing, in reading order,
  // each with its route and whether the filter keeps it: a
  // conversation's steps, or the mesh's services, edges and routed edges.
  function canvasItems() {
    const at = here();
    if (at[0] === 'conv') {
      const c = convByID(at[1]), folds = foldsOf(c || {}), seen = new Set(c ? openSteps(c, folds, Number(at[3])) : []);
      return arr(c && c.steps).map(function (s, n) {
        return { to: ['conv', c.id, 'step', n + 1], match: hit([stepWords(s)]), hidden: !seen.has(n) };
      });
    }
    if (at[0] === 'svc') {
      const i = Number(at[1]), s = arr(M.services)[i];
      if (!s) { return []; }
      const nb = neighbours(i), edge = function (end) {
        return function (k) { return { to: ['svc', i, 'edge', k], match: lit(arr(M.edges)[k][end]) }; };
      };
      return nb.ins.slice(0, around.n).map(edge('from')).concat(procsOf(s.name).slice(0, INSIDE).map(function (p) {
        return { to: ['svc', i, 'proc', p], match: procShown(arr(M.processes)[p]) };
      }), nb.outs.slice(0, around.n).map(edge('to')));
    }
    const lay = mesh.was || drawn(null), sel = meshSel(at);
    const order = lay.boxes.filter(boxRoute).sort(function (a, b) {
      const p = lay.pos.get(a.key), q = lay.pos.get(b.key);
      return p.x - q.x || p.y - q.y;
    });
    return order.map(function (b) { return { to: boxRoute(b), match: b.match > 0, box: b }; }).concat(
      lay.links.map(function (l) {
        return { to: linkRoute(l), match: lineShown(l), line: l };
      }),
      routesDrawn(sel).map(function (i) { return { to: ['mesh', 'route', i], match: routeShown(arr(M.routes)[i]) }; }));
  }

  // moveCanvas selects the item d further on. Items the mesh dims are
  // passed over; a conversation keeps every step, and only n and N
  // (matches) pass over some.
  function moveCanvas(d, matches) {
    const all = canvasItems(), at = route(here());
    // A service in a closed group is where the group is, and an edge
    // where its line is.
    const sel = here()[0] === 'mesh' ? meshSel(here()) : null;
    let i = all.findIndex(function (it) {
      return route(it.to) === at || (it.box && boxSelected(it.box, sel)) || (it.line && linkSelected(it.line, sel));
    });
    const some = all.filter(function (it, k) {
      const keep = matches ? it.match : it.to[0] === 'conv' ? !it.hidden : it.match;
      return keep || k === i;
    });
    i = i < 0 ? -1 : some.indexOf(all[i]);
    const j = step(i, d, some.length, matches);
    if (j < 0 || j === i) { return; }
    goTo(some[j].to);
    const node = document.querySelector('#view .sel');
    if (node) { const b = node.getBBox(); lastView.pz.reveal(b.x + b.width / 2, b.y + b.height / 2); }
  }

  // step is the index d on from i among n, cut to the ends or, for the
  // matches, around them; from nowhere (-1) it is the first or, going
  // back around, the last. -1 when there is none.
  function step(i, d, n, around) {
    if (n === 0) { return -1; }
    if (around) { return i < 0 ? (d > 0 ? 0 : n - 1) : (i + d + n) % n; }
    return Math.max(0, Math.min(n - 1, i < 0 && Math.abs(d) < Infinity ? 0 : i + d));
  }

  // rows are what j and k walk on a screen of tables and lists.
  function rows() {
    return Array.from(document.querySelectorAll('#view tr, #view li')).filter(function (r) {
      return !r.querySelector('th') && !r.closest('.kv') && r.offsetParent !== null;
    });
  }

  // cursor is what j and k have to know of the rows: how many, which one
  // the cursor is on (-1: none), and how to get at one. A big list has
  // only some of its rows in the page.
  function cursor() {
    const f = document.activeElement.closest('#view tr, #view li'), rs = lister ? null : rows();
    const n = lister ? lister.size() : rs.length, last = rowAt[location.hash];
    const at = !f ? -1 : !lister ? rs.indexOf(f) : f.dataset.pos === undefined ? -1 : Number(f.dataset.pos);
    const sel = lister ? -1 : rs.findIndex(function (r) { return r.classList.contains('sel'); });
    return { n: n, at: at >= 0 ? at : last === undefined ? sel : Math.min(last, n - 1),
      row: function (i) { return lister ? lister.reveal(i) : rs[i]; } };
  }

  function focusRow(r, first) {
    r.tabIndex = -1;
    r.focus({ preventScroll: true });
    if (first) { document.getElementById('view').scrollTop = 0; }
    r.scrollIntoView({ block: 'nearest' });
    if (picker && r.dataset.call) { picker(r); }
  }

  function moveRow(d, around) {
    const c = cursor(), i = step(c.at, d, c.n, around), r = i >= 0 ? c.row(i) : null;
    if (r) { focusRow(r, i === 0); }
  }

  // moveDetail moves among the panel's links and buttons, or scrolls a
  // panel that has none.
  function moveDetail(d) {
    const ls = Array.from(document.querySelectorAll('#detail a, #detail button')).filter(function (n) { return n.offsetParent !== null; });
    if (!ls.length) { scrollDetail(Math.max(-1, Math.min(1, d)) * 60); return; }
    ls[step(ls.indexOf(document.activeElement), d, ls.length)].focus();
  }

  function scrollDetail(by) {
    const d = document.getElementById('detail');
    // A narrow window scrolls as a whole.
    (d.scrollHeight > d.clientHeight + 1 ? d : document.scrollingElement).scrollBy(0, by);
  }

  function move(d) {
    if (inDetail()) { moveDetail(d); } else if (onCanvas()) { moveCanvas(d); } else { moveRow(d); }
  }

  function page(d) {
    if (inDetail()) { scrollDetail(d * document.getElementById('detail').clientHeight / 2); } else { move(d * PAGE); }
  }

  // moveTraced goes to the next line of a source file that was traced.
  function moveTraced(d) {
    const rs = rows(), now = rs[cursor().at], ts = rs.filter(function (r) { return r.classList.contains('traced'); });
    if (!ts.length) { return; }
    const after = ts.filter(function (r) { return now && (Number(r.dataset.line) - Number(now.dataset.line)) * d > 0; });
    focusRow(d > 0 ? after[0] || ts[0] : after[after.length - 1] || ts[ts.length - 1]);
  }

  function match(d) {
    if (here()[0] !== 'source' && document.activeElement) { document.activeElement.blur(); }
    if (here()[0] === 'source') { moveTraced(d); return; }
    if (onCanvas()) { moveCanvas(d, true); } else { moveRow(d, true); }
  }

  function enterDetail() {
    const d = document.getElementById('detail');
    if (!d.firstChild) { return; }
    if (d.hidden) { togglePane('detail'); }
    const l = d.querySelector('a, button');
    d.tabIndex = -1;
    (l || d).focus();
  }

  // leaveDetail gives the keys back to the view, to the row they were on.
  function leaveDetail() {
    document.activeElement.blur();
    if (document.getElementById('view').hidden) { togglePane('view'); }
    placeCursor();
  }

  // open is l: follow the link the focus is on, open the row, or go into
  // the details of what is selected in a drawing.
  function open() {
    const a = document.activeElement;
    if (inDetail()) { if (a.matches('a, button')) { a.click(); } return; }
    if (!onCanvas()) {
      const c = cursor(), r = c.at >= 0 ? c.row(c.at) : null, l = r && r.querySelector('a, button');
      if (r && r.dataset.call) { focusRow(r); enterDetail(); return; }
      if (l) { l.click(); }
      return;
    }
    const at = here();
    if (at[0] === 'conv' && !at[2]) { moveCanvas(1); return; }
    enterDetail();
  }

  // Only mutable presentation choices go into the journal. In particular
  // a walk stores roots and open nodes, never the graph or its layout.
  function readView(hash) {
    const w = mesh.walk, v = onCanvas() && lastView.pz?.aim();
    const detail = document.getElementById('detail');
    const active = document.activeElement;
    // Pointer focus is part of the same click as the following hash
    // change. Only keyboard movement visits a detail link as a step.
    const links = byKey && inDetail() && detail.querySelectorAll('a,button');
    const parts = hash === undefined ? here() : parse(hash);
    const path = route(parts.length ? parts : ['mesh']);
    const state = {
      path, filter, numeric, only: panes.only, filters: panes.filters, tools: panes.tools, saved: panes.saved,
      projects: !!document.querySelector('.projects[open]'),
      by: mesh.by, unknowns: mesh.unknowns, limit: mesh.limit, open: mesh.open, around,
      walk: w && { roots: w.roots, direction: w.direction, open: w.open, raw: w.edges === M.edges },
      zoom: v && [v.x, v.y, v.k], sections: shutSections, folds: shut, code, lists: listState,
      grown: Array.from(document.querySelectorAll('main [data-grown]'), n => Number(n.dataset.grown)),
      live: live && live.viewState()
    };
    // Stringifying also detaches mutable sets, maps and nested coordinates.
    return { state: JSON.stringify(state, (k,x) => x instanceof Set || x instanceof Map ? [...x] : x),
      row: rowAt[hash === undefined ? pendingHash || location.hash : hash],
      detail: links ? Array.prototype.indexOf.call(links, active) : null,
      scroll: [scroller().scrollTop, detail.scrollTop] };
  }

  function restoreView(s, {row, detail:linkIndex, scroll}) {
    const draw = function () {
      clearTimeout(syncTimer); pendingHash = '';
      clearTimeout(typing);
      if (lister) { lister.stop(); lister = null; }
      document.activeElement.blur();
      if (!s.saved && document.fullscreenElement) { document.exitFullscreen().catch(() => {}); }
      Object.assign(panes, { only:s.only, filters:s.filters, tools:s.tools, saved:s.saved });
      const projects = document.querySelector('.projects');
      if (projects) { projects.open = s.projects; }
      numeric = s.numeric;
      for (const k in filter) { fields[k].value = filter[k] = s.filter[k]; }
      filterChanged();
      if (row !== undefined) { rowAt[s.path] = row; }
      const sets = xs => new Map(xs.map(([k,a]) => [k, new Set(a)]));
      shut = sets(s.folds); shutSections = new Set(s.sections);
      Object.assign(code, { runtime:s.code.runtime, whole:new Set(s.code.whole),
        span:new Map(s.code.span), shut:sets(s.code.shut) });
      listState = s.lists;
      for (const list of Object.values(listState)) { list.turned = new Set(list.turned); }
      around = s.around;
      Object.assign(mesh, { by:s.by, unknowns:s.unknowns, open:new Set(s.open), limit:s.limit, walk:null, refit:false });
      if (s.walk) {
        const { roots, direction, raw } = s.walk;
        const edges = raw ? M.edges : (mesh.by === 'address' ? apps.addresses : apps.view(mesh.unknowns)).edges;
        const open = new Set(s.walk.open);
        mesh.walk = { roots, open, direction, edges, scope:layout.walk(edges, roots, open, direction) };
      }
      // Restore the drawing after the layout has taken its previous size.
      updatePanes();
      // The old tab may have had no details. Validate only against the
      // destination's content when it is drawn.
      panes.only = s.only;
      history.replaceState({ depth }, '', s.path);
      render();
      document.querySelectorAll('main [data-grown]').forEach((box,i) => box.growTo?.(s.grown[i]));
      if (s.zoom && onCanvas()) { lastView.pz.place(...s.zoom); }
      const detail = document.getElementById('detail');
      if (linkIndex !== null) {
        byKey = true;
        detail.tabIndex = -1;
        (detail.querySelectorAll('a,button')[linkIndex] || detail).focus({preventScroll:true});
      } else if (row >= 0 && !onCanvas()) {
        const r = cursor().row(row);
        if (r) { r.tabIndex = -1; r.focus({preventScroll:true}); }
      }
      scroller().scrollTop = scroll[0]; detail.scrollTop = scroll[1];
      if (lister) { lister.draw(); }
      keyBar();
    };
    if (live) { return live.restoreView(s.live, draw); }
    draw();
  }

  const trailBack = viewHistory(readView, restoreView);

  // goBack is h: out of the details, else to the entry of the browser's
  // history before this one, else (a deep link just opened) to the
  // screen above.
  function goBack() {
    if (inDetail()) { leaveDetail(); return; }
    syncURL();
    if (depth > 0) { history.back(); return; }
    const at = here(), up = { conv: 'convs', thread: 'threads', proc: 'procs', svc: 'mesh', source: 'code' }[at[0]] || (at[1] ? (at[0] === 'code' ? 'code' : 'mesh') : '');
    if (up) { goTo([up], true); placeCursor(); }
  }

  // placeCursor puts the cursor on the row it was on, or the first.
  function placeCursor() {
    if (onCanvas()) { return; }
    const c = cursor(), i = Math.max(0, c.at), r = c.n ? c.row(i) : null;
    if (r) { focusRow(r, i === 0 && !r.dataset.line); }
  }

  const PAN = { ArrowLeft: [80, 0], ArrowRight: [-80, 0], ArrowUp: [0, 80], ArrowDown: [0, -80] };
  const ALIAS = { ArrowDown: 'j', ArrowUp: 'k', ArrowRight: 'l', ArrowLeft: 'h', Backspace: 'h',
    Enter: 'l', Home: 'g', End: 'G', '=': '+' };
  const ACTIONS = {
    j: function () { move(1); }, k: function () { move(-1); },
    g: function () { move(-Infinity); }, G: function () { move(Infinity); },
    n: function () { match(1); }, N: function () { match(-1); },
    l: open, h: goBack, z: foldKey,
    w: function () { if (inDetail()) { leaveDetail(); } else { enterDetail(); } },
    PageDown: function () { page(1); }, PageUp: function () { page(-1); },
  };

  // Enter commits an edit. Escape is handled before vi navigation.
  function fieldKey(ev, n) {
    if (ev.key !== 'Enter') { return; }
    ev.preventDefault();
    n.blur();
    placeCursor();
  }

  function onKey(ev) {
    if (ev.defaultPrevented || ev.isComposing) { return; }
    if (live && !help.open && live.key(ev)) { ev.preventDefault(); return; }
    byKey = true;
    const n = ev.target;
    if (help.open) {
      if (ev.key === 'Escape' || ev.key === '?' || (ev.key === 'q' && n.tagName !== 'INPUT')) { ev.preventDefault(); help.close(); }
      return;
    }
    if (n.matches('input, select')) { fieldKey(ev, n); return; }
    if (runKey(ev, n)) { ev.preventDefault(); }
  }

  // runKey says whether the key was one of the page's.
  function runKey(ev, n) {
    if (ev.ctrlKey && !ev.altKey && !ev.metaKey && (ev.key === 'f' || ev.key === 'b')) {
      const d = ev.key === 'f' ? 1 : -1;
      if (inDetail()) { scrollDetail(d * document.getElementById('detail').clientHeight); }
      else { move(d * PAGE * 2); }
      return true;
    }
    if (ev.ctrlKey && !ev.altKey && !ev.metaKey && (ev.key === 'd' || ev.key === 'u')) {
      page(ev.key === 'd' ? 1 : -1);
      return true;
    }
    if (ev.ctrlKey || ev.altKey || ev.metaKey) { return false; }
    if (ev.shiftKey && PAN[ev.key]) {
      if (!onCanvas()) { return false; }
      lastView.pz.pan(PAN[ev.key][0], PAN[ev.key][1]);
      return true;
    }
    // A focused link or button takes its own enter.
    if (ev.key === 'Enter' && n.matches('a, button')) { return false; }
    const key = ALIAS[ev.key] || ev.key;
    if (Object.prototype.hasOwnProperty.call(ACTIONS, key)) { ACTIONS[key](); return true; }
    // A held key pans and zooms on, but copies or opens once.
    if (ev.repeat && key !== '+' && key !== '-') { return false; }
    return pressKey(key);
  }

  // onHash renders the route the URL moved to: a new history entry gets
  // its depth, one gone back to has it.
  function onHash(ev) {
    if (ev.newURL && ev.newURL !== location.href) { return; }
    if (ev.oldURL) { trailBack.remember(new URL(ev.oldURL).hash); }
    const st = history.state;
    if (st && typeof st.depth === 'number') { depth = st.depth; } else {
      depth++;
      history.replaceState({ depth: depth }, '');
    }
    render();
    if (byKey) { placeCursor(); }
  }

  function startKeys() {
    const st = history.state;
    if (st && typeof st.depth === 'number') { depth = st.depth; } else { history.replaceState({ depth: 0 }, ''); }
    trailBack.install();
    installVi();
    document.addEventListener('keydown', onKey);
    document.addEventListener('pointerdown', function () { byKey = false; }, true);
    // A click may move the URL on: from what is on the screen.
    document.addEventListener('click', syncURL, true);
    document.addEventListener('focusin', function (ev) {
      const r = ev.target.closest('#view tr, #view li');
      if (r) { rowAt[location.hash] = cursor().at; }
      keyBar();
    });
    document.addEventListener('focusout', function (ev) { if (!ev.relatedTarget) { keyBar(); } });
    window.addEventListener('hashchange', onHash);
    // Whatever scrolls, a big list draws the rows that come near.
    let due = 0;
    const near = function () {
      if (lister && !due) { due = requestAnimationFrame(function () { due = 0; if (lister) { lister.draw(); } }); }
    };
    document.addEventListener('scroll', near, { capture: true, passive: true });
    window.addEventListener('resize', near);
  }

  // ---- routing -----------------------------------------------------

  // parse splits "#/a/b" into decoded parts; a malformed escape yields
  // the mesh rather than an exception.
  function parse(hash) {
    try {
      return hash.replace(/^#\/?/, '').split('/').filter(Boolean).map(decodeURIComponent);
    } catch (e) {
      return [];
    }
  }

  function render() {
    syncURL();
    const parts = parse(location.hash);
    if (parts[0] === 'selftest') { if (parts[1] === 'scale') { scaletest(); } else { selftest(); } return; }
    show(parts);
    keyBar();
  }

  // shown is the screen on the page: its route, without what is selected
  // in it, and how deep it is.
  let shown = { screen: '', depth: 0 };

  // show renders one route into the view and the detail panel: the panel
  // first, since an empty one takes no room and a drawing is fitted to
  // the room it gets.
  function show(parts) {
    const view = document.getElementById('view'), d = document.getElementById('detail');
    // Reading or restoring scrollTop forces a layout. The selftest
    // renders thousands of routes in succession without scrolling.
    sizeObserver.disconnect();
    const scrolled = patient ? 0 : view.scrollTop;
    if (lister) { lister.stop(); lister = null; }
    picker = null;
    clearTimeout(waiting);
    store.missed();
    const top = ['mesh', 'svc', 'convs', 'conv', 'threads', 'thread', 'procs', 'proc', 'health', 'code', 'source'].indexOf(parts[0]) >= 0 ? parts[0] : 'mesh';
    const at = top === parts[0] ? parts : ['mesh'];
    mesh.serviceDetail = top === 'mesh' && (['svc', 'edge'].includes(at[1]) ||
      (mesh.walk && mesh.walk.edges === M.edges && (!at[1] || at[1] === 'rest')));
    if (top === 'mesh' && ['app', 'pair', 'addresses'].includes(at[1])) {
      // A pasted route can be the first reference to a lazy peer view.
      if (/^[ab][0-9]+$/.test(at[2])) { apps.view(at[2][0]==='a'?'all':'busy'); }
      const item = (at[1] === 'app' ? apps.nodes : apps.lines).get(at[2]);
      if (item && !item.expanded && apps.addresses) { mesh.unknowns=item.mode; }
      const by = apps.addresses && (at[1] === 'addresses' || (item && item.expanded)) ? 'address' : 'app';
      if (mesh.by !== by) { mesh.by = by; mesh.open.clear(); mesh.refit = true; }
    }
    if (mesh.walk) {
      const w = mesh.walk, sel = meshSel(at);
      if (top !== 'mesh' || w.edges !== (byApp() ? appView().edges : M.edges) ||
          (sel && !['app', 'svc', 'pair', 'edge', 'rest'].includes(sel.kind)) ||
          selNames(sel).some(function (n) { return !w.scope.nodes.has(n); })) {
        mesh.walk = null; mesh.refit = true;
      }
    }
    const screen = top + '/' + (['svc', 'conv', 'thread', 'proc', 'source'].indexOf(top) >= 0 || (top === 'code' && at[1]) ? at[1] : '');
    const way = trail(at), deep = (screen.slice(-1) === '/' ? 1 : way.length);
    fresh = screen !== shown.screen;
    view.replaceChildren(); d.replaceChildren();
    document.querySelector('main').classList.toggle('reading', top === 'code' && !!at[1]);
    markTab(top);
    if (way.length > 1) { view.appendChild(trailBar(way)); }
    const n = Number(at[2]);
    switch (top) {
      case 'mesh': meshDetail(d, at[1], n, at); renderMesh(view, meshSel(at)); break;
      case 'svc': serviceScreenDetail(d, Number(at[1]), at[2], Number(at[3])); renderService(view, Number(at[1]), at[2], Number(at[3])); break;
      case 'convs': renderConvs(view); break;
      case 'conv': stepDetail(d, at[1], Number(at[3])); renderSequence(view, at[1], Number(at[3])); break;
      case 'threads': renderThreads(view); break;
      case 'thread': renderThread(view, Number(at[1])); break;
      case 'procs': renderProcs(view); break;
      case 'proc': renderProc(view, Number(at[1])); break;
      case 'code': if (at[1]) { renderCalls(view, d, Number(at[1]), at[2] === undefined ? -1 : n); } else { renderCode(view); } break;
      case 'source': renderSource(view, d, Number(at[1])); break;
      default: renderHealth(view);
    }
    foldable(d);
    updatePanes();
    if (top === 'proc' || top === 'health') { foldable(view); }
    if (fresh) { zoomScreen(view, deep - shown.depth); }
    if (!patient && top === 'code' && at[1]) { view.scrollTop = fresh ? 0 : scrolled; }
    const line = top === 'source' || (top === 'code' && fresh) ? view.querySelector('tr.sel') : null;
    if (!patient && line) { line.scrollIntoView({ block: 'center' }); }
    shown = { screen: screen, depth: deep };
    // Something on it is still coming in: once more in a moment. A big
    // list waits by itself.
    if (store.missed() && !lister) { waiting = setTimeout(function () { show(here()); keyBar(); }, 100); }
  }
  let waiting = 0;

  function meshDetail(d, kind, i, parts) {
    if (kind === 'app' || kind === 'pair') { appDetail(d, parts); return; }
    if (kind === 'group') { groupDetail(d, parts[2]); return; }
    if (kind === 'rest') { restDetail(d); return; }
    if (kind === 'bundle') { bundleDetail(d, parts[2], parts[3]); return; }
    if (kind === 'svc' && arr(M.services)[i]) {
      const g = groupOf(arr(M.services)[i].name);
      add(d, [button('go into it', function () { location.hash = route(['svc', i]); }, 'e'),
        mesh.open.has(g) ? button('close ' + short(g, 18), function () { toggleGroup(g); }, 'z') : null]);
    }
    if (kind === 'svc') { serviceDetail(d, i); return; }
    if (kind === 'edge') { edgeDetail(d, i); return; }
    if (kind === 'route') { routeDetail(d, i); return; }
    if (kind === 'flag') { flagDetail(d, i); return; }
    if (mesh.walk) {
      const w = mesh.walk;
      if (byApp()) { appList(d, 'Direct connections', w.edges.filter(function (e, i) { return w.scope.visible.has(i); })); }
      else { add(d, [el('h2', '', 'Direct connections'), edgeList(function (e, i) { return w.scope.visible.has(i); })]); }
      return;
    }
    if (byApp() && kind !== 'routes') {
      if (hasIdentities) {
        const rows = arr(M.unlinked_identities);
        add(d, el('p', 'muted', rows.reduce((n,r) => n + r.calls, 0) + ' identity observations without a connection'));
        identityRows(d, 'Unlinked observations', rows);
        identityDetail(d, 'Caller identities', appView().edges);
      }
      if (groupedBy() === 'address' && apps.peers.length) {
        add(d, [el('h2', '', 'Unidentified destinations'), el('p', 'muted', 'All callers and ports combined'),
          longList(apps.peers.length, function (i) {
            const n = apps.peers[i];
            return [link(['mesh', 'app', n.name], appLabel(n.name)), appLabel(n.name) === n.label ? '' : ' (' + n.label + ')', ' · ' + connections(n.incoming)];
          })]);
      }
      appList(d, groupedBy() === 'address' ? 'Connections by address' : 'Connections by app', appView().edges);
      return;
    }
    if (!byApp()) { add(d, [el('h2', '', 'Edges'), edgeList(function () { return true; })]); }
    if (arr(M.routes).length) { add(d, [el('h2', '', 'Routed edges'), routedList()]); }
    const fs = arr((M.health || {}).route_flags);
    if (fs.length) { add(d, [el('h2', '', 'Route flags'), flagList(fs)]); }
  }

  function markTab(top) {
    const on = { conv: 'convs', thread: 'threads', proc: 'procs', svc: 'mesh', source: 'code' }[top] || top;
    for (const a of document.querySelectorAll('#tabs a')) { a.className = a.dataset.tab === on ? 'on' : ''; }
  }

  // mark is the logo (assets/logo.svg) in small: the traced process, its
  // peers, and the one that is joining.
  function mark() {
    const m = svg('svg', { viewBox: '0 0 40 40', 'aria-hidden': 'true' }, 'mark');
    const peers = [[7, 9, 3], [33, 8, 2.5], [9, 33, 2.5], [33, 31, 3]];
    peers.forEach(function (p) { m.appendChild(svg('line', { x1: 20, y1: 20, x2: p[0], y2: p[1] })); });
    peers.forEach(function (p, i) { m.appendChild(svg('circle', { cx: p[0], cy: p[1], r: p[2] }, i === 3 ? 'hot' : '')); });
    m.appendChild(svg('circle', { cx: 20, cy: 20, r: 9 }, 'ring'));
    m.appendChild(svg('circle', { cx: 20, cy: 20, r: 5.5 }));
    return m;
  }

  function buildHeader() {
    const r = M.run || {}, title = document.getElementById('title');
    if (!title.previousElementSibling) { title.parentNode.insertBefore(mark(), title); }
    document.getElementById('run').replaceChildren();
    const projects=arr(r.projects), many=projects.length>4;
    const label=many ? projects.length+' projects' : projects.join('+');
    title.textContent=clean('iormesh · '+label);
    document.title=clean('iormesh '+label);
    const old=title.parentNode.querySelector('.projects');
    const expanded=old?.open;
    old?.remove();
    if (many) {
      const list=el('details','projects',[el('summary','','Show names'),el('div','',projects.join(', '))]);
      list.open=!!expanded;
      list.ontoggle=()=>{list.firstChild.textContent=list.open?'Hide names':'Show names';};
      title.after(list);
    }
    const count = function (n, what) { return el('span', '', [el('b', '', String(n || 0)), ' ' + what]); };
    add(document.getElementById('run'), [count(arr(r.hosts).length, 'hosts'), count(r.sessions, 'sessions'),
      count(r.events, 'events'), el('span', '', (r.first || '') + ' – ' + (r.last || '')),
      // A windowed build's window (task hk4); a full build has none.
      r.window ? el('span', '', 'window ' + r.window) : null,
      M.broken ? el('span', 'warn', 'MODEL UNREADABLE: ' + M.broken) : null]);
    const load = el('span', 'load');
    const tick = function () {
      const p = store.progress();
      load.textContent = 'loading ' + Math.floor(p * 100) + '%';
      if (p < 1) { setTimeout(tick, 100); } else { load.remove(); }
    };
    add(document.getElementById('run'), load);
    tick();
    const nav = document.getElementById('tabs');
    if (nav.firstChild) { return; }
    tabs.forEach(function (t, i) {
      const a = link([t[0]], t[1]); a.dataset.tab = t[0]; nav.appendChild(hint(a, String(i + 1)));
    });
    const g = el('a', '', 'graph.svg'); g.id = 'graph-link'; g.href = diagram('graph.svg'); nav.appendChild(hint(g, String(tabs.length + 1)));
    nav.appendChild(paneControls());
    nav.appendChild(button('keys', openHelp, '?'));
  }

  // selftest renders every route of the model in turn and reports the
  // ones that threw: what the headless-browser check reads
  // (internal/site browser_test.go), and a quick check by hand.
  function selftest() {
    if (store.progress() < 1) { setTimeout(selftest, 50); return; }
    patient = true;
    const routes = [['mesh'], ['convs'], ['threads'], ['procs'], ['health'], ['code']];
    arr(M.services).forEach(function (s, i) { routes.push(['mesh', 'svc', i], ['svc', i]); });
    arr(M.edges).forEach(function (e, i) { routes.push(['mesh', 'edge', i]); });
    arr(M.routes).forEach(function (r, i) { routes.push(['mesh', 'route', i]); });
    arr((M.health || {}).route_flags).forEach(function (f, i) { routes.push(['mesh', 'flag', i]); });
    arr(M.threads).forEach(function (t, i) { routes.push(['thread', i]); });
    arr(M.processes).forEach(function (p, i) {
      routes.push(['proc', i]);
      arr(p.calls).forEach(function (c, k) { routes.push(['code', i, k]); });
    });
    F.forEach(function (f, i) { routes.push(['source', i]); });
    for (const c of arr(M.conversations)) {
      routes.push(['conv', c.id]);
      arr(c.steps).forEach(function (s, n) { routes.push(['conv', c.id, 'step', n + 1]); });
    }
    // Deep links past the lists, or not numbers at all (a pasted or
    // forged hash), must land on their "no such …" guard, not throw or
    // index a prototype.
    const guarded = [['mesh', 'route', 999], ['mesh', 'flag', -1], ['mesh', 'route', '__proto__'], ['mesh', 'group', 'none*'],
      ['mesh', 'bundle', 'g:a', '__proto__'], ['code', 999], ['source', '__proto__']];
    const failed = [];
    for (const r of routes.concat(guarded)) {
      try { show(r.map(String)); } catch (e) { failed.push(r.join('/') + ': ' + e); }
      const seen = new Set();
      for (const n of document.querySelectorAll('[data-key]')) {
        if (seen.has(n.dataset.key)) { failed.push(r.join('/') + ': two controls on key ' + n.dataset.key); }
        seen.add(n.dataset.key);
      }
    }
    for (const r of guarded) {
      show(r.map(String));
      if (document.getElementById('detail').textContent.indexOf('no such') < 0) { failed.push(r.join('/') + ': no guard shown'); }
    }
    // A function's source is shown at its line, on its own screen, in a
    // call tree and beside a step.
    const traced = function (at, f) {
      const src = arr(M.sources)[f.source - 1];
      if (!f.from || !arr(src.lines).length) { return; }
      show(at.map(String));
      const row = document.querySelector('table.source tr.sel td.line');
      if (!row || row.textContent !== clean(src.lines[f.line - 1])) { failed.push(at.join('/') + ': not at its line'); }
    };
    F.forEach(function (f, i) { traced(['source', i], f); });
    arr(M.processes).forEach(function (p, i) { arr(p.calls).forEach(function (c, k) { traced(['code', i, k], F[c.f]); }); });
    for (const c of arr(M.conversations)) {
      arr(c.steps).forEach(function (s, n) {
        const k = arr(s.stack).length ? frameIndex(projectOf(s.ref), s.stack[0]) : -1;
        if (k >= 0) { traced(['conv', c.id, 'step', n + 1], F[k]); }
      });
    }
    // A folded run's detail must say its fields are sums or its first
    // call's (task vg4), and give the query for the whole run.
    for (const c of arr(M.conversations)) {
      arr(c.steps).forEach(function (s, n) {
        if (!(s.count > 1)) { return; }
        show(['conv', c.id, 'step', String(n + 1)]);
        const text = document.getElementById('detail').textContent;
        ['bytes (' + s.count + ' calls)', 'latency (sum of ' + s.count + ' calls)', 'Java stack (first call)',
          'raw event (first of ' + s.count + ')', 'every call of the run'].forEach(function (w) {
          if (text.indexOf(w) < 0) { failed.push(['conv', c.id, 'step', n + 1].join('/') + ': lacks ' + w); }
        });
      });
    }
    checkKeys(failed);
    const shownByHost = hostFilterList(failed);
    routes.push.apply(routes, guarded);
    const out = el('pre', '', failed.length ? 'selftest: FAILED\n' + failed.join('\n') : 'selftest: ok ' + routes.length + ' routes');
    out.id = 'selftest';
    document.getElementById('view').replaceChildren(out, shownByHost);
  }

  // scaletest is the selftest for a large run (#/selftest/scale): no
  // screen may put more on the page than MOST elements, whatever is
  // opened, and what is not on it must still be found.
  function scaletest() {
    if (store.progress() < 1) { setTimeout(scaletest, 50); return; }
    patient = true;
    const MOST = 6000, failed = [];
    const look = function (what) {
      const n = document.querySelectorAll('*').length;
      if (n > MOST) { failed.push(what + ': ' + n + ' elements'); }
    };
    const want = function (ok, what) { if (!ok) { failed.push(what); } };
    for (const tab of tabs) { goTo([tab[0]], true); look(tab[0]); foldAll(); look(tab[0] + ', all open'); foldAll(); }
    goTo(['mesh'], true);
    want(byApp() && mesh.was.boxes.length <= layout.LIMIT + 1, 'app mesh is unbounded');
    if (apps.addresses) {
      nextGrouping();
      want(groupedBy() === 'address' && mesh.was.boxes.length <= layout.LIMIT + 1, 'address mesh is unbounded');
    }
    nextGrouping(); // exercise the existing service families too
    const n = mesh.was.boxes.length, group = mesh.was.boxes.find(function (b) { return b.kind === 'group'; });
    want(n <= layout.LIMIT + 1, 'mesh: ' + n + ' boxes');
    want(!!group, 'mesh: no groups');
    if (group) {
      toggleGroup(group.name); look('open group');
      want(mesh.was.boxes.some(function (b) { return b.name === group.members[0]; }), 'an open group does not show its members');
      toggleGroup(group.name);
    }
    drawMore(); look('more boxes');
    want(mesh.was.boxes.length > n, 'no more boxes drawn');
    // A service of many processes names each of its hosts once.
    const hostsNamed = function (i) {
      goTo(['mesh', 'svc', i], true);
      const row = Array.from(document.querySelectorAll('#detail .kv tr')).find(function (r) { return r.firstChild.textContent === 'hosts'; });
      return row ? row.lastChild.textContent : '';
    };
    want(hostsNamed(0) === 'node000', 'hosts of service 0: ' + hostsNamed(0));
    want(hostsNamed(1) === 'node001, node002', 'hosts of service 1: ' + hostsNamed(1));
    const last = arr(M.threads).length - 1;
    goTo(['threads'], true);
    listState.threads.by = false; render(); goTo(['threads'], true);
    const row = lister.reveal(last);
    want(lister.size() === last + 1 && row && row.querySelector('a').getAttribute('href') === route(['thread', last]), 'the last thread is not in reach');
    look('threads, the last');
    // A full call tree, a call at its end, and a file of 20,000 lines.
    const calls = arr(M.processes[0].calls).length;
    goTo(['code', 0], true); look('a call tree');
    goTo(['code', 0, calls - 1], true); look('the last call');
    want(!!document.querySelector('tr.sel[data-call="' + (calls - 1) + '"]'), 'the last call is not in its tree');
    const above = document.querySelector('table.calls tr.grow button');
    if (above) { above.click(); }
    want(!!document.querySelector('tr[data-call="0"]') && !!document.querySelector('tr.sel[data-call="' + (calls - 1) + '"]'), 'the calls above are not drawn');
    goTo(['source', F.length - 1], true); look('a long file');
    want(!!document.querySelector('#view table.source tr.sel'), 'the traced line is not shown');
    // A text that is only inside the parts.
    filter.text = 'Handler3.java'; filterChanged(); goTo(['convs'], true);
    want(lister.size() >= arr(M.conversations).length, 'a frame in every conversation is found in ' + lister.size());
    filter.text = ''; filterChanged();
    want(store.held() <= 24, store.held() + ' parts held');
    const out = el('pre', '', failed.length ? 'scaletest: FAILED\n' + failed.join('\n') : 'scaletest: ok');
    out.id = 'selftest';
    goTo(['health'], true);
    document.getElementById('view').replaceChildren(out);
  }

  // Check that the mesh and the overview can be driven by keys.
  function checkKeys(failed) {
    const press = function (key) { document.body.dispatchEvent(new KeyboardEvent('keydown', { key: key, bubbles: true, cancelable: true })); };
    goTo(['mesh']);
    const view = document.getElementById('view'), detail = document.getElementById('detail');
    if (dnsNames.size) {
      press('D');
      if (!numeric) { failed.push('D did not restore IP addresses'); }
      press('D');
      if (numeric) { failed.push('D did not restore DNS names'); }
    }
    const tools = panes.tools;
    press('Q');
    if (panes.tools === tools || view.querySelector('#mesh-tools').hidden !== tools) { failed.push('Q did not toggle tools'); }
    press('Q');
    const filters = panes.filters;
    press('F');
    if (panes.filters === filters) { failed.push('F did not toggle filters'); }
    press('m');
    if (!panes.saved || !detail.hidden || view.hidden) { failed.push('full screen did not maximize the mesh'); }
    press('Escape');
    if (panes.saved || detail.hidden || panes.filters === filters) { failed.push('full screen did not restore the layout'); }
    press('F'); press('d');
    if (!detail.hidden) { failed.push('d did not hide details'); }
    press('w');
    if (detail.hidden || !inDetail()) { failed.push('w did not open hidden details'); }
    leaveDetail(); press('V');
    if (!view.hidden || detail.hidden) { failed.push('V did not maximize details'); }
    press('V'); leaveDetail();
    const counts = [1, 100, 1000, 10000].map(function (n) { return layout.lineWidth(n, 10000, false); });
    if (counts.some(function (w, i) { return !w || (i && w <= counts[i - 1]); })) { failed.push('line widths do not increase'); }
    const graph = ['ab', 'ac', 'bd', 'cd', 'de', 'ed', 'ff'].map(function (e) { return { from: e[0], to: e[1] }; });
    const check = function (open, expected) {
      const w = layout.walk(graph, ['a'], new Set(open));
      if (Array.from(w.visible).sort().join('') !== expected) { failed.push('wrong branches for ' + open); }
    };
    check('a', '01'); check('ab', '012'); check('abcd', '012345');
    check('acd', '012345'); check('ad', '01');
    if (canvasItems().length) {
      press('j');
      if (!document.querySelector('#view .sel')) { failed.push('key j selected nothing in the mesh'); }
    }
    if (apps.addresses) {
      goTo(['mesh', 'app', 'unknown']);
      press('z');
      if (appView() !== apps.programs) { failed.push('z exposed addresses in the app view'); }
      press('b');
      if (appView() !== apps.addresses) { failed.push('b did not switch to addresses'); }
    }
    const pair = appView().edges[0];
    if (pair) {
      goTo(['mesh', 'pair', pair.id]);
      if (!document.querySelector('#detail a')) { failed.push('app edge has no port'); }
      press('l'); press('j');
      if (!document.activeElement.matches('#detail a')) { failed.push('no port link by keys'); }
      leaveDetail();
      press('c');
      if (!mesh.walk || mesh.was.boxes.length !== new Set([pair.from, pair.to]).size) { failed.push('c did not isolate the pair'); }
      goTo(['mesh', 'app', pair.from]);
      const canExpand = mesh.walk && mesh.walk.scope.more.has(pair.from);
      if (canExpand) {
        press('z');
        if (!mesh.walk.open.has(pair.from)) { failed.push('z did not expand the node'); }
        press('z');
        if (mesh.walk.open.size) { failed.push('z did not collapse the node'); }
      }
      press('c');
      if (mesh.walk) { failed.push('c did not return to the whole mesh'); }
    }
    if (arr(M.services).length) {
      goTo(['svc', 0]); press('c');
      if (!mesh.walk || byApp() || mesh.walk.roots[0] !== M.services[0].name) { failed.push('c from service'); }
      press('c');
    }
    press('?');
    if (!help.open) { failed.push('key ? did not open the overview'); }
    const search = help.querySelector('input');
    search.value = 'drct cnn'; search.dispatchEvent(new Event('input'));
    if (!help.innerText.includes('direct connections') || help.querySelectorAll('tr:not([hidden])').length !== 1) { failed.push('help search'); }
    press('ArrowDown');
    if (!document.activeElement.matches('.groups tr')) { failed.push('vi did not enter help results'); }
    press('h');
    if (help.open) { failed.push('vi did not close help'); }
    press(';'); press('G');
    if (!document.activeElement.matches('button, a, input, select, summary, pre')) { failed.push('vi did not focus a control'); }
    press('Escape');
    goTo(['selftest'], true);
  }

  // hostFilterList selects each host of the dropdown (a store host
  // directory) in turn and lists, one item per host by its index, what
  // the filter shows: conversation IDs, thread and service indices.
  // The browser test compares the list with the model's expected one,
  // pinned by hand (site_test.go hostFilterWant) rather than restated
  // here. A host the run does not have must show nothing. It restores
  // the filter after.
  function hostFilterList(failed) {
    const saved = filter.host;
    const box = el('ul');
    box.id = 'hostfilter';
    arr(M.run && M.run.hosts).forEach(function (h, i) {
      filter.host = h; filterChanged();
      const s = shownOnHost();
      add(box, el('li', '', 'host ' + i + ': convs ' + s.convs + '; threads ' + s.threads + '; services ' + s.services));
    });
    filter.host = '\u0000no such host'; filterChanged();
    const none = shownOnHost();
    if (none.convs || none.threads || none.services) {
      failed.push('filter host not in the run shows: ' + JSON.stringify(none));
    }
    filter.host = saved; filterChanged();
    return box;
  }

  // shownOnHost is what the current filter shows: the conversations'
  // IDs and the threads' and services' indices, space-separated.
  function shownOnHost() {
    const idx = function (list, shown) {
      return arr(list).map(function (x, i) { return shown(x) ? String(i) : ''; }).filter(Boolean).join(' ');
    };
    return {
      convs: arr(M.conversations).filter(convShown).map(function (c) { return c.id; }).join(' '),
      threads: idx(M.threads, storyShown), services: idx(M.services, serviceShown),
    };
  }

  // Replace model indexes together. Numeric deep links belong to one run.
  function replaceModel(data, id) {
    // A build can change both the drawing bounds and the meaning of
    // numeric route IDs. Start its overview fitted to the new bounds.
    views.clear();
    lastView = { key: '', st: null, pz: null };
    revision = id;
    store.replace(data);
    M = store.model;
    refreshIdentityFilters();
    dnsNames = new Map(Object.entries(M.dns_names || {}));
    dnsLabels = new Map(Object.entries(M.dns_labels || {}));
    indexProcesses();
    names = meshNames();
    hostNames = new Map(arr((M.health || {}).sessions).map(function (s) { return [s.host_id, s.host]; }));
    serviceAt.clear(); storyAt.clear(); shut.clear();
    arr(M.services).forEach(function (s, i) { if (!serviceAt.has(s.name)) { serviceAt.set(s.name, i); } });
    arr(M.threads).forEach(function (t, i) { if (!storyAt.has(laneKey(t))) { storyAt.set(laneKey(t), i); } });
    convAt = new Map(arr(M.conversations).map(function (c) { return [c.id, c]; }));
    F = arr(M.functions);
    frameAt = new Map(F.map(function (f, i) { return [frameKey(f.project, f.text), i]; }));
    code.whole.clear(); code.shut.clear(); code.span.clear();
    const g = document.getElementById('graph-link');
    g.href = diagram('graph.svg'); g.hidden = id < 1;
    fields.host.replaceChildren(option('', 'all hosts'));
    for (const h of arr(M.run && M.run.hosts)) { fields.host.appendChild(option(h, h)); }
    fields.host.value = filter.host;
    if (!fields.host.value) { fields.host.value = filter.host = ''; }
    filterChanged(); buildHeader();
  }

  function resetApps(model) {
    apps = appGraph(model);
    if (mesh.by === 'address' && !apps.addresses) { mesh.by = 'app'; }
    mesh.walk = null; mesh.open.clear(); mesh.serviceDetail = false;
    clearTimeout(syncTimer); pendingHash = ''; depth = 0;
    history.replaceState({ depth: 0 }, '', location.pathname + '#/mesh');
    render();
  }

  buildHeader();
  buildFilters();
  const live = typeof startLive === 'function' ? startLive({ el, add, button, overview, clean, copy, svg, route, render, here, boxRoute, filter,
    fields, panes, mesh, filterChanged, hostsOfService, startWalk, branch, byApp, groupedBy,
    appView, appLabel, serviceIndex, redrawMesh, replaceModel, resetApps,
    project: model => { apps = appGraph(model); },
    model: () => M, revision: () => revision, apps: () => apps, names: () => dnsNames,
    peerLabel, hostNames: () => hostNames, getNumeric: () => numeric, setNumeric: v => { numeric = v; },
    selected: () => here()[0] === 'mesh' ? selNames(meshSel(here())) : [],
    showKeys: openHelp,
    idle: function () { return !mesh.walk && !mesh.open.size && mesh.limit === layout.LIMIT &&
      (!lastView.pz || lastView.pz.atFit()) && !numeric &&
      !filter.authType && !filter.authOutcome && !filter.text && !filter.host && !filter.from && !filter.to &&
      !panes.saved && !panes.only && !document.querySelector('dialog[open]') &&
      !document.activeElement.matches('input, select') && here().length <= 1 && (here()[0] || 'mesh') === 'mesh'; }
  }) : null;
  const help = buildHelp(), bar = buildKeyBar();
  startKeys();
  render();
})();
