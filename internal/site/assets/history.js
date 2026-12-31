// #102. Keep presentation data in this tab only. Record before gestures,
// including ones that replace the URL or never change it. A shortcut may
// click a button, and a click may do nothing. Ignore equivalent states
// both on the way in and on the way back.
function viewHistory(read, restore) {
  const entries = [];
  let editing, wheelUntil = 0, restoring = false;
  function same(a,b) {
    return a?.state === b.state && a.row === b.row && a.detail === b.detail;
  }
  function remember(hash) {
    if (restoring) { return; }
    const entry = read(hash);
    const previous = entries.at(-1);
    // A clicked link receives focus between pointerdown and hashchange.
    // Keep the focus from before the click as part of this single step.
    if (hash !== undefined && previous?.state === entry.state) { return; }
    if (same(previous,entry)) { entries.pop(); }
    entries.push(entry);
    if (entries.length > 100) { entries.shift(); }
  }
  function back() {
    if (restoring) { return; }
    const field = editing;
    editing = null; wheelUntil = 0;
    const now = read();
    if (field && entries.at(-1)?.state === now.state) { return; }
    while (same(entries.at(-1),now)) { entries.pop(); }
    if (!entries.length) { return; }
    const entry = entries.pop();
    restoring = true;
    const done = ok => {
      if (ok === false) { entries.push(entry); }
      restoring = false;
    };
    // Only switching recorded builds or comparisons needs a read.
    let pending;
    try {
      pending = restore(JSON.parse(entry.state), entry);
    } finally {
      if (pending) { pending.then(done, () => done(false)); } else { done(); }
    }
  }
  function install() {
    document.addEventListener('keydown', function (ev) {
      if (ev.isComposing || ev.defaultPrevented || ev.metaKey || ev.altKey) { return; }
      const n = document.activeElement;
      if (document.querySelector('dialog[open]')) { return; }
      if (ev.key === 'Escape') {
        // Vi control traversal and editing have their own return point.
        if (document.querySelector('.vi-hint:not([hidden])')) { return; }
        ev.preventDefault(); ev.stopImmediatePropagation();
        if (ev.repeat) { return; }
        if (n.closest('#filters') && !editing) { n.blur(); return; }
        back();
        if (n.closest('#filters')) { n.blur(); }
        return;
      }
      if (n.closest('#filters') || ev.key === 'Tab' || ['Control','Shift','Alt','Meta'].includes(ev.key)) { return; }
      wheelUntil = 0;
      remember();
    }, true);
    document.addEventListener('pointerdown', function (ev) {
      wheelUntil = 0;
      if (!ev.target.closest('dialog,#filters')) { remember(); }
    }, true);
    // Keyboard activation, accessibility actions and programmatic clicks.
    document.addEventListener('click', function (ev) {
      if (!ev.detail && !ev.target.closest('dialog,#filters')) { remember(); }
    }, true);
    document.addEventListener('wheel', function (ev) {
      if (!ev.target.closest('.canvas')) { return; }
      if (performance.now() >= wheelUntil) { remember(); }
      wheelUntil = performance.now() + 300;
    }, {capture:true, passive:true});
    document.addEventListener('focusout', function (ev) {
      if (ev.target === editing) { editing = null; }
    }, true);
  }
  function field(node) {
    if (editing !== node || node.tagName === 'SELECT') { remember(); }
    editing = node;
  }
  return { install, back, field, remember };
}
