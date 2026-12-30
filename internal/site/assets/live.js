// Only the controller's live page includes this script. The timer belongs
// to the controller, so a hidden tab or a second window cannot change it.
function startLive(ui) {
  'use strict';
  const { el, add, button, clean } = ui;
  let state, selected, online = false, sending = false, lastRows = '';
  const bar = el('div', 'live-bar'), pulse = el('strong', 'live-pulse', 'Connecting');
  const summary = el('span'), clock = el('span', 'muted'), alert = el('span', 'warn');
  const hosts = button('Hosts', function () { openHost(); }, 'H');
  const refresh = button('Refresh', function () { send({ Action: 'refresh' }); }, 'R');
  const pause = button('Pause', function () { send({ Action: state.Paused ? 'resume' : 'pause' }); }, 'P');
  const latest = button('New mesh', update, 'U');
  latest.hidden = true;
  refresh.title = 'Check tracer status, collect ready segments and rebuild the mesh';
  pause.title = 'Pause or resume the one-minute schedule. A running job finishes.';
  latest.title = 'Return to the latest mesh overview';
  alert.setAttribute('role', 'status');
  add(bar, [pulse, hosts, summary, clock, latest, refresh, pause, alert]);
  document.getElementById('tabs').before(bar);

  const dialog = el('dialog', 'live-hosts'), list = el('div', 'live-list'), detail = el('section', 'live-item');
  const head = el('h2', '', 'Hosts and tracers'), info = el('p', 'muted'), output = el('pre');
  const log = el('details', 'live-log', [el('summary', '', 'Command output'), output]);
  const query = el('input');
  query.placeholder = 'Filter hosts and projects';
  query.setAttribute('aria-label', query.placeholder);
  const close = button('Close', function () { dialog.close(); });
  dialog.setAttribute('aria-label', head.textContent);
  add(dialog, [el('div', 'help-head', [head, close]), info, query,
    el('div', 'live-grid', [list, detail]), log]);
  document.body.appendChild(dialog);
  ui.overview.push(['Live controller', [
    [['H'], 'hosts, tracer states and command output'], [['R'], 'check, collect and rebuild now'],
    [['P'], 'pause or resume minute updates'], [['U'], 'show the newest mesh'],
    [['I'], 'in Hosts, review and confirm deployment to the selected host and project'],
    [['esc'], 'close Hosts']]]);

  function time(ms) { return ms ? new Date(ms).toLocaleTimeString() : '—'; }
  function update() {
    // IDs in a drill-down belong to one run. Never carry them into a
    // different snapshot, where the same index may mean a different host.
    history.replaceState(null, '', location.pathname + '#/mesh');
    location.reload();
  }
  function matches(h) {
    return (state.States || []).filter(function (s) { return s.Entry === h.Target && s.Project === h.Project; });
  }
  function badge(s) {
    const tone = s.Failed ? 'bad' : s.State === 'running' ? 'good' : 'idle';
    return el('span', 'live-state ' + tone, s.Failed ? 'error' : s.State === 'none' ? 'not started' : s.State);
  }
  function openHost(name, project) {
    const all = state && state.Hosts || [];
    selected = name ? all.find(function (h) {
      return h.Target === name && (!project || h.Project === project);
    }) : all[0];
    query.value = '';
    if (!dialog.open) { dialog.showModal(); }
    rows();
    if (name && selected) { list.querySelector('[aria-pressed=true]').focus(); } else { query.focus(); }
  }
  function rows(filtering) {
    list.replaceChildren(); detail.replaceChildren();
    const q = query.value.trim().toLowerCase();
    const shown = (state && state.Hosts || []).filter(function (h) {
      return (h.Target + ' ' + h.Project).toLowerCase().includes(q);
    });
    selected = shown.find(function (h) {
      return selected && selected.Target === h.Target && selected.Project === h.Project;
    }) || (filtering ? shown[0] : null);
    if (!shown.length) {
      add(list, el('p', 'muted', q ? 'No matching registration' : 'No registered hosts in this view'));
      add(detail, el('p', '', 'Register with iormeshctl add and install with bootstrap, then refresh.'));
      return;
    }
    for (const h of shown) {
      const row = button(h.Target, function () {
        selected = h; rows(); list.querySelector('[aria-pressed=true]').focus();
      });
      row.setAttribute('aria-pressed', String(h === selected));
      const states = matches(h);
      const n = states.find(function (s) { return s.Failed; }) || states[0];
      add(row, [el('small', '', h.Project), n ? badge(n) : el('span', 'muted', 'unchecked')]);
      list.appendChild(row);
    }
    const h = selected;
    if (!h) {
      add(detail, el('p', '', 'No matching registration. Select a host and project from the list.'));
      return;
    }
    add(detail, [el('h3', '', h.Target), el('p', '', [el('b', '', h.Project), ' · ', h.Traces])]);
    if (h.Flags && h.Flags !== '-') { add(detail, el('code', '', h.Flags)); }
    if (h.Note && h.Note !== '-') { add(detail, el('p', 'muted', h.Note)); }
    for (const s of matches(h)) {
      add(detail, el('p', '', [badge(s), s.Target !== h.Target ? ' ' + s.Target : '',
        s.Version !== '-' ? ' · version ' + s.Version : '',
        s.Uncollected !== '-' ? ' · ' + s.Uncollected + ' ready' : '']));
      for (const [k,v] of [['Ends',s.EndsBy],['End reason',s.EndReason],['Note',s.Remark]]) {
        if (v && v !== '-') { add(detail, el('div', '', [el('b', '', k + ' '), v])); }
      }
    }
    if (h.Pod) {
      add(detail, el('p', 'muted', 'Use iormeshctl deploy with the appropriate Kubernetes options for pods.'));
    } else {
      const deploy = button('Deploy tracer', function () { review(h); }, 'I');
      deploy.disabled = !online || sending || !!state.Job || !!state.StatusError;
      add(detail, [el('p', '', deploy), el('small', 'muted', 'Requires bootstrap and a signed build. Review before starting.')]);
    }
  }
  function review(h) {
    if (!dialog.open || h !== selected || sending || !online || state.Job || state.StatusError) { return; }
    const text = ['Deploy the signed tracer?', '', 'Host    ' + h.Target, 'Project    ' + h.Project,
      'Trace    ' + h.Traces, 'Flags    ' + h.Flags, '',
      'This can upgrade the tracer and restart the session if its build or settings changed.'];
    if (window.confirm(text.map(clean).join('\n'))) {
      log.open = true;
      send({ Action: 'deploy', Target: h.Target, Project: h.Project, Checked: state.Checked });
    }
  }
  query.addEventListener('input', function () { rows(true); });
  dialog.addEventListener('keydown', function (ev) {
    ev.stopPropagation();
    if (ev.ctrlKey || ev.metaKey || ev.altKey || ev.repeat) { return; }
    if (ev.key === 'Enter' && ev.target === query) {
      ev.preventDefault(); list.querySelector('[aria-pressed=true]')?.focus(); return;
    }
    if (ev.key === 'Escape') { ev.preventDefault(); dialog.close(); return; }
    if (ev.target === query) { return; }
    const b = { I: detail.querySelector('[data-key=I]'), R: refresh, P: pause, H: close }[ev.key];
    if (b && b.click) { ev.preventDefault(); b.click(); }
  });

  function paint() {
    const busy = sending || !!state?.Job;
    refresh.disabled = !online || busy;
    pause.disabled = !online || sending;
    hosts.disabled = !state;
    pulse.textContent = !online ? 'Disconnected' : busy ? clean(state.Job || 'Sending') : state.Paused ? 'Paused' : 'Live';
    pulse.className = 'live-pulse ' + (!online ? 'bad' : busy || state.Paused ? 'idle' : 'good');
    if (!state) { return; }
    pause.firstChild.textContent = state.Paused ? 'Resume' : 'Pause';
    const states = state.States || [];
    const running = states.filter(function (s) { return s.State === 'running' && !s.Failed; }).length;
    const failed = states.filter(function (s) { return s.Failed; }).length;
    summary.textContent = running + ' / ' + states.length + ' running' + (failed ? ' · ' + failed + (failed === 1 ? ' error' : ' errors') : '');
    const next = Math.max(0, Math.ceil((state.Next - Date.now()) / 1000));
    clock.textContent = 'Checked ' + time(state.Checked) + (state.Paused ? '' : ' · next in ' + next + 's');
    const warning = !online ? 'Controller unavailable. Showing last results.' : state.StatusError || state.BuildError || '';
    alert.textContent = clean(warning);
    info.textContent = clean([pulse.textContent, summary.textContent, clock.textContent, 'Mesh ' + time(state.Refreshed), warning].filter(Boolean).join(' · '));
    output.textContent = [state.Deployment, state.Refresh].filter(Boolean).join('\n\n').split('\n').map(clean).join('\n');
    latest.hidden = !online || state.Revision === liveRevision;
    if (!latest.hidden && !state.Paused && ui.idle() && !document.hidden) { update(); }
    const key = [state.Checked, state.Job, online, sending].join('/');
    if (dialog.open && lastRows !== key) { rows(); }
    lastRows = key;
  }
  let serial = 0;
  async function poll() {
    const id = ++serial;
    try {
      const res = await fetch('state', { cache: 'no-store', signal: AbortSignal.timeout(6000) });
      if (!res.ok) { throw new Error('status unavailable'); }
      const data = await res.json();
      if (id !== serial) { return; }
      state = data; online = true;
    } catch (e) {
      if (id !== serial) { return; }
      online = false;
    }
    paint();
  }
  async function send(action) {
    if (!online || sending) { return; }
    sending = true; paint();
    try {
      const res = await fetch('action', { method: 'POST', headers: { 'Content-Type': 'application/json', 'X-Iormesh-Live': '1' },
        body: JSON.stringify(action), signal: AbortSignal.timeout(10000) });
      if (!res.ok) { throw new Error(await res.text()); }
    } catch (e) { window.alert(clean(e.message)); }
    finally { sending = false; poll(); }
  }
  refresh.disabled = pause.disabled = hosts.disabled = true;
  poll();
  setInterval(poll, 2500);
  return { host: function (name, project) {
    return button(name, function () { openHost(name, project); });
  } };
}
