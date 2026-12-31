// The explorer's store (decision #90): the model as the build put it
// into the page. The head block is the model without the insides of its
// conversations, threads, processes and source files; those are in the part blocks
// behind the script (internal/site parts.go). A part is parsed when
// something in it is asked for, and the few last used are kept, so what
// the page holds does not grow with the run. store.js, layout.js and
// app.js are one script; app.js has its rules.
'use strict';
const store = (function () {
  // INSIDES are, per list, the fields its parts hold.
  const INSIDES = { conversations: ['lifelines', 'steps'], threads: ['entries'], processes: ['threads', 'files', 'sockets', 'calls'], sources: ['lines'] };
  const KEEP = 24; // parsed parts, of about 256 KiB each

  const parsed = new Map(); // part id → its items, the last used at the end
  let loaded = document.readyState !== 'loading';
  let miss = false;
  if (!loaded) { document.addEventListener('DOMContentLoaded', function () { loaded = true; }); }

  // read parses a data block; a missing or broken one yields {broken},
  // so the page still renders and says so.
  function read(id) {
    const node = document.getElementById(id);
    try {
      if (blocks) { return JSON.parse(blocks[id]); }
      return JSON.parse(node ? node.textContent : '') || {};
    } catch (e) {
      return { broken: String(e) };
    }
  }

  let blocks = null, parts, model;
  function setModel(next) {
    model = next;
    parts = model.parts || {};
    parsed.clear(); miss = false;
    for (const list in INSIDES) {
      (Array.isArray(model[list]) ? model[list] : []).forEach(function (x, i) {
        for (const f of INSIDES[list]) {
          Object.defineProperty(x, f, { get: function () { const o = inside(list, i); return o ? o[f] : undefined; } });
        }
      });
    }
  }
  setModel(read('model'));

  // inside is what the parts hold of item i of a list; undefined, and
  // noted as a miss, while its part has not come in.
  function inside(list, i) {
    const starts = parts[list] || [];
    let lo = 0, hi = starts.length - 1;
    while (lo < hi) {
      const mid = (lo + hi + 1) >> 1;
      if (starts[mid] <= i) { lo = mid; } else { hi = mid - 1; }
    }
    const items = part('part-' + list + '-' + lo);
    return items ? items[i - starts[lo]] : undefined;
  }

  function part(id) {
    let items = parsed.get(id);
    if (items) { parsed.delete(id); } else {
      const node = document.getElementById(id);
      // The browser may still be reading the block: it is whole once
      // something follows it.
      if (!loaded && !(node && node.nextSibling)) { miss = true; return null; }
      items = unpack(read(id));
      if (parsed.size >= KEEP) { parsed.delete(parsed.keys().next().value); }
    }
    parsed.set(id, items);
    return items;
  }

  // unpack gives the steps of a part their stacks back: a part has each
  // frame once, and a step's stack is numbers into those.
  function unpack(p) {
    const items = Array.isArray(p.items) ? p.items : [], frames = p.frames || [];
    items.forEach(function (x) {
      (x.steps || []).forEach(function (s) { s.stack = (s.stack || []).map(function (i) { return frames[i]; }); });
    });
    return items;
  }

  return {
    get model() { return model; },
    replace: function (data) {
      blocks = data.Parts; loaded = true;
      setModel(data.Model);
      document.querySelectorAll('script.part, #model').forEach(function (n) { n.remove(); });
    },
    // missed says whether anything asked for since the last call was not
    // there yet.
    missed: function () { const m = miss; miss = false; return m; },
    // progress is the share of the parts that have come in, 1 when all.
    progress: function () {
      if (loaded) { return 1; }
      let all = 0;
      for (const list in parts) { all += parts[list].length; }
      return all ? Math.min(0.99, document.getElementsByClassName('part').length / all) : 0;
    },
    held: function () { return parsed.size; },
  };
})();
