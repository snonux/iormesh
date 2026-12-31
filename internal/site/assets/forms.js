// The controller supplies the same catalogue, choices and defaults it uses
// in the terminal. It also checks each submission independently of preview.
function commandForms(ui, api) {
  'use strict';
  const { el, add, button } = ui;
  let catalog;
  function all() {
    if (!catalog) {
      catalog = api.get('forms').then(r => r.data).catch(e => { catalog = null; throw e; });
    }
    return catalog;
  }
  async function entries() {
    return (await all()).map(c => [
      c.Name.join(' ') + ' · ' + c.Title, () => form(c, c.Defaults), c.Group
    ]);
  }
  async function browse(host) {
    if (api.past()) { return; }
    const box = api.open('Controller commands'), waiting = el('p','muted','Loading commands…');
    add(box, waiting);
    try {
      const commands = await all();
      if (!waiting.isConnected || !box.closest('dialog[open]')) { return; }
      const list = [];
      for (const c of commands) {
        const values = { ...c.Defaults };
        if (host) {
          const field = (c.Fields || []).find(f => f.Source === 1);
          if (!field) { continue; }
          values[field.Label] = host.Target;
          values.project = host.Project;
        }
        list.push([c.Name.join(' ') + ' · ' + c.Title, () => form(c, values), c.Group]);
      }
      api.choices(host ? host.Target + ' · ' + host.Project : 'Controller commands', list);
    } catch (e) { waiting.textContent = e.message; }
  }

  function form(c, initial) {
    const name = c.Name.join(' '), values = { ...initial };
    const box = api.open(name), fields = el('div','command-fields');
    const more = el('details','',el('summary','','More options'));
    const feedback = el('div','warn'), next = button('Review command', preview);
    const back = button('← Commands', () => browse());
    back.dataset.viBack = 'commands';
    feedback.setAttribute('role','alert');
    add(box, [el('div','form-heading',[back,el('strong','',c.Title)]),el('p','muted',c.Help),fields]);
    for (const f of c.Fields || []) {
      const k = f.Flag || f.Label;
      // Kind and Source match tui.Field. Never render a password input.
      if (f.Kind === 4) {
        add(fields,el('p','muted','Enter the signing password in the terminal only.'));
        continue;
      }
      const field = el(f.Kind === 2 ? 'select' : 'input');
      const label = el('label','command-field');
      const title = el('span','',[f.Label,f.Required ? ' *' : '',f.Flag ? el('code','muted',' -'+f.Flag) : null]);
      const hint = el('small','muted',f.Help + (f.Kind === 3 ? ' Separate values with spaces. Quote spaces within a value.' : ''));
      field.setAttribute('aria-label', f.Label);
      field.required = f.Required;
      if (f.Kind === 1) {
        field.type = 'checkbox';
        field.checked = values[k] === undefined ? f.DefaultOn : values[k] === 'true';
        add(label,[field,title,hint]);
      } else {
        if (f.Kind === 2) {
          if (!f.Required) { add(field,new Option(f.Default || 'Default','')); }
          for (const choice of f.Choices) { add(field,new Option(choice,choice)); }
        } else {
          field.maxLength = 4096;
          field.autocomplete = 'off';
          field.placeholder = f.Default || '';
          if (f.Source) {
            const list = el('datalist');
            list.id = f.Source === 1 ? 'command-hosts' : 'command-projects';
            const options = new Set((api.state().Hosts || []).map(h => f.Source === 1 ? h.Target : h.Project));
            for (const item of options) { add(list,new Option(item,item)); }
            field.setAttribute('list',list.id); add(label,list);
          }
        }
        field.value = values[k] || '';
        add(label,[title,field,hint]);
      }
      field.oninput = function () {
        delete values[k];
        if (f.Kind === 1) {
          if (field.checked !== f.DefaultOn) { values[k] = String(field.checked); }
        } else if (field.value.trim()) { values[k] = field.value.trim(); }
      };
      add(f.Advanced ? more : fields,label);
      if (f.Advanced && values[k] && values[k] !== c.Defaults[k]) { more.open = true; }
    }
    if (more.children.length > 1) { add(fields,more); }
    add(box, [feedback,next]);
    next.className = 'primary';
    const first = fields.querySelector(':scope > label input, :scope > label select');
    viFocus(first || next);
    async function preview() {
      if (api.past() || next.disabled) { return; }
      const missing = fields.querySelector(':invalid');
      if (missing) {
        if (more.contains(missing)) { more.open = true; }
        missing.focus(); missing.reportValidity(); return;
      }
      const request = {Name:name, Values:{...values}, Checked:api.state().Checked};
      next.disabled = true;
      try {
        const { data } = await api.get('forms',{...request,Mode:'preview'});
        if (next.isConnected && box.closest('dialog[open]')) { review(c,request,data); }
      } catch (e) { feedback.textContent = e.message; }
      finally { next.disabled = false; }
    }
  }

  function review(c, request, plan) {
    const box = api.open('Review · '+request.Name);
    const line = el('pre','command-preview',plan.Line);
    const feedback = el('p','muted'), mode = plan.Mode;
    const draft = mode === 'draft', shell = mode === 'shell' || draft && !api.state().Terminal;
    const back = button('← Edit',()=>form(c,request.Values));
    back.dataset.viBack = '1';
    feedback.setAttribute('role','status');
    let note = 'Runs here. See Activity for the last 16 KiB of output.';
    if (shell) { note = mode === 'shell' ? 'Copy and run in a separate terminal.' :
      'Copy and run locally, or use tui -web to send forms for terminal review.'; }
    else if (draft) { note = 'Send a draft to the terminal. Press W then v there to review and run it. Nothing runs on send.'; }
    else if (mode === 'deploy') {
      const h = (api.state().Hosts || []).find(h=>h.Target===request.Values.Hosts && h.Project===request.Values.project);
      note = 'Deploy the signed tracer. This can upgrade or restart tracing. Check the process selector and flags. ' +
        (h ? h.Traces + ' ' + h.Flags : '');
    } else if (['refresh','collect'].includes(mode)) { note = 'Moves finished segments to this controller and rebuilds the mesh.'; }
    add(box,[el('p','',c.Title),line,el('p',draft || mode==='deploy' ? 'warn' : 'muted',note),back,
      button('Copy command',()=>ui.copy(plan.Line,line,feedback))]);
    if (!shell) {
      const submit = button(draft ? 'Send for terminal review' : mode==='deploy' ? 'Deploy tracer' : 'Run now',async function () {
        if (submit.disabled || api.past()) {return;}
        submit.disabled=true;
        try {
          const response=await fetch('forms',api.post({...request,Mode:mode}));
          if (!response.ok) { throw new Error(await response.text()); }
          if (!submit.isConnected || !box.closest('dialog[open]')) { return; }
          if (draft) { feedback.textContent='Sent. In the terminal press W then v to review, or x to discard.'; back.focus(); }
          else { api.close(); api.activity(true,true); }
        } catch(e) { feedback.textContent=e.message; submit.disabled=false; }
      });
      submit.className='primary';add(box,submit);
    }
    add(box,feedback);
    viFocus(back);
  }
  return { entries, browse };
}

// A nested question participates in the same keyboard navigation. Leave
// focus on Cancel for confirmations, including when a key is held down.
function liveQuestion(ui, text, action, initial) {
  const { el, add, button } = ui;
  return new Promise(resolve => {
    const d = el('dialog','vi-question'), cancel = button('Cancel',()=>d.close());
    const input = initial === undefined ? null : el('input');
    const accept = button(action,()=>d.close('yes'));
    const lines = Array.isArray(text) ? text : [text];
    d.setAttribute('aria-label',lines[0]);
    add(d,el('h2','',lines[0]));
    for (const line of lines.slice(1)) { if (line) { add(d,el('p','',line)); } }
    if (input) {
      input.value=initial;
      input.maxLength=120;
      input.setAttribute('aria-label',lines[0]);
      add(d,input);
    }
    add(d,el('div','',[cancel,accept]));
    d.addEventListener('keydown',ev=>{
      ev.stopPropagation();
      if (ev.key==='Escape') {ev.preventDefault();d.close();}
      if (ev.key==='Enter' && ev.target===input && !ev.repeat) {ev.preventDefault();accept.click();}
    });
    d.addEventListener('close',()=>{
      d.remove();
      resolve(d.returnValue==='yes' ? input ? input.value.trim() : true : null);
    });
    document.body.appendChild(d);d.showModal();
    if (input) {input.focus();input.select();} else {cancel.focus();}
  });
}
