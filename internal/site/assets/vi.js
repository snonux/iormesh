// The explorer already walks graph nodes and virtual rows. This layer
// walks actual controls, including dynamically replaced dialog contents.
function viFocus(node) {
  if (!node) { return; }
  document.querySelectorAll('.vi-normal').forEach(n => n.classList.remove('vi-normal'));
  if (node.matches('input,select')) { node.classList.add('vi-normal'); }
  if (node.matches('tr,pre')) { node.tabIndex = -1; }
  node.focus({preventScroll:true});
  node.scrollIntoView({block:'nearest'});
  const choices = node.closest('.live-choices');
  if (choices) {
    for (const b of choices.querySelectorAll('button')) { b.classList.toggle('chosen',b===node); }
  }
}

function installVi() {
  const hint = document.createElement('div');
  hint.className = 'vi-hint';
  hint.textContent = 'Controls · j/k move · l open · i edit · Esc return';
  hint.hidden = true;
  document.body.appendChild(hint);
  let previous;
  function leave() {
    hint.hidden = true;
    if (previous?.isConnected && previous !== document.body) { previous.focus(); }
    else { document.activeElement.blur(); }
    previous = null;
  }
  function controls(root) {
    const selector = 'button:not(:disabled),a[href],summary,input:not(:disabled),select:not(:disabled),.groups tr,pre';
    return Array.from(root.querySelectorAll(selector)).filter(n =>
      n.getClientRects().length && !n.closest('[hidden]') && !n.closest('dialog:not([open])'));
  }
  function edit(node) {
    node.classList.remove('vi-normal');
    node.focus();
    if (node.matches('select')) {
      try { node.showPicker(); } catch { /* Arrow keys also work. */ }
    }
  }
  function move(ev) {
    if (ev.isComposing || ev.defaultPrevented || ev.metaKey || ev.altKey) { return false; }
    const modal = document.querySelector('.vi-question[open]') || document.querySelector('dialog[open]');
    const n = document.activeElement, key = ev.key;
    const field = n.matches('input,select');
    const typing = field && !n.classList.contains('vi-normal') && !n.matches('[type=checkbox],[type=range]');
    const activity = n.closest('.activity');
    const root = modal || (!hint.hidden ? document.body : activity);
    if (typing) {
      if (!root) { return false; }
      if (key==='Escape' && n.value && !n.dataset.viEdit && !n.closest('.vi-question')) {
        const first=root.querySelector('.live-choices .chosen,.live-list [aria-pressed=true],.peer-list button,.groups tr:not([hidden])');
        if (first) { viFocus(first);return true; }
      }
      if ((ev.ctrlKey && key === '[') || (key === 'Escape' && (n.dataset.viEdit || !hint.hidden))) {
        delete n.dataset.viEdit; viFocus(n); return true;
      }
      if (ev.ctrlKey && (key === 'j' || key === 'k') || key === 'ArrowDown' && n.matches('input:not([type=number]):not([list])')) {
        const list = controls(root), at = list.indexOf(n);
        const first = root.querySelector('.live-choices .chosen,.live-list [aria-pressed=true],.peer-list button,.groups tr:not([hidden])');
        viFocus(first || list[at+(key==='k'?-1:1)] || n);
        return true;
      }
      if (key === 'Enter' && n.closest('.command-fields')) {
        const list = controls(root);
        viFocus(list[list.indexOf(n)+1] || n);
        return true;
      }
      return false;
    }
    if (key === ';' && !ev.ctrlKey && !modal) {
      if (!hint.hidden) { leave(); return true; }
      previous = n; hint.hidden = false;
      const list = controls(document.body);
      viFocus(list.includes(n) ? n : list[0]);
      return true;
    }
    if (!root) { return false; }
    if (ev.ctrlKey && !['u','d','b','f'].includes(key)) { return false; }
    if (n.matches('select') && ['l','h','ArrowLeft','ArrowRight'].includes(key)) {
      const by=key==='l' || key==='ArrowRight' ? 1 : -1;
      n.selectedIndex=Math.min(n.options.length-1,Math.max(0,n.selectedIndex+by));
      n.dispatchEvent(new Event('input',{bubbles:true}));
      n.dispatchEvent(new Event('change',{bubbles:true}));
      return true;
    }
    if (n.matches('input[type=range]') && ['l','h','ArrowLeft','ArrowRight'].includes(key)) {
      if (key==='l' || key==='ArrowRight') { n.stepUp(); } else { n.stepDown(); }
      n.dispatchEvent(new Event('input',{bubbles:true}));return true;
    }
    if (['Escape','h','q','ArrowLeft'].includes(key)) {
      if (n.closest('.live-item') && key==='h') { viFocus(root.querySelector('.live-list [aria-pressed=true]')); }
      else if (modal) {
        const back = root.querySelector('[data-vi-back]');
        if (key === 'Escape' && modal.stepBack?.()) { return true; }
        if ((key === 'h' || key === 'Escape') && back) { back.click(); } else { modal.close(); }
      } else if (!hint.hidden) { leave(); }
      else if (n.closest('.activity-detail')) { viFocus(root.querySelector('[aria-pressed=true]')); }
      else { root.querySelector('button').click(); }
      return true;
    }
    if (key === '/' || key === 'i') {
      const input = key==='i' && field ? n : controls(root).find(x => x.matches('input:not([type=checkbox]),select'));
      if (input) { input.dataset.viEdit='1'; edit(input); }
      return true;
    }
    if (['l','Enter','ArrowRight',' '].includes(key)) {
      if (ev.repeat) { return true; }
      if (field && !n.matches('[type=checkbox]')) { n.dataset.viEdit='1'; edit(n); }
      else if (n.closest('.groups')) { root.querySelector('input').focus(); }
      else if (!n.matches('pre')) {
        const host = n.closest('.live-list'), job = n.closest('.activity-list');
        n.click();
        if (host) { viFocus(root.querySelector('.live-item button:not(:disabled)')); }
        if (job) { viFocus(root.querySelector('.activity-detail pre')); }
      }
      return true;
    }
    const forward = ['j','n','ArrowDown','PageDown','d','f'].includes(key);
    const jump = ['g','G','Home','End'].includes(key);
    const page = ev.ctrlKey || key === 'PageDown' || key === 'PageUp';
    if (!page && !jump && !['j','k','n','N','ArrowDown','ArrowUp'].includes(key)) {
      return field && key.length===1;
    }
    const end = key==='G' || key==='End';
    const direction = forward ? 1 : -1;
    if (n.matches('pre') && n.scrollHeight>n.clientHeight) {
      const delta = page ? n.clientHeight * (['u','d'].includes(key)?0.5:1) : 32;
      const before = n.scrollTop;
      n.scrollTop = jump ? (end ? n.scrollHeight : 0) : before + direction*delta;
      if (before!==n.scrollTop || jump) { return true; }
    }
    const list = controls(root);
    const index = list.indexOf(n);
    const distance = page ? (['u','d'].includes(key) ? 5 : 10) : 1;
    if (jump && !end && modal) {
      const first=modal.querySelector('.live-choices button,.live-list button,.peer-list button,.groups tr:not([hidden]),.command-field input,.command-field select');
      if (first && list.includes(first)) {viFocus(first);return true;}
    }
    const target = jump ? (end ? list.length-1 : 0) : index + direction*distance;
    viFocus(list[Math.max(0, Math.min(list.length-1,target))]);
    return true;
  }
  document.addEventListener('keydown',function (ev) {
    if (move(ev)) { ev.preventDefault(); ev.stopImmediatePropagation(); }
  },true);
  document.addEventListener('pointerdown',function () {
    hint.hidden=true;
    document.querySelectorAll('.vi-normal').forEach(n=>n.classList.remove('vi-normal'));
  },true);
  document.addEventListener('focusout',function (ev) {
    ev.target.classList.remove('vi-normal');
    delete ev.target.dataset.viEdit;
  });
}
