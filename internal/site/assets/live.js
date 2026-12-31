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
  pause.title = 'Pause or resume scheduled checks and collection. A running job finishes.';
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
  add(dialog,el('p','vi-guide','j/k move · l actions · h back · / search'));
  document.body.appendChild(dialog);
  ui.overview.push(['Live controller', [
    [['H'], 'hosts, tracer states and command output'], [['R'], 'check, collect and rebuild now'],
    [['P'], 'pause or resume minute updates'], [['U'], 'show the newest mesh'],
    [['I'], 'in Hosts, review and confirm deployment to the selected host and project'],
    [['esc'], 'close Hosts']]]);

  function time(ms) { return ms ? new Date(ms).toLocaleTimeString() : '—'; }
  function update() { workspace.load(''); }
  function focus(h, once) {
    if (h && (once || state.Sync) && !workspace.past()) {
      send({Action:once?'send':'focus',Target:h.Target,Project:h.Project});
    }
  }
  const ask=(text,action,initial)=>liveQuestion(ui,text,action,initial);
  async function collect(h) {
    const checked=state.Checked;
    if (!await ask(['Collect '+h.Project+' from '+h.Target+'?', 'Finished segments move to the controller and the mesh rebuilds.'],'Collect')) {return;}
    dialog.close();
    workspace.run({Action:'collect',Target:h.Target,Project:h.Project,Checked:checked});
  }
  function matches(h) {
    return (state.States || []).filter(function (s) { return s.Entry === h.Target && s.Project === h.Project; });
  }
  function badge(s) {
    const tone = s.Failed ? 'bad' : s.State === 'running' ? 'good' : 'idle';
    return el('span', 'live-state ' + tone, s.Failed ? 'error' : s.State === 'none' ? 'not started' : s.State);
  }
  const visited=[];
  function rememberHost() {
    visited.push({host:selected && {Target:selected.Target, Project:selected.Project},query:query.value});
    if (visited.length>100) {visited.shift();}
  }
  dialog.stepBack=function () {
    const last=visited.pop();
    if (!last) { return workspace.previousMenu(); }
    selected=last.host;
    query.value=last.query;
    rows();
    viFocus(list.querySelector('[aria-pressed=true]') || query);
    return true;
  };
  function openHost(name, project, remote) {
    visited.length=0;
    const all = state && state.Hosts || [];
    selected = name ? all.find(function (h) {
      return h.Target === name && (!project || h.Project === project);
    }) : all[0];
    query.value = '';
    if (!dialog.open) { dialog.showModal(); }
    rows();
    if (name && !remote && selected) { focus(selected,false); }
    if (selected) { viFocus(list.querySelector('[aria-pressed=true]')); } else { query.focus(); }
  }
  function hostCommands(h) {
    workspace.hostCommands(h,()=>{
      dialog.showModal();
      rows();
      viFocus(list.querySelector('[aria-pressed=true]') || query);
    });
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
      if (!workspace.past()) { add(detail,button('Controller commands',()=>hostCommands())); }
      return;
    }
    for (const h of shown) {
      const row = button(h.Target, function () {
        if (h!==selected) { rememberHost(); }
        selected = h; focus(h,false); rows(); list.querySelector('[aria-pressed=true]').focus();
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
    if (workspace.past()) { add(detail, el('p','muted','Current registrations · return to live for actions.'));return; }
    add(detail,button('Host commands',()=>hostCommands(h)));
    if (state.Terminal) {add(detail,button('Open in TUI',()=>{if (dialog.open && h===selected) {focus(h,true);}},'O'));}
    if (h.Pod) {
      add(detail, el('p', 'muted', 'Use iormeshctl deploy with the appropriate Kubernetes options for pods.'));
    } else {
      const deploy = button('Deploy tracer', function () { review(h); }, 'I');
      deploy.disabled = !online || sending || !!state.Job || !!state.StatusError;
      const get = button('Collect now',()=>{if (dialog.open && h===selected) {collect(h);}},'C');
      get.disabled=!online || sending || !!state.StatusError;
      add(detail, [el('p', '', [deploy, get]), el('small', 'muted', 'Requires bootstrap and a signed build. Review before starting.')]);
    }
  }
  async function review(h) {
    const checked=state.Checked;
    if (!dialog.open || h !== selected || sending || !online || state.Job || state.StatusError) { return; }
    const text = ['Deploy the signed tracer?', '', 'Host    ' + h.Target, 'Project    ' + h.Project,
      'Trace    ' + h.Traces, 'Flags    ' + h.Flags, '',
      'This can upgrade the tracer and restart the session if its build or settings changed.'];
    if (await ask(text,'Deploy tracer')) {
      log.open = true;
      send({ Action: 'deploy', Target: h.Target, Project: h.Project, Checked: checked });
    }
  }
  query.addEventListener('focus',function () {
    query.onbeforeinput=function () { rememberHost(); query.onbeforeinput=null; };
  });
  query.addEventListener('input', function () { rows(true); });
  dialog.addEventListener('keydown', function (ev) {
    ev.stopPropagation();
    if (ev.ctrlKey || ev.metaKey || ev.altKey || ev.repeat) { return; }
    if (ev.key === 'Enter' && ev.target === query) {
      ev.preventDefault(); list.querySelector('[aria-pressed=true]')?.focus(); return;
    }
    if (ev.key === 'Escape') { ev.preventDefault(); if (!dialog.stepBack()) { dialog.close(); } return; }
    if (ev.target === query) { return; }
    const b = { C:detail.querySelector('[data-key=C]'), O:detail.querySelector('[data-key=O]'), I: detail.querySelector('[data-key=I]'), R: refresh, P: pause, H: close }[ev.key];
    if (b && b.click) { ev.preventDefault(); b.click(); }
  });

  const workspace=liveWorkspace(ui,{bar,alert,hostsDialog:dialog,host:openHost,state:()=>state||{},send,paint,post,focus,collect,ask});
  let pending=false;
  function followOverview() {
    if (!latest.hidden && !state.Paused && !workspace.comparing() && ui.idle() && !document.hidden && !pending) {
      pending=true;
      workspace.load('',true).finally(()=>{pending=false;});
    }
  }
  function paint() {
    const busy = sending || !!state?.Job;
    refresh.disabled = !online || busy || workspace.past();
    pause.disabled = !online || sending || workspace.past();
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
    latest.hidden = !online || state.Revision === ui.revision() || workspace.past();
    workspace.paint();
    followOverview();
    const key = [state.Checked, state.Job, online, sending, workspace.past()].join('/');
    if (dialog.open && lastRows !== key) {
      const focused=document.activeElement, index=Array.from(list.children).indexOf(focused);
      const action=detail.contains(focused) && focused.tagName==='BUTTON' ? focused.firstChild.textContent : '';
      rows();
      if (index>=0) { list.children[index]?.focus(); }
      if (action) { Array.from(detail.querySelectorAll('button')).find(b=>b.firstChild.textContent===action)?.focus(); }
    }
    lastRows = key;
  }
  function post(action) {
    return {method:'POST',headers:{'Content-Type':'application/json','X-Iormesh-Live':'1'},
      body:JSON.stringify(action),signal:AbortSignal.timeout(10000)};
  }
  async function send(action) {
    if (!online || sending || workspace.past()) {return;}
    sending=true;
    try {
      const res=await fetch('action',post(action));
      if (!res.ok) {throw new Error(await res.text());}
    } catch (e) {window.alert(clean(e.message));}
    finally {sending=false;paint();}
  }
  refresh.disabled = pause.disabled = hosts.disabled = true;
  const stream=new EventSource('events');
  window.addEventListener('pagehide',()=>stream.close());
  window.addEventListener('pageshow',ev=>{if(ev.persisted){location.reload();}});
  stream.onmessage=function(ev) {
    state=JSON.parse(ev.data);online=true;paint();
  };
  stream.onerror=function(){online=false;paint();};
  setInterval(function(){
    if (online && state && !state.Paused) {
      clock.textContent='Checked '+time(state.Checked)+' · next in '+Math.max(0,Math.ceil((state.Next-Date.now())/1000))+'s';
      // Showing the update button can resize the canvas. Recheck once
      // it has fitted itself, even if no further events arrive.
      followOverview();
    }
  },1000);
  document.addEventListener('visibilitychange',()=>{if (!document.hidden) {paint();}});
  return { ...workspace, host: function (name, project) {
    return workspace.past() ? name : button(name, function () { openHost(name, project); });
  } };
}
