// The same actions drive the command palette, node menus and panel buttons.
function liveWorkspace(ui, api) {
  'use strict';
  const { el, add, button, clean } = ui;
  let past='', busy=false, compareText='', lastSelection, currentJob, queuedFocus;
  let baseline='', displayed='', restoring=false;
  const panel=el('dialog','live-tools'), title=el('h2'), body=el('div','live-body');
  add(panel,[el('div','help-head',[title,button('Close',close)]),body,el('div','vi-guide','j/k move · g/G ends · l open · i edit · h back · / search · ↓ results')]);
  panel.addEventListener('keydown', function(ev) {
    ev.stopPropagation();
    if (ev.key==='Escape') {ev.preventDefault();if (!panel.stepBack()) {close();}}
  });
  document.body.appendChild(panel);
  // Keep the search and selection only while drilling into this menu.
  // Never retrace a command by activating the choice that led here.
  const menus=[];
  function forgetMenus() {
    if (!panel.open && !api.hostsDialog.open) { menus.length=0; }
  }
  panel.addEventListener('close',forgetMenus);
  api.hostsDialog.addEventListener('close',forgetMenus);
  function previousMenu() {
    const previous=menus.pop();
    if (!previous) { return false; }
    if (api.hostsDialog.open) { api.hostsDialog.close(); }
    previous();
    return true;
  }
  panel.stepBack=function () {
    if (body.querySelector('[data-vi-back]:not([data-vi-back=commands])')) { return false; }
    return previousMenu();
  };
  function close() { if (panel.open) { panel.close(); } }
  function open(label) {
    title.textContent=clean(label);
    panel.setAttribute('aria-label',clean(label));
    body.replaceChildren();
    if (!panel.open) {panel.showModal();}
    body.scrollTop=0;
    return body;
  }
  function message(text) {
    api.alert.textContent=clean(text);
    if (panel.open) { add(body,el('p','warn',text)); }
  }
  function choices(label,entries,normal,search='',index=0) {
    open(label);
    const input=el('input'), list=el('div','live-choices');
    input.value=search;
    input.placeholder='Search actions…'; input.setAttribute('aria-label',input.placeholder);
    add(body,[input,list]);
    let at=0;
    function draw() {
      list.replaceChildren();
      const q=input.value.trim().toLowerCase().replace(/\s+/g,' ');
      const hits=[];
      for (const entry of entries) {
        const [name,,key]=entry;
        const text=(name+' '+(key||'')).toLowerCase();
        let pos=0;
        if (![...q.replace(/\s/g,'')].every(c=>{const i=text.indexOf(c,pos);pos=i+1;return i>=0;})) {continue;}
        const exact=name.split(' · ')[0].toLowerCase();
        const rank=!q || exact===q ? 0 : exact.startsWith(q) ? 1 : text.includes(q) ? 2 : 3;
        hits.push({rank,entry});
      }
      for (const {entry:[name,fn,key]} of hits.sort((a,b)=>a.rank-b.rank)) {
        const b=button(name,function(){
          const index=Array.from(list.children).indexOf(b), search=input.value;
          close();fn();
          if (panel.open || api.hostsDialog.open) { menus.push(()=>choices(label,entries,true,search,index)); }
        });
        if (key) {add(b,el('kbd','',key));}
        add(list,b);
      }
      at=0;
      if (!list.children.length) {add(list,el('p','muted','No matching actions'));} else {select(0);}
    }
    function select(i) {
      const bs=list.querySelectorAll('button');
      if (!bs.length) {return;}
      at=(i+bs.length)%bs.length;
      bs.forEach((b,k)=>b.classList.toggle('chosen',k===at));
      bs[at].scrollIntoView({block:'nearest'});
    }
    input.oninput=draw;
    input.onkeydown=function(ev) {
      if (ev.key==='Enter') {ev.preventDefault();list.querySelector('.chosen')?.click();}
      if (['ArrowDown','ArrowUp'].includes(ev.key)) {ev.preventDefault();select(at+(ev.key==='ArrowDown'?1:-1));}
    };
    draw();select(index);if (normal) {viFocus(list.querySelector('.chosen') || input);} else {input.focus();}
  }

  const forms=commandForms(ui,{...api,open,close,get,choices,activity,past:()=>!!past});
  const graph=createLiveMesh(ui,Object.assign(api,{open,close,message,choices,past:()=>!!past,activity,run}));
  const log=el('section','activity'), items=el('div','activity-list'), detail=el('div','activity-detail');
  const logTitle=el('strong','','Activity'), collapse=button('↓ Hide activity',()=>activity(false));
  add(log,[el('div','help-head',[logTitle,collapse]),el('div','activity-grid',[items,detail])]);
  log.hidden=true;log.id='activity';
  document.querySelector('main').after(log);
  const show=button('↑ Show activity',()=>activity(log.hidden),'A');
  show.classList.add('live-toggle'); show.setAttribute('aria-controls',log.id);
  show.setAttribute('aria-expanded','false');
  const commands=button('Control center',palette,'Ctrl+K');
  const timeline=button('Timeline',historyPanel,'T');
  const saved=button('Workspace',workspacePanel,'W');
  const fold=button('↑ Hide controls',()=>foldBar(!api.bar.classList.contains('compact')),'B');
  fold.classList.add('live-toggle');fold.setAttribute('aria-expanded','true');
  const banner=el('div','live-banner');
  banner.hidden=true;
  api.bar.after(banner);
  add(api.bar,[commands,timeline,saved,show,fold]);
  api.bar.appendChild(api.alert);
  function foldBar(on) {
    api.bar.classList.toggle('compact',on);
    fold.firstChild.textContent=on?'↓ Show controls':'↑ Hide controls';
    fold.setAttribute('aria-expanded',String(!on));
  }
  const narrow = matchMedia('(max-width: 800px)');
  foldBar(narrow.matches);
  let restore = null;
  document.body.addEventListener('panechange', function () {
    if (restoring) { return; }
    if (ui.panes.saved && !restore) {
      restore = { folded: api.bar.classList.contains('compact'), log: !log.hidden };
      foldBar(true); activity(false);
    } else if (!ui.panes.saved && restore) {
      foldBar(restore.folded); activity(restore.log); restore = null;
    }
  });
  function activity(on,latest) {
    if (latest) {currentJob=null;}
    log.hidden=!on;
    if (on) {api.alert.textContent='';}
    else if (api.state().BuildError || api.state().StatusError) {api.alert.textContent=clean(api.state().StatusError || api.state().BuildError);}
    show.firstChild.textContent=on?'↓ Hide activity':'↑ Show activity';
    show.setAttribute('aria-expanded',String(on));
    if (on) {
      paintJobs();
      if (!document.querySelector('dialog[open]')) { viFocus(items.querySelector('[aria-pressed=true]') || collapse); }
    }
  }
  function fmt(t) { return new Date(t).toLocaleTimeString(); }
  function paintJobs() {
    const jobs=api.state().Activity || [];
    const item=jobs.find(j=>j.ID===currentJob)||jobs[0];
    const scroll=items.scrollTop;
    const focused=log.contains(document.activeElement) ? document.activeElement : null;
    items.replaceChildren();
    if (!jobs.length) {add(items,el('p','muted','No commands yet'));detail.replaceChildren();return;}
    logTitle.textContent='Activity · '+jobs.filter(j=>!j.Ended).length+' active or queued';
    for (const j of jobs) {
      const b=button(j.Title,()=>{currentJob=j.ID;paintJobs();});
      b.dataset.job=String(j.ID); b.setAttribute('aria-pressed',String(j===item));
      add(b,[el('small','',j.Source+' · '+(j.Started?fmt(j.Started):'waiting')),el('span','live-state '+j.State,j.State)]);
      add(items,b);
    }
    items.scrollTop=scroll;
    const old=detail.querySelector('pre');
    const keep=old && old.scrollHeight-old.scrollTop-old.clientHeight>10 && detail.dataset.id===String(item.ID);
    const pre=el('pre');pre.textContent=(item.Output || 'Waiting for output…').split('\n').map(clean).join('\n');
    const summary=el('div','help-head',[el('strong','',item.Title),
      el('small','muted',item.Started ? ((item.Ended||Date.now())-item.Started)/1000+'s · '+item.State : item.State)]);
    if (!past && item.State==='failed' && item.Action && item.Action!=='name' && item.Action!=='read') {
      add(summary,button(item.Action==='deploy'?'Review again':'Retry',()=> {
        if (item.Action==='project') {palette();}
        else if (['deploy','collect'].includes(item.Action)) {api.host(item.Target,item.Project);}
        else {run({Action:item.Action,Target:item.Target,Revision:ui.revision()});}
      }));
    }
    const offset=keep?old.scrollTop:0;
    detail.replaceChildren(summary,pre);detail.dataset.id=String(item.ID);
    pre.tabIndex=0;
    if (focused && !focused.isConnected) {
      const target = focused===old ? pre : items.querySelector('[data-job="'+focused.dataset.job+'"]') || detail.querySelector('button') || pre;
      target.focus({preventScroll:true});
    }
    pre.scrollTop=keep?offset:pre.scrollHeight;
  }
  function run(action) {
    if (past) {message('Return to live before running commands.');return;}
    close();currentJob=null;activity(true);api.send(action);
  }
  async function get(path,payload) {
    const res=await fetch(path,payload ? api.post(payload) : {cache:'no-store'});
    if (!res.ok) {throw new Error(await res.text());}
    return {data:await res.json(),revision:Number(res.headers.get('X-Revision'))};
  }
  function status() {
    banner.replaceChildren();banner.hidden=!past && !compareText;
    if (past) {
      add(banner,[el('strong','','Read-only · '+stamp(past)),button('Return to live',()=>load(''))]);
    }
    if (compareText) {
      add(banner,[el('span','',compareText),button('Clear comparison',()=>{graph.compare(null);baseline=compareText='';status();ui.render();})]);
    }
  }
  function stamp(id) {
    const m=/^(\d{4})(\d\d)(\d\d)T(\d\d)(\d\d)(\d\d)Z-([0-9a-f]{6})/.exec(id);
    return m ? m[1]+'-'+m[2]+'-'+m[3]+' '+m[4]+':'+m[5]+':'+m[6]+' UTC · '+m[7] : id;
  }
  async function load(id,auto,slot) {
    if (busy) {return;}
    busy=true;
    try {
      const {data,revision}=await get(id?'history/'+encodeURIComponent(id):'data');
      if (slot && (!panel.open || !slot.isConnected)) {return;}
      if (auto && (graph.comparing() || !ui.idle() || api.state().Paused || document.hidden || past)) {return;}
      if (!data.Model?.run || !data.Parts) {throw new Error('Cannot read this build');}
      graph.compare(ui.model(),false);baseline=compareText='';
      past=id;displayed='';close();
      ui.replaceModel(data,id?-1:revision);
      graph.apply();status();
    } catch (e) {message(e.message);}
    finally {busy=false;api.paint();}
  }
  function compare(id,model) {
    baseline=id;
    compareText='Since '+stamp(id)+' · '+graph.compare(model,true);
  }
  function viewState() {
    return { graph:graph.choices(), folded:api.bar.classList.contains('compact'), log:!log.hidden,
      currentJob, restore, past, baseline, run:past || displayed, revision:ui.revision() };
  }
  // An undo across builds reads a snapshot. Never run a controller action
  // or apply a numeric route to a newer build.
  function restoreView(s,draw) {
    // If live advanced, the old run can still be opened read-only.
    const target=s.past || (s.revision!==ui.revision() && s.revision!==api.state().Revision && s.run) || '';
    const changed = past!==target || (!target && ui.revision()!==s.revision);
    function apply() {
      restoring=true;
      try {
        graph.restoreChoices(s.graph);
        currentJob=s.currentJob;
        restore=s.restore;
        foldBar(s.folded); activity(s.log);
        status(); draw();
      } finally { restoring=false; }
    }
    if (!changed && baseline===s.baseline) { apply(); return; }
    async function read() {
      if (busy) { message('A build is loading. Try Escape again when it finishes.'); return false; }
      busy=true;
      try {
        const base=s.baseline && await get('history/'+encodeURIComponent(s.baseline));
        if (changed) {
          const {data,revision}=await get(target?'history/'+encodeURIComponent(target):'data');
          if (!target && revision!==s.revision) { throw new Error('The previous live build is unavailable.'); }
          if (!data.Model?.run || !data.Parts) { throw new Error('Cannot read this build'); }
          past=target; ui.replaceModel(data,target?-1:revision);
        }
        if (base) { compare(s.baseline,base.data.Model); }
        else { graph.compare(null); baseline=compareText=''; }
        apply();
      } catch (e) { message(e.message); }
      finally { busy=false;api.paint(); }
    }
    return read();
  }
  async function historyPanel() {
    open('Timeline · saved builds');
    const slot=el('div','timeline-controls','Loading builds…');add(body,slot);
    try {
      const {data:ids}=await get('history');
      if (!ids.length) {slot.textContent='No saved builds in this project set yet.';return;}
      const slider=el('input'), label=el('strong'), select=el('select');
      slider.type='range';slider.min=0;slider.max=ids.length-1;slider.value=Math.max(0,ids.indexOf(past||api.state().Run));
      slider.setAttribute('aria-label','Recorded build');
      select.setAttribute('aria-label','Choose build');
      for (const id of ids) {const o=el('option','',stamp(id));o.value=id;add(select,o);}
      function pick() {
        select.value=ids[slider.value];
        label.textContent='Build '+(Number(slider.value)+1)+' of '+ids.length;
      }
      slider.oninput=pick;select.onchange=()=>{slider.value=select.selectedIndex;pick();};pick();
      slot.replaceChildren();
      add(slot,[el('p','muted','Last event time · up to 100 builds from this project set. Compare the displayed mesh with the selected baseline.'),
        label,slider,select,button('Explore read-only',()=>load(select.value,false,slot)),button('Compare with displayed mesh',async()=>{
          try {
            const id=select.value;
            const {data}=await get('history/'+encodeURIComponent(id));
            if (!panel.open || !slot.isConnected) {return;}
            compare(id,data.Model);
            close();status();ui.render();
          } catch(e) {message(e.message);}
        }),button('Return to live',()=>load('',false,slot))]);
    } catch(e) {message(e.message);}
  }
  async function workspacePanel() {
    open('Workspaces');
    const slot=el('div','workspace-list');add(body,slot);
    try {
      const {data:all}=await get('workspaces');
      function draw(entries) {
        slot.replaceChildren();
        const name=el('input');name.placeholder='Name this workspace';name.maxLength=80;
        name.setAttribute('aria-label',name.placeholder);
        async function write(value,settings) {
          if (!value) {name.focus();return;}
          if (entries.some(w=>w.Name===value) && !await api.ask((settings?'Replace ':'Remove ')+value+'?',settings?'Replace':'Remove')) {return;}
          try {const {data}=await get('workspaces',{Name:value,Settings:settings});draw(data);}
          catch(e) {message(e.message);}
        }
        const save=button('Save',()=>write(name.value.trim(),graph.save()));
        name.onkeydown=ev=>{if(ev.key==='Enter'){save.click();}};
        add(slot,[el('p','muted','Save filters, pane layout, line weights, names, peer classifications and node positions for this project set.'),
          name,save,button('Reset view',()=>{close();graph.restore({});})]);
        for (const entry of entries) {
          add(slot,el('div','help-head',[button(entry.Name,()=>{close();graph.restore(entry.Settings);}),
            button('Remove',()=>write(entry.Name))]));
        }
        name.focus();
      }
      draw(all);
    } catch(e) {message(e.message);}
  }
  function settings() {
    open('Live settings');
    const n=el('input');n.type='number';n.min=15;n.max=3600;n.value=api.state().Interval||60;
    const save=button('Apply schedule',()=>{if(n.reportValidity()){api.send({Action:'interval',Interval:Number(n.value)});close();}});
    add(body,[el('label','',['Update every ',n,' seconds ']),save,
      el('p','muted','Shared by the terminal and all tabs. Busy ticks are skipped. Collection moves finished segments to the controller.')]);
    if (api.state().Terminal) {add(body,button(api.state().Sync?'Unlink host selections':'Link host selections',sync));}
    add(body,el('p','muted','Dots show host status · green running, gold deploying, pink error, gray inactive or unchecked. Blue outlines mark new services. Animated lines indicate recent traffic.'));
  }
  function sync() {close();api.send({Action:api.state().Sync?'independent':'sync'});}
  async function palette() {
    const waiting=el('p','muted','Loading actions…');
    add(open('Control center'),waiting);
    const entries=[['Manage hosts and tracers',()=>api.host(),'H'],['Discover observed peers',graph.peers,'E'],
      ['Show or hide activity and command output',()=>activity(log.hidden),'A'],['Timeline and compare builds',historyPanel,'T'],
      ['Save or load workspace',workspacePanel,'W'],['Change line width metric',graph.cycle,'M'],
      ['Reset node positions',graph.reset],['Keyboard shortcuts',ui.showKeys,'?']];
    if (!past) {
      entries.push(['Refresh all selected projects',()=>run({Action:'refresh'}),'R'],['Check tracers',()=>run({Action:'check'}),'J'],
        ['Rebuild from local store',()=>run({Action:'build'}),'K'],
        [api.state().Paused?'Resume collection':'Pause collection',()=>api.send({Action:api.state().Paused?'resume':'pause'}),'P'],
        ['Configure refresh interval',settings,'L']);
      if (api.state().Terminal) {entries.push(['Toggle linked host selection',sync,'S']);}
      for (const h of api.state().Hosts||[]) {
        if (h.Pod) {continue;}
        entries.push(['Collect from '+h.Target+' · '+h.Project,()=>api.collect(h)],
          ['Review deployment · '+h.Target+' · '+h.Project,()=>api.host(h.Target,h.Project)]);
      }
    } else {entries.push(['Return to live',()=>load(''),'U']);}
    for (const project of new Set((api.state().Hosts || []).map(h=>h.Project))) {
      if (!past) {entries.push(['Collect project · '+project,async()=> {
        const checked=api.state().Checked;
        if (await api.ask('Move finished segments for '+project+' from all its registered targets and rebuild?','Collect')) {
          run({Action:'project',Project:project,Checked:checked});
        }
      }]);}
    }
    const selected=ui.selected();
    if (selected.length===1) {entries.unshift(...graph.actionList(selected[0]));}
    for (const id of ['filters','view','detail']) {
      const b=ui.panes.controls[id];if (!b.hidden) {entries.push([b.title,()=>b.click(),b.dataset.key]);}
    }
    entries.push(['Toggle full screen',()=>ui.panes.full.click(),'m']);
    if (!past) {
      entries.unshift(['All controller commands',()=>forms.browse(),':']);
      try { entries.push(...await forms.entries()); }
      catch { entries.push(['Retry loading controller commands',()=>forms.browse()]); }
    }
    if (panel.open && waiting.isConnected) { choices('Control center',entries); }
  }
  function key(ev) {
    if ((ev.ctrlKey || ev.metaKey) && ev.key.toLowerCase()==='k') {palette();return true;}
    if (ev.ctrlKey || ev.metaKey || ev.altKey || ev.target.matches('input, select') || ev.repeat) {return false;}
    if (ev.key==='U' && past) {load('');return true;}
    if (ev.key==='E') {graph.peers();return true;}
    if (past) {return false;}
    const fn={ ':':()=>forms.browse(), L:settings, S:api.state().Terminal?sync:null, J:()=>run({Action:'check'}), K:()=>run({Action:'build'}) }[ev.key];
    if (typeof fn==='function') {fn();return true;}
    return false;
  }
  function paint() {
    const s=api.state();
    if (!past && s.Revision===ui.revision()) { displayed=s.Run || ''; }
    if (!log.hidden) {paintJobs();}
    if (api.alert.textContent && !log.hidden) {api.alert.textContent='';}
    graph.paintDots();
    if (lastSelection!==undefined && s.Selection!==lastSelection && s.Origin==='Terminal') {queuedFocus=[s.Focus,s.FocusProject];}
    lastSelection=s.Selection;
    if (queuedFocus && !past && !panel.open && !document.querySelector('dialog[open]:not(.live-hosts)') && !document.activeElement.matches('input')) {
      const pair=queuedFocus;queuedFocus=null;api.host(...pair,true);
    }
  }
  ui.overview.push(['Live workspace',[
    [[':'],'all iormeshctl forms, preview or send to the terminal'],
    [['Ctrl+K'],'search commands for this selection'],[['X'],'node actions · right-click or select a node'],
    [['A'],'show or hide activity and retry failed operations'],[['B'],'show or hide live controls'],
    [['T'],'timeline and compare saved builds'],[['W'],'load, save or reset workspace'],
    [['M'],'line width by connections, throughput or HTTP events'],[['u'],'restore hidden nodes'],
    [['E'],'discover observed peers, classify, name or retry DNS'],[['L'],'set update interval and show legend'],
    [['J'],'check tracer status'],[['K'],'rebuild from local store'],[['S'],'link host selection with the TUI'],
    [['O'],'in Hosts, send selection to TUI'],[['C'],'in Hosts, collect this project from this host']]]);
  function hostCommands(host,back) {
    menus.push(()=>{close();back();});
    api.hostsDialog.close();
    forms.browse(host);
  }
  return {...graph,viewState,restoreView,key,paint,load,run,past:api.past,activity,message,hostCommands,previousMenu};
}
