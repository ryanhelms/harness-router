// Work types editor: named kinds of work, each with ordered model candidates.
// Classic deferred script, loaded before routing.js. Exposes
// window.RouterWorkTypes = { load(scope, authedFetch), dirty(), busy() }.
// All DOM is built with DOM methods and textContent; no HTML strings.
(function () {
  'use strict';

  var API = '/api/work-types';
  var CAPS = [
    { v: 'text.generate', l: 'Text generation' },
    { v: 'image.generate', l: 'Image generation' }
  ];
  // Mirrors internal/config/worktype.go validateWorkTypes.
  var ID_RE = /^[a-z][a-z0-9_-]{0,63}$/;
  var RESERVED = new Set(['auto', 'provider', 'local', 'private', 'default', 'trivial', 'coding', 'reasoning', 'large_context']);
  var LIM = { types: 32, cands: 8, examples: 8, example: 512, pref: 512, desc: 1600, name: 80 };
  var CTRL_TEXT = /[\u0000-\u0008\u000b-\u001f\u007f]/; // newline and tab allowed
  var CTRL_LINE = /[\u0000-\u001f\u007f]/;
  var ENC = typeof TextEncoder === 'function' ? new TextEncoder() : null;

  function bytes(s) {
    s = String(s || '');
    if (ENC) return ENC.encode(s).length;
    try { return unescape(encodeURIComponent(s)).length; } catch (e) { return s.length * 3; }
  }

  function fitBytes(s, max) {
    var out = '';
    var a = Array.from(String(s || ''));
    for (var i = 0; i < a.length; i++) { if (bytes(out + a[i]) > max) break; out += a[i]; }
    return out.replace(/\s+$/, '');
  }

  var S = {
    scope: null,
    fetch: null,
    base: null,          // last committed snapshot from the server
    draft: [],           // editable copy; items carry _k (key) and _saved (persisted id)
    sel: null,           // selected item key
    keySeq: 0,
    loadSeq: 0,
    trySeq: 0,
    loading: false,
    saving: false,
    resetting: false,
    trying: false,
    loadError: null,
    notice: null,        // {kind:'ok'|'bad'|'conflict'|'newer', text}
    pendingDelete: null,
    pendingReset: false,
    editorKey: null,
    ui: null
  };

  // ---------- helpers ----------

  function h(tag, props, kids) {
    var el = document.createElement(tag);
    if (props) {
      Object.keys(props).forEach(function (k) {
        var v = props[k];
        if (v === null || v === undefined || v === false) return;
        if (k === 'class') el.className = v;
        else if (k === 'text') el.textContent = v;
        else if (k.indexOf('on') === 0) el.addEventListener(k.slice(2), v);
        else if (k === 'value' || k === 'checked' || k === 'disabled' || k === 'readOnly' || k === 'selected') el[k] = v;
        else el.setAttribute(k, v === true ? '' : String(v));
      });
    }
    (kids || []).forEach(function (c) {
      if (c === null || c === undefined || c === false) return;
      el.appendChild(typeof c === 'string' ? document.createTextNode(c) : c);
    });
    return el;
  }

  function btn(text, cls, onclick, extra) {
    var p = { type: 'button', class: 'btn' + (cls ? ' ' + cls : ''), onclick: onclick };
    if (extra) Object.keys(extra).forEach(function (k) { p[k] = extra[k]; });
    return h('button', p, [text]);
  }

  function clear(el) { while (el.firstChild) el.removeChild(el.firstChild); }

  function capLabel(v) {
    for (var i = 0; i < CAPS.length; i++) if (CAPS[i].v === v) return CAPS[i].l;
    return v || 'No capability';
  }

  function strArr(a) {
    return Array.isArray(a) ? a.filter(function (s) { return typeof s === 'string'; }) : [];
  }

  function lines(text) {
    return String(text || '').split(/\r?\n/).map(function (s) { return s.trim(); }).filter(Boolean);
  }

  function clean(w) {
    return {
      id: w.id,
      name: w.name.trim(),
      description: w.description.trim(),
      capability: w.capability,
      enabled: !!w.enabled,
      positive_examples: w.positive_examples.slice(),
      negative_examples: w.negative_examples.slice(),
      candidates: w.candidates.map(function (c) { return { model: c.model, preference: c.preference.trim() }; })
    };
  }

  function normWT(w) {
    w = w || {};
    return {
      id: typeof w.id === 'string' ? w.id : '',
      name: typeof w.name === 'string' ? w.name : '',
      description: typeof w.description === 'string' ? w.description : '',
      capability: typeof w.capability === 'string' ? w.capability : 'text.generate',
      enabled: w.enabled !== false,
      positive_examples: strArr(w.positive_examples),
      negative_examples: strArr(w.negative_examples),
      candidates: (Array.isArray(w.candidates) ? w.candidates : []).map(function (c) {
        c = c || {};
        return { model: typeof c.model === 'string' ? c.model : '', preference: typeof c.preference === 'string' ? c.preference : '' };
      })
    };
  }

  function normSnap(d) {
    d = d || {};
    var refs = Object.create(null);
    if (d.references && typeof d.references === 'object') {
      Object.keys(d.references).forEach(function (k) { refs[k] = strArr(d.references[k]); });
    }
    // Tier names conflict with work type IDs. The server sends legacy_tiers;
    // tiers is accepted as a fallback.
    var t = d.legacy_tiers != null ? d.legacy_tiers : d.tiers;
    var tiers = Array.isArray(t) ? strArr(t)
      : t && typeof t === 'object' ? Object.keys(t) : [];
    tiers = Array.from(new Set(tiers)).sort();
    // Saved chains by tier name, in their configured order. Null prototype:
    // tier names are arbitrary strings such as "__proto__".
    var chains = Object.create(null);
    if (t && typeof t === 'object' && !Array.isArray(t)) {
      Object.keys(t).forEach(function (k) { chains[k] = strArr(t[k]); });
    }
    return {
      chains: chains,
      revision: d.revision == null ? '' : d.revision,
      work_types: (Array.isArray(d.work_types) ? d.work_types : []).map(normWT),
      models: (Array.isArray(d.models) ? d.models : []).filter(function (m) { return m && typeof m.id === 'string'; }),
      tiers: tiers,
      has_override: !!d.has_override,
      references: refs
    };
  }

  function sameRefData(a, b) {
    return JSON.stringify([a.work_types, a.models, a.references, a.has_override, a.tiers]) ===
      JSON.stringify([b.work_types, b.models, b.references, b.has_override, b.tiers]);
  }

  function toDraft(w, key) {
    var d = clean(w);
    d._k = key || ('wt' + (++S.keySeq));
    d._saved = true;
    d._pos = d.positive_examples.join('\n');
    d._neg = d.negative_examples.join('\n');
    return d;
  }

  function byKey(k) {
    for (var i = 0; i < S.draft.length; i++) if (S.draft[i]._k === k) return S.draft[i];
    return null;
  }

  function indexOfKey(k) {
    for (var i = 0; i < S.draft.length; i++) if (S.draft[i]._k === k) return i;
    return -1;
  }

  function modelById(id) {
    var ms = S.base ? S.base.models : [];
    for (var i = 0; i < ms.length; i++) if (ms[i].id === id) return ms[i];
    return null;
  }

  // Dynamic routing only executes local candidates, so only local models with
  // the right capability can be chosen. Saved remote ones are shown as retained.
  function modelsFor(cap) {
    return (S.base ? S.base.models : []).filter(function (m) {
      return m.capability === cap && m.local === true && m.available !== false;
    });
  }

  // 'ok' | 'unknown' | 'capability' | 'remote' | 'unavailable'
  function candStatus(w, id) {
    var m = modelById(id);
    if (!m) return 'unknown';
    if (m.capability !== w.capability) return 'capability';
    if (m.local !== true) return 'remote';
    if (m.available === false) return 'unavailable';
    return 'ok';
  }

  var RETAINED = {
    unknown: ' (not in catalog)',
    capability: ' (wrong capability)',
    remote: ' (remote, not used)',
    unavailable: ' (unavailable, not used)'
  };

  function modelText(m) {
    var t = m.id;
    if (m.model && m.model !== m.id) t += ' (' + m.model + ')';
    return t;
  }

  function refsFor(id) {
    return (S.base && id && S.base.references[id]) || [];
  }

  function committed() {
    return S.base ? S.base.work_types.map(clean) : [];
  }

  function emit(name, detail) {
    try {
      window.dispatchEvent(detail === undefined ? new CustomEvent(name) : new CustomEvent(name, { detail: detail }));
    } catch (e) { /* listeners must not break the editor */ }
  }

  function safeServerMessage(data) {
    var m = data && (typeof data.error === 'string' ? data.error : typeof data.message === 'string' ? data.message : '');
    if (!m || m.length > 240 || /\n|goroutine|panic|\.go:\d/.test(m)) return '';
    return m;
  }

  function failText(r, action) {
    if (r.status === 401 || r.kind === 'session') return 'Your session has ended. Sign in again, then ' + action + '. Your draft is kept.';
    if (r.kind === 'network') return 'Could not reach the gateway to ' + action + '. Check the connection and retry. Your draft is kept.';
    var m = safeServerMessage(r.data);
    if (r.status >= 400 && r.status < 500 && m) return m;
    if (r.status >= 400 && r.status < 500) return 'The gateway rejected the request to ' + action + '.';
    return 'The gateway could not ' + action + '. Try again.';
  }

  function api(method, path, body) {
    var url = path + '?scope=' + encodeURIComponent(S.scope);
    var init = { method: method, headers: { Accept: 'application/json' } };
    if (body !== undefined) {
      init.headers['Content-Type'] = 'application/json';
      init.body = JSON.stringify(body);
    }
    var f = S.fetch;
    return Promise.resolve()
      .then(function () { return f(url, init); })
      .then(function (res) {
        if (!res) return { ok: false, status: 0, kind: 'session' };
        return res.text().then(function (t) {
          var data = null;
          try { data = t ? JSON.parse(t) : null; } catch (e) { data = null; }
          return { ok: res.ok, status: res.status, data: data };
        }, function () { return { ok: res.ok, status: res.status, data: null }; });
      }, function () { return { ok: false, status: 0, kind: 'network' }; });
  }

  // ---------- validation ----------

  function textErr(s, max, what, ctrl) {
    var n = bytes(s);
    if (n > max) return 'Keep ' + what + ' to ' + max + ' bytes or fewer. It is ' + n + ' bytes now.';
    if (ctrl.test(s)) return 'Remove control characters from ' + what + '.';
    return '';
  }

  function examplesErr(arr) {
    if (arr.length > LIM.examples) return 'Use at most ' + LIM.examples + ' examples, one per line. There are ' + arr.length + ' now.';
    for (var i = 0; i < arr.length; i++) {
      var m = textErr(arr[i], LIM.example, 'line ' + (i + 1), CTRL_TEXT);
      if (m) return m;
    }
    return '';
  }

  function idTaken() {
    var set = new Set(RESERVED);
    (S.base ? S.base.models : []).forEach(function (m) { set.add(m.id); });
    (S.base ? S.base.tiers || [] : []).forEach(function (t) { set.add(t); });
    return set;
  }

  function validate() {
    var out = Object.create(null);
    var ids = new Map(), names = new Map();
    var modelIds = new Set((S.base ? S.base.models : []).map(function (m) { return m.id; }));
    var tiers = new Set(S.base ? S.base.tiers || [] : []);
    S.draft.forEach(function (w) {
      var id = w.id.trim(); var nm = w.name.trim().toLowerCase();
      if (id) ids.set(id, (ids.get(id) || 0) + 1);
      if (nm) names.set(nm, (names.get(nm) || 0) + 1);
    });
    S.draft.forEach(function (w) {
      var e = { cand: Object.create(null), pref: Object.create(null), count: 0 };
      var id = w.id.trim();
      if (!id) e.id = 'Enter an ID.';
      else if (!ID_RE.test(id)) e.id = 'Start with a lowercase letter, then use up to 63 lowercase letters, numbers, - or _.';
      else if (RESERVED.has(id)) e.id = '“' + id + '” is reserved by the router. Choose another ID.';
      else if (modelIds.has(id)) e.id = 'A model already uses this ID. Choose another.';
      else if (tiers.has(id)) e.id = 'A routing tier already uses this ID. Choose another.';
      else if (ids.get(id) > 1) e.id = 'Another work type uses this ID.';
      var nm = w.name.trim();
      if (!nm) e.name = 'Enter a name.';
      else if (names.get(nm.toLowerCase()) > 1) e.name = 'Another work type uses this name.';
      else e.name = textErr(nm, LIM.name, 'the name', CTRL_LINE) || undefined;
      var desc = w.description.trim();
      e.desc = !desc ? 'Enter a description. The decision model reads it to recognize this work.'
        : textErr(desc, LIM.desc, 'the description', CTRL_TEXT) || undefined;
      e.pos = examplesErr(w.positive_examples) || undefined;
      e.neg = examplesErr(w.negative_examples) || undefined;
      var capOk = CAPS.some(function (c) { return c.v === w.capability; });
      if (!capOk) e.capability = 'Choose a capability.';
      var seen = new Set();
      var usable = 0;
      w.candidates.forEach(function (c, i) {
        var st = candStatus(w, c.model);
        if (!c.model) e.cand[i] = 'Choose a model.';
        else if (seen.has(c.model)) e.cand[i] = 'This model is already a candidate.';
        else if (st === 'unknown') e.cand[i] = 'This model is not in this scope’s catalog, so it cannot be saved. Remove it or choose another.';
        else if (st === 'capability' && capOk) e.cand[i] = 'This model does not do ' + capLabel(w.capability).toLowerCase() + '. Remove it or choose another.';
        else if (st === 'ok') usable++;
        seen.add(c.model);
        var p = c.preference.trim();
        if (p) { var pm = textErr(p, LIM.pref, 'this note', CTRL_TEXT); if (pm) e.pref[i] = pm; }
      });
      if (w.candidates.length > LIM.cands) {
        e.candList = 'Use at most ' + LIM.cands + ' candidates. Remove ' + (w.candidates.length - LIM.cands) + '.';
      }
      if (w.enabled && !usable) {
        e.enabled = w.candidates.length
          ? 'None of these candidates can run: work type routing only uses local models with this capability. Add one, or turn this work type off.'
          : 'An enabled work type needs a local model candidate. Add one, or turn this work type off.';
      }
      e.count = ['id', 'name', 'desc', 'pos', 'neg', 'capability', 'candList', 'enabled'].filter(function (k) { return e[k]; }).length +
        Object.keys(e.cand).length + Object.keys(e.pref).length;
      out[w._k] = e;
    });
    return out;
  }

  // Candidates that dynamic routing will never run (remote, unavailable,
  // wrong capability or not in the catalog). Kept until the operator removes them.
  function ineligible(w) {
    return w.candidates.filter(function (c) { return c.model && candStatus(w, c.model) !== 'ok'; });
  }

  // ---------- public state ----------

  function dirty() {
    if (!S.base) return false;
    return JSON.stringify(S.draft.map(clean)) !== JSON.stringify(S.base.work_types.map(clean));
  }

  function busy() { return S.loading || S.saving || S.resetting; }

  // ---------- mount ----------

  function mount() {
    if (S.ui && document.body.contains(S.ui.root)) return true;
    var section = document.getElementById('work-types');
    if (!section) return false;
    var root = document.getElementById('work-types-editor');
    if (!root) {
      root = h('div', { id: 'work-types-editor' });
      var head = document.getElementById('h-work-types');
      if (head && head.parentNode === section) section.insertBefore(root, head.nextSibling);
      else section.appendChild(root);
    }
    clear(root);
    var ui = { root: root };
    ui.notice = h('div', { class: 'wt-notices' });
    ui.loadState = h('p', { class: 'loading', role: 'status' }, ['Loading work types…']);
    ui.setup = h('div', { class: 'wt-setup' });

    ui.addBtn = btn('Add work type', 'btn--primary', addWorkType, { 'data-wt-focus': 'add', 'aria-describedby': 'wt-add-hint' });
    ui.addHint = h('p', { class: 'hint', id: 'wt-add-hint', hidden: true });
    ui.list = h('ol', { class: 'wt-list', 'aria-label': 'Work types, in order' });
    ui.listEmpty = h('div', { class: 'empty empty--invite' }, [
      h('p', null, ['No work types yet. Add one to name a kind of work and the models that should handle it.'])
    ]);
    ui.listCol = h('div', { class: 'wt-list-col' }, [ui.addBtn, ui.addHint, ui.listEmpty, ui.list]);
    ui.editor = h('div', { class: 'wt-editor', role: 'region', 'aria-label': 'Selected work type' });
    ui.bench = h('div', { class: 'wt-workbench' }, [ui.listCol, ui.editor]);

    ui.state = h('p', { class: 'save-state', role: 'status', 'aria-live': 'polite' });
    ui.saveBtn = btn('Save work types', 'btn--primary', save);
    ui.discardBtn = btn('Discard changes', '', discard);
    ui.resetBtn = btn('Reset to global', 'btn--danger', askReset);
    ui.actions = h('div', { class: 'wt-actions savebar-actions' }, [ui.discardBtn, ui.resetBtn, ui.saveBtn]);
    ui.bar = h('div', { class: 'wt-bar' }, [ui.state, ui.actions]);

    ui.tryPrompt = h('textarea', { id: 'wt-try-prompt', rows: '3', autocomplete: 'off', spellcheck: 'false' });
    ui.tryHarness = h('input', { id: 'wt-try-harness', type: 'text', autocomplete: 'off', class: 'in-mono', 'aria-describedby': 'wt-try-harness-hint' });
    ui.tryBtn = btn('Run decision', '', runTry);
    ui.tryResult = h('div', { class: 'wt-result', 'aria-live': 'polite' });
    ui.tryPrompt.addEventListener('input', function () { ui.tryPrompt.removeAttribute('aria-invalid'); });
    ui.trySec = h('div', { class: 'wt-try', role: 'group', 'aria-labelledby': 'wt-try-h' }, [
      h('h3', { id: 'wt-try-h' }, ['Try a prompt']),
      h('p', { class: 'block-note', id: 'wt-try-note' }, ['Run decision sends this prompt and the draft shown here to the configured decision model, which may be a remote provider, and shows which work type and model it would pick. The gateway does not save the prompt and does not generate a response.']),
      h('div', { class: 'field' }, [h('label', { for: 'wt-try-prompt' }, ['Prompt']), ui.tryPrompt]),
      h('div', { class: 'field' }, [
        h('label', { for: 'wt-try-harness' }, ['Harness']),
        ui.tryHarness,
        h('p', { class: 'hint', id: 'wt-try-harness-hint' }, ['Optional. The harness name the request would come from.'])
      ]),
      ui.tryBtn,
      ui.tryResult
    ]);

    [ui.notice, ui.loadState, ui.setup, ui.bench, ui.bar, ui.trySec].forEach(function (n) { root.appendChild(n); });
    S.ui = ui;
    return true;
  }

  // ---------- focus-preserving re-render ----------

  function withFocus(fn) {
    var a = document.activeElement;
    var tag = a && a.getAttribute && a.getAttribute('data-wt-focus');
    var sel = null;
    if (a && (a.tagName === 'INPUT' || a.tagName === 'TEXTAREA') && typeof a.selectionStart === 'number') {
      sel = [a.selectionStart, a.selectionEnd];
    }
    fn();
    if (tag && (!document.activeElement || document.activeElement === document.body || !S.ui.root.contains(document.activeElement))) {
      var t = S.ui.root.querySelector('[data-wt-focus="' + tag.replace(/["\\]/g, '') + '"]');
      if (t && !t.disabled) {
        t.focus();
        if (sel && typeof t.setSelectionRange === 'function') { try { t.setSelectionRange(sel[0], sel[1]); } catch (e) { /* ignore */ } }
      } else if (S.ui.addBtn) S.ui.addBtn.focus();
    }
  }

  function renderAll(forceEditor) {
    if (!mount()) return;
    withFocus(function () {
      var v = validate();
      renderNotice();
      renderLoad();
      renderSetup();
      renderList(v);
      renderEditor(v, forceEditor);
      renderActions();
      renderTryState();
    });
  }

  // ---------- create from legacy tier ----------
  // Static controls in routing.html (#wt-import). Reads saved chains from this
  // module's own snapshot; never writes anything.

  var IMP = { tier: null, cap: null, capFor: null, status: '' };
  var OMIT = {
    unknown: 'not in this scope’s catalog',
    capability: 'different capability',
    remote: 'remote provider; work type routing runs local models only',
    unavailable: 'local model not available',
    duplicate: 'already listed earlier in the chain',
    limit: 'over the limit of ' + LIM.cands + ' candidates'
  };

  function impEls() {
    var g = function (id) { return document.getElementById(id); };
    var e = { tier: g('wti-tier'), cap: g('wti-cap'), create: g('wti-create'), status: g('wti-status'), fields: g('wti-fields'), wait: g('wti-wait'), chain: g('wti-chain') };
    if (!e.tier || !e.cap || !e.create || !e.status) return null;
    if (!e.create.hasAttribute('data-wti')) {
      e.create.setAttribute('data-wti', '');
      e.create.addEventListener('click', importTier);
      e.tier.addEventListener('change', function () { IMP.tier = e.tier.value; IMP.status = ''; renderImport(); });
      e.cap.addEventListener('change', function () { IMP.cap = e.cap.value; IMP.capFor = IMP.tier; IMP.status = ''; renderImport(); });
    }
    return e;
  }

  function impTiers() {
    return S.base ? Object.keys(S.base.chains).sort() : [];
  }

  // The capability most of the chain's catalog models have; text by default.
  function dominantCap(chain) {
    var n = { 'text.generate': 0, 'image.generate': 0 };
    chain.forEach(function (id) { var m = modelById(id); if (m && n[m.capability] !== undefined) n[m.capability]++; });
    return n['image.generate'] > n['text.generate'] ? 'image.generate' : 'text.generate';
  }

  function planImport(chain, cap) {
    var w = { capability: cap };
    var seen = new Set(), take = [], omit = [];
    chain.forEach(function (id) {
      var why;
      if (seen.has(id)) why = 'duplicate';
      else { var st = candStatus(w, id); why = st === 'ok' ? (take.length >= LIM.cands ? 'limit' : null) : st; }
      seen.add(id);
      if (why) omit.push({ id: id, why: why }); else take.push(id);
    });
    return { take: take, omit: omit };
  }

  function renderImport() {
    var e = impEls();
    if (!e) return;
    var tiers = impTiers();
    var ready = !!S.base && !S.loading;
    if (e.fields) e.fields.hidden = !S.base;
    if (e.wait) {
      e.wait.hidden = !!S.base && tiers.length > 0;
      e.wait.textContent = !S.base ? 'Available once work types load.' : 'This scope has no saved tiers to start from.';
    }
    if (IMP.tier === null || tiers.indexOf(IMP.tier) < 0) IMP.tier = tiers.length ? tiers[0] : null;
    clear(e.tier);
    tiers.forEach(function (t) {
      var n = S.base.chains[t].length;
      e.tier.appendChild(h('option', { value: t, selected: t === IMP.tier }, [t + ' (' + n + (n === 1 ? ' model)' : ' models)')]));
    });
    var chain = IMP.tier !== null ? S.base.chains[IMP.tier] : [];
    if (IMP.capFor !== IMP.tier || !IMP.cap) { IMP.cap = dominantCap(chain); IMP.capFor = IMP.tier; }
    e.cap.value = IMP.cap;
    if (e.chain) {
      e.chain.textContent = IMP.tier === null ? 'Unsaved tier chain edits above are not used.'
        : (chain.length ? 'Saved order: ' + chain.join(', ') + '. ' : 'This saved chain is empty. ') + 'Unsaved tier chain edits above are not used.';
    }
    var full = S.draft.length >= LIM.types;
    e.tier.disabled = !ready || busy() || !tiers.length;
    e.cap.disabled = e.tier.disabled;
    e.create.disabled = !ready || busy() || !tiers.length || full;
    var st = full ? 'This scope has the maximum of ' + LIM.types + ' work types. Delete one before creating another.' : IMP.status;
    if (e.status.textContent !== st) e.status.textContent = st;
  }

  function importTier() {
    var e = impEls();
    if (!e || !S.base || S.loading || busy()) return;
    // The snapshot must belong to the scope the page currently shows.
    var radio = document.querySelector('input[name="scope"]:checked');
    var shown = radio && radio.value === 'workspace' ? 'workspace' : 'global';
    if (shown !== S.scope) { IMP.status = 'Work types are still loading for this scope. Try again in a moment.'; renderImport(); return; }
    var tier = e.tier.value;
    if (!Object.prototype.hasOwnProperty.call(S.base.chains, tier)) { IMP.status = 'Choose a saved tier.'; renderImport(); return; }
    if (S.draft.length >= LIM.types) { renderImport(); return; }
    var cap = CAPS.some(function (c) { return c.v === e.cap.value; }) ? e.cap.value : 'text.generate';
    var chain = S.base.chains[tier].slice();
    var plan = planImport(chain, cap);
    var w = {
      id: uniqueId(tier + '-work'),
      name: uniqueName('From ' + tier + ' tier'),
      description: 'Work previously routed to the ' + tier + ' tier.',
      capability: cap, enabled: false, positive_examples: [], negative_examples: [],
      candidates: plan.take.map(function (id) { return { model: id, preference: '' }; }),
      _k: 'wt' + (++S.keySeq), _saved: false, _pos: '', _neg: ''
    };
    var head = plan.take.length
      ? 'Copied ' + plan.take.length + ' of ' + chain.length + ' models from the saved ' + tier + ' tier, in chain order.'
      : 'No model in the saved ' + tier + ' tier can be a ' + capLabel(cap).toLowerCase() + ' candidate, so this draft starts with none.';
    w._import = {
      head: head + ' The draft is off; review the description and add examples, then Save work types.',
      omit: plan.omit.map(function (o) { return o.id + ': ' + OMIT[o.why]; })
    };
    S.draft.push(w);
    S.sel = w._k;
    S.pendingDelete = null;
    IMP.status = 'Created “' + w.name + '” in the work type list above. ' + head +
      (plan.omit.length ? ' Left out ' + plan.omit.length + ': ' + w._import.omit.join('; ') + '.' : '');
    announce('Created “' + w.name + '” from the ' + tier + ' tier. Save to keep it.');
    onEdit(true);
    if (S.ui && S.ui.editor) S.ui.editor.scrollIntoView({ block: 'start' });
    focusTag('name');
  }

  function onEdit(structural) {
    invalidateTry();
    if (structural) { renderAll(true); return; }
    var v = validate();
    withFocus(function () { renderList(v); });
    refreshErrors(v);
    renderActions();
    renderTryState();
  }

  // ---------- notices ----------

  function renderNotice() {
    var ui = S.ui; clear(ui.notice);
    if (S.loadError) {
      ui.notice.appendChild(h('div', { class: 'notice notice--bad', role: 'alert' }, [
        h('p', null, [S.loadError]),
        h('div', { class: 'notice-actions' }, [btn('Retry', 'btn--small', function () { load(S.scope); }, { 'data-wt-focus': 'retry' })])
      ]));
    }
    if (S.pendingReset) {
      var hasDraft = dirty();
      ui.notice.appendChild(h('div', { class: 'notice notice--bad', role: 'alert' }, [
        h('p', null, ['Reset this workspace’s work types to the global ones? Every workspace change to work types is removed' + (hasDraft ? ', including your unsaved draft.' : '.') + ' Other routing settings are not affected.']),
        h('div', { class: 'notice-actions' }, [
          btn('Cancel', 'btn--small', function () { S.pendingReset = false; renderAll(); S.ui.resetBtn.focus(); }, { 'data-wt-focus': 'reset-cancel' }),
          btn('Reset to global', 'btn--small btn--danger', doReset, { 'data-wt-focus': 'reset-confirm' })
        ])
      ]));
    }
    var n = S.notice;
    if (!n) return;
    if (n.kind === 'conflict' || n.kind === 'newer') {
      ui.notice.appendChild(h('div', { class: 'notice notice--bad', role: 'alert' }, [
        h('p', null, [n.kind === 'conflict'
          ? 'Work types changed since you loaded them, so this draft was not saved. Your draft is kept.'
          : 'Work types or their models changed elsewhere while you were editing. Your draft is kept; saving it will be refused until you load the latest.']),
        h('div', { class: 'notice-actions' }, [
          btn('Keep editing', 'btn--small', function () { S.notice = null; renderAll(); S.ui.saveBtn.focus(); }, { 'data-wt-focus': 'keep' }),
          btn('Discard draft and load latest', 'btn--small btn--danger', function () { S.notice = null; load(S.scope, null, true); }, { 'data-wt-focus': 'reload' })
        ])
      ]));
    } else {
      ui.notice.appendChild(h('div', { class: 'notice ' + (n.kind === 'ok' ? 'notice--ok' : 'notice--bad'), role: n.kind === 'ok' ? 'status' : 'alert' }, [
        h('p', null, [n.text])
      ]));
    }
  }

  function renderLoad() {
    var ui = S.ui;
    ui.loadState.hidden = !(S.loading && !S.base);
    var ready = !!S.base;
    ui.bench.hidden = !ready;
    ui.bar.hidden = !ready;
    ui.trySec.hidden = !ready;
  }

  function renderSetup() {
    var ui = S.ui; clear(ui.setup);
    if (!S.base) return;
    var capable = CAPS.some(function (c) { return modelsFor(c.v).length > 0; });
    if (capable) return;
    ui.setup.appendChild(h('div', { class: 'empty empty--invite' }, [
      h('p', null, ['No local text or image generation model is available in this scope, so work types have no candidates to choose from. Work type routing only runs local models. Register a local text generation model under models in ~/.harness-router/config.yaml, then reload.']),
      h('p', { class: 'hint' }, ['For local image generation, run harness-router enable-images after installation.']),
      h('p', { class: 'hint' }, ['The decision model that picks a work type is set separately and is not a candidate here.']),
      h('div', { class: 'empty-actions' }, [btn('Reload work types', 'btn--small', function () { load(S.scope); }, { 'data-wt-focus': 'setup-reload' })])
    ]));
  }

  // ---------- list ----------

  function renderList(v) {
    var ui = S.ui;
    clear(ui.list);
    ui.listEmpty.hidden = S.draft.length > 0;
    ui.list.hidden = S.draft.length === 0;
    ui.addBtn.disabled = busy() || S.draft.length >= LIM.types;
    ui.addHint.hidden = S.draft.length < LIM.types;
    ui.addHint.textContent = S.draft.length >= LIM.types ? 'This scope has the maximum of ' + LIM.types + ' work types.' : '';
    S.draft.forEach(function (w, i) {
      var e = v[w._k];
      var refs = refsFor(w.id);
      var parts = [w.name.trim() || 'Untitled work type', w.id || 'no ID', capLabel(w.capability)];
      var meta = [h('span', { class: 'measured' }, [w.id || 'no ID'])];
      meta.push(h('span', null, [capLabel(w.capability)]));
      if (!w.enabled) { meta.push(h('span', { class: 'wt-off' }, ['Off'])); parts.push('Off'); }
      if (refs.length) { var u = 'Used by ' + refs.length + (refs.length === 1 ? ' rule' : ' rules'); meta.push(h('span', null, [u])); parts.push(u); }
      if (e && e.count) { meta.push(h('span', { class: 'wt-flag' }, ['Needs attention'])); parts.push('Needs attention'); }
      else if (ineligible(w).length) { meta.push(h('span', { class: 'wt-flag' }, ['Unused candidates'])); parts.push('Unused candidates'); }
      var selected = w._k === S.sel;
      var b = h('button', {
        type: 'button',
        class: 'wt-item-btn',
        'aria-label': parts.join(', '),
        'aria-current': selected ? 'true' : null,
        'data-wt-focus': 'item-' + w._k,
        onclick: function () { select(w._k); }
      }, [
        h('span', { class: 'wt-item-name' }, [w.name.trim() || 'Untitled work type']),
        h('span', { class: 'wt-item-meta' }, meta)
      ]);
      ui.list.appendChild(h('li', { class: 'wt-item' + (selected ? ' is-selected' : '') + (w.enabled ? '' : ' is-off') }, [b]));
      void i;
    });
  }

  function select(k) {
    if (S.sel === k) return;
    S.sel = k;
    S.pendingDelete = null;
    renderAll();
    if (window.matchMedia && window.matchMedia('(max-width: 860px)').matches) {
      S.ui.editor.scrollIntoView({ block: 'start' });
    }
  }

  // ---------- editor ----------

  function fid(w, f) { return 'wt-' + w._k + '-' + f; }

  function errNode(id) { return h('p', { class: 'rule-error', id: id, hidden: true }); }

  function setErr(input, node, msg) {
    if (!input || !node) return;
    node.textContent = msg || '';
    node.hidden = !msg;
    if (msg) input.setAttribute('aria-invalid', 'true'); else input.removeAttribute('aria-invalid');
  }

  function refreshErrors(v) {
    var r = S.ui.ed;
    if (!r) return;
    var w = byKey(r.key);
    if (!w) return;
    var e = v[w._k] || { cand: {}, pref: {} };
    setErr(r.name, r.nameErr, e.name);
    setErr(r.id, r.idErr, e.id);
    setErr(r.cap, r.capErr, e.capability);
    setErr(r.desc, r.descErr, e.desc);
    setErr(r.pos, r.posErr, e.pos);
    setErr(r.neg, r.negErr, e.neg);
    setErr(r.enabled, r.enabledErr, e.enabled);
    if (r.candListErr) { r.candListErr.textContent = e.candList || ''; r.candListErr.hidden = !e.candList; }
    r.cands.forEach(function (c, i) { setErr(c.sel, c.err, e.cand[i]); setErr(c.pref, c.prefErr, e.pref[i]); });
    var label = w.name.trim() || 'work type';
    if (r.title) r.title.textContent = w.name.trim() || 'Untitled work type';
    if (r.tools) {
      r.tools[0].setAttribute('aria-label', 'Move ' + label + ' up');
      r.tools[1].setAttribute('aria-label', 'Move ' + label + ' down');
    }
  }

  function renderEditor(v, force) {
    var ui = S.ui;
    if (S.sel && !byKey(S.sel)) S.sel = null;
    if (!S.sel && S.draft.length) S.sel = S.draft[0]._k;
    if (!force && S.editorKey === S.sel && ui.ed) { refreshErrors(v); updateEditorDisabled(); return; }
    S.editorKey = S.sel;
    clear(ui.editor);
    ui.ed = null;
    var w = byKey(S.sel);
    ui.editor.hidden = !w;
    if (!w) return;
    var idx = indexOfKey(w._k);
    var r = { key: w._k, cands: [] };
    ui.ed = r;

    r.title = h('h3', { id: fid(w, 'h') }, [w.name.trim() || 'Untitled work type']);
    ui.editor.setAttribute('aria-labelledby', fid(w, 'h'));
    ui.editor.removeAttribute('aria-label');

    var enabled = h('input', {
      type: 'checkbox', checked: !!w.enabled, 'data-wt-focus': 'enabled', 'aria-describedby': fid(w, 'enabled-err'),
      onchange: function (ev) { w.enabled = ev.target.checked; onEdit(false); }
    });
    r.enabled = enabled;
    r.enabledErr = errNode(fid(w, 'enabled-err'));
    var mvName = w.name.trim() || 'work type';
    r.tools = [
      btn('Move up', 'btn--small', function () { move(w._k, -1); }, { disabled: idx === 0, 'data-wt-focus': 'up', 'aria-label': 'Move ' + mvName + ' up' }),
      btn('Move down', 'btn--small', function () { move(w._k, 1); }, { disabled: idx === S.draft.length - 1, 'data-wt-focus': 'down', 'aria-label': 'Move ' + mvName + ' down' }),
      btn('Duplicate', 'btn--small', function () { duplicate(w._k); }, { 'data-wt-focus': 'dup' }),
      btn('Delete', 'btn--small btn--danger', function () { S.pendingDelete = w._k; renderAll(true); focusTag('del-confirm') || focusTag('del-close'); }, { 'data-wt-focus': 'del' })
    ];
    ui.editor.appendChild(h('div', { class: 'wt-editor-head' }, [
      r.title,
      h('div', { class: 'wt-item-tools rule-ctl' }, [h('label', { class: 'check' }, [enabled, 'Enabled'])].concat(r.tools))
    ]));

    if (S.pendingDelete === w._k) ui.editor.appendChild(deletePanel(w));

    // Shown on a draft created from a legacy tier, so no chain model is dropped silently.
    if (w._import) {
      var ik = [h('p', null, [w._import.head])];
      if (w._import.omit.length) {
        ik.push(h('p', null, ['Left out ' + w._import.omit.length + (w._import.omit.length === 1 ? ' model:' : ' models:')]));
        ik.push(h('ul', null, w._import.omit.map(function (t) { return h('li', null, [t]); })));
      }
      ui.editor.appendChild(h('div', { class: 'notice notice--ok', role: 'status' }, ik));
    }

    // Name, ID, capability
    r.name = h('input', {
      id: fid(w, 'name'), type: 'text', value: w.name, autocomplete: 'off', 'data-wt-focus': 'name',
      'aria-describedby': fid(w, 'name-err'),
      oninput: function (ev) { w.name = ev.target.value; onEdit(false); }
    });
    r.nameErr = errNode(fid(w, 'name-err'));
    r.id = h('input', {
      id: fid(w, 'id'), type: 'text', value: w.id, autocomplete: 'off', spellcheck: 'false', class: 'in-mono',
      readOnly: w._saved, 'data-wt-focus': 'id',
      'aria-describedby': fid(w, 'id-hint') + ' ' + fid(w, 'id-err'),
      oninput: function (ev) { w.id = ev.target.value; onEdit(false); }
    });
    r.idErr = errNode(fid(w, 'id-err'));
    r.cap = h('select', {
      id: fid(w, 'cap'), 'data-wt-focus': 'cap', 'aria-describedby': fid(w, 'cap-err'),
      onchange: function (ev) { w.capability = ev.target.value; onEdit(true); }
    }, CAPS.map(function (c) { return h('option', { value: c.v, selected: c.v === w.capability }, [c.l]); }));
    if (!CAPS.some(function (c) { return c.v === w.capability; })) {
      r.cap.insertBefore(h('option', { value: w.capability, selected: true }, [w.capability || 'Choose…']), r.cap.firstChild);
    }
    r.capErr = errNode(fid(w, 'cap-err'));

    ui.editor.appendChild(h('div', { class: 'wt-fields rule-grid' }, [
      h('div', { class: 'field' }, [h('label', { for: fid(w, 'name') }, ['Name']), r.name, r.nameErr]),
      h('div', { class: 'field' }, [
        h('label', { for: fid(w, 'id') }, ['ID']), r.id,
        h('p', { class: 'hint', id: fid(w, 'id-hint') }, [w._saved ? 'Saved IDs cannot change. Duplicate to start a new one.' : 'Starts with a lowercase letter; then lowercase letters, numbers, - or _, up to 64 in all. Fixed once saved.']),
        r.idErr
      ]),
      h('div', { class: 'field' }, [h('label', { for: fid(w, 'cap') }, ['Capability']), r.cap, r.capErr])
    ]));

    r.desc = h('textarea', {
      id: fid(w, 'desc'), rows: '2', value: w.description, 'data-wt-focus': 'desc', 'aria-describedby': fid(w, 'desc-hint') + ' ' + fid(w, 'desc-err'),
      oninput: function (ev) { w.description = ev.target.value; onEdit(false); }
    });
    r.descErr = errNode(fid(w, 'desc-err'));
    ui.editor.appendChild(h('div', { class: 'field' }, [
      h('label', { for: fid(w, 'desc') }, ['Description']),
      r.desc,
      h('p', { class: 'hint', id: fid(w, 'desc-hint') }, ['Required. What this work is, up to ' + LIM.desc + ' bytes. The decision model reads it.']),
      r.descErr
    ]));

    var exHint = 'One prompt per line, up to ' + LIM.examples + ' lines of ' + LIM.example + ' bytes each.';
    ui.editor.appendChild(h('div', { class: 'wt-examples rule-grid' }, [
      exampleField(w, r, 'pos', 'Examples that fit', exHint, '_pos', 'positive_examples'),
      exampleField(w, r, 'neg', 'Examples that do not fit', exHint, '_neg', 'negative_examples')
    ]));

    ui.editor.appendChild(candidatesBlock(w, v, r));
    refreshErrors(v);
    updateEditorDisabled();
  }

  function exampleField(w, r, f, label, hint, rawKey, arrKey) {
    if (typeof w[rawKey] !== 'string') w[rawKey] = w[arrKey].join('\n');
    r[f] = h('textarea', {
      id: fid(w, f), rows: '4', value: w[rawKey], spellcheck: 'false', 'data-wt-focus': f,
      'aria-describedby': fid(w, f + '-hint') + ' ' + fid(w, f + '-err'),
      oninput: function (ev) { w[rawKey] = ev.target.value; w[arrKey] = lines(ev.target.value); onEdit(false); }
    });
    r[f + 'Err'] = errNode(fid(w, f + '-err'));
    return h('div', { class: 'field' }, [
      h('label', { for: fid(w, f) }, [label]),
      r[f],
      h('p', { class: 'hint', id: fid(w, f + '-hint') }, [hint]),
      r[f + 'Err']
    ]);
  }

  function candidatesBlock(w, v, r) {
    var capModels = modelsFor(w.capability);
    var list = h('ol', { class: 'wt-candidates chain' });
    w.candidates.forEach(function (c, i) {
      var used = new Set();
      w.candidates.forEach(function (o, j) { if (j !== i && o.model) used.add(o.model); });
      var selId = fid(w, 'c' + i);
      var st = c.model ? candStatus(w, c.model) : 'ok';
      var warnId = selId + '-warn';
      var sel = h('select', {
        id: selId, 'data-wt-focus': 'c' + i + '-model',
        'aria-describedby': selId + '-err' + (st === 'remote' || st === 'unavailable' ? ' ' + warnId : ''),
        onchange: function (ev) { c.model = ev.target.value; onEdit(true); }
      });
      if (!c.model) sel.appendChild(h('option', { value: '', selected: true }, ['Choose a model…']));
      if (c.model && st !== 'ok') {
        // Retained as saved; shown so it is never silently dropped or mistaken for usable.
        sel.appendChild(h('option', { value: c.model, selected: true }, [c.model + RETAINED[st]]));
      }
      if (capModels.length) {
        sel.appendChild(h('optgroup', { label: 'Local models' }, capModels.map(function (m) {
          return h('option', { value: m.id, selected: m.id === c.model, disabled: used.has(m.id) }, [modelText(m)]);
        })));
      }
      var err = errNode(selId + '-err');
      var warn = null;
      if (st === 'remote') warn = 'Not used: this model runs on a remote provider, and work type routing only runs local models. It is kept as saved until you remove it.';
      else if (st === 'unavailable') warn = 'Not used: this local model is not available, so routing skips it. It is kept as saved until you remove it.';
      var prefId = fid(w, 'p' + i);
      var pref = h('textarea', {
        id: prefId, rows: '2', value: c.preference, 'data-wt-focus': 'c' + i + '-pref',
        'aria-describedby': prefId + '-hint ' + prefId + '-err',
        oninput: function (ev) { c.preference = ev.target.value; onEdit(false); }
      });
      var prefErr = errNode(prefId + '-err');
      var nm = c.model || 'candidate ' + (i + 1);
      var ctl = h('div', { class: 'chain-ctl' }, [
        btn('Up', 'btn--small', function () { moveCand(w, i, -1); }, { disabled: i === 0, 'aria-label': 'Move ' + nm + ' up', 'data-wt-focus': 'c' + i + '-up' }),
        btn('Down', 'btn--small', function () { moveCand(w, i, 1); }, { disabled: i === w.candidates.length - 1, 'aria-label': 'Move ' + nm + ' down', 'data-wt-focus': 'c' + i + '-down' }),
        btn('Remove', 'btn--small btn--danger', function () { removeCand(w, i); }, { 'aria-label': 'Remove ' + nm, 'data-wt-focus': 'c' + i + '-rm' })
      ]);
      r.cands.push({ sel: sel, err: err, pref: pref, prefErr: prefErr });
      list.appendChild(h('li', { class: 'wt-candidate' }, [
        h('div', { class: 'field' }, [
          h('label', { for: selId }, [(i === 0 ? 'First choice' : 'Choice ' + (i + 1)) + ' model']), sel, err,
          warn ? h('p', { class: 'rule-error', id: warnId }, [warn]) : null
        ]),
        h('div', { class: 'field' }, [
          h('label', { for: prefId }, ['Favor it when']), pref,
          h('p', { class: 'hint', id: prefId + '-hint' }, ['Optional, up to ' + LIM.pref + ' bytes.']),
          prefErr
        ]),
        ctl
      ]));
    });

    var taken = new Set(w.candidates.map(function (c) { return c.model; }));
    var free = capModels.filter(function (m) { return !taken.has(m.id); });
    var full = w.candidates.length >= LIM.cands;
    r.candListErr = errNode(fid(w, 'c-err'));
    var add = btn('Add candidate', 'btn--small', function () {
      if (!free.length || w.candidates.length >= LIM.cands) return;
      w.candidates.push({ model: free[0].id, preference: '' });
      onEdit(true);
      focusTag('c' + (w.candidates.length - 1) + '-model');
    }, { disabled: !free.length || full, 'data-wt-focus': 'c-add', 'aria-describedby': fid(w, 'c-hint') + ' ' + fid(w, 'c-err') });

    var bad = ineligible(w);
    var kids = [
      h('legend', null, ['Model candidates']),
      h('p', { class: 'hint', id: fid(w, 'c-hint') }, [
        full ? 'This work type has the maximum of ' + LIM.cands + ' candidates.'
          : !capModels.length
            ? 'No local model does ' + capLabel(w.capability).toLowerCase() + ' in this scope. Work type routing only runs local models.'
            : !free.length ? 'Every matching local model is already listed.'
              : 'Local models only, in order of preference. The decision model reads each note to judge when to favor that model.'
      ]),
      r.enabledErr,
      r.candListErr
    ];
    if (w.candidates.length) kids.push(list);
    else kids.push(h('p', { class: 'block-note' }, [w.enabled ? 'No candidates yet.' : 'No candidates. This work type is off, so it can be saved without any.']));
    var row = [add];
    if (bad.length) {
      row.push(btn('Remove ' + bad.length + (bad.length === 1 ? ' unused candidate' : ' unused candidates'), 'btn--small btn--danger', function () {
        w.candidates = w.candidates.filter(function (c) { return bad.indexOf(c) < 0; });
        onEdit(true);
        focusTag('c-add') || focusTag('cap');
      }, { 'data-wt-focus': 'c-bad' }));
    }
    kids.push(h('div', { class: 'add-chain notice-actions' }, row));
    return h('fieldset', { class: 'wt-cands phrases' }, kids);
  }

  function deletePanel(w) {
    var refs = refsFor(w.id);
    var ws = S.scope === 'workspace';
    if (w._saved && refs.length) {
      return h('div', { class: 'notice notice--bad', role: 'alert' }, [
        h('p', null, ['“' + (w.name || w.id) + '” is used by ' + (refs.length === 1 ? 'this rule' : 'these rules') + ': ' + refs.join(', ') + '. Remove the work type from ' + (refs.length === 1 ? 'that rule' : 'those rules') + ' and save the rules first, then delete it.']),
        h('div', { class: 'notice-actions' }, [btn('Close', 'btn--small', cancelDelete, { 'data-wt-focus': 'del-close' })])
      ]);
    }
    return h('div', { class: 'notice notice--bad', role: 'alert' }, [
      h('p', null, ['Delete “' + (w.name || w.id || 'Untitled work type') + '” from the draft? ' +
        (ws && w._saved ? 'In this workspace it is hidden; the global work type is kept. ' : '') +
        'Nothing changes until you save.']),
      h('div', { class: 'notice-actions' }, [
        btn('Cancel', 'btn--small', cancelDelete, { 'data-wt-focus': 'del-cancel' }),
        btn('Delete work type', 'btn--small btn--danger', function () { removeWorkType(w._k); }, { 'data-wt-focus': 'del-confirm' })
      ])
    ]);
  }

  function cancelDelete() { S.pendingDelete = null; renderAll(true); focusTag('del'); }

  function updateEditorDisabled() {
    var r = S.ui.ed;
    if (!r) return;
    var b = busy();
    S.ui.editor.querySelectorAll('input, select, textarea, button').forEach(function (el) {
      if (b) { if (!el.disabled) { el.disabled = true; el.setAttribute('data-wt-busy', ''); } }
      else if (el.hasAttribute('data-wt-busy')) { el.disabled = false; el.removeAttribute('data-wt-busy'); }
    });
  }

  function focusTag(tag) {
    var t = S.ui && S.ui.root.querySelector('[data-wt-focus="' + tag + '"]');
    if (t && !t.disabled) { t.focus(); return true; }
    return false;
  }

  // ---------- edits ----------

  function uniqueId(base) {
    var taken = idTaken();
    S.draft.forEach(function (w) { taken.add(w.id); });
    var b = String(base || '').toLowerCase().replace(/[^a-z0-9_-]/g, '').replace(/^[^a-z]+/, '').slice(0, 64) || 'work-type';
    if (ID_RE.test(b) && !taken.has(b)) return b;
    for (var n = 2; ; n++) {
      var s = '-' + n;
      var c = b.slice(0, 64 - s.length) + s;
      if (!taken.has(c)) return c;
    }
  }

  function uniqueName(base) {
    var names = new Set();
    S.draft.forEach(function (w) { names.add(w.name.trim().toLowerCase()); });
    var b = fitBytes(base, LIM.name) || 'Work type';
    if (!names.has(b.toLowerCase())) return b;
    for (var n = 2; ; n++) {
      var s = ' ' + n;
      var c = fitBytes(b, LIM.name - s.length) + s;
      if (!names.has(c.toLowerCase())) return c;
    }
  }

  function announce(text) { S.notice = { kind: 'ok', text: text }; }

  function addWorkType() {
    if (busy() || S.draft.length >= LIM.types) return;
    var w = {
      id: uniqueId('work-type'), name: uniqueName('New work type'), description: '',
      capability: 'text.generate', enabled: true, positive_examples: [], negative_examples: [], candidates: [],
      _k: 'wt' + (++S.keySeq), _saved: false, _pos: '', _neg: ''
    };
    S.draft.push(w);
    S.sel = w._k;
    S.pendingDelete = null;
    S.notice = null;
    onEdit(true);
    focusTag('name');
  }

  function duplicate(k) {
    var src = byKey(k); if (!src) return;
    if (S.draft.length >= LIM.types) {
      S.notice = { kind: 'bad', text: 'This scope has the maximum of ' + LIM.types + ' work types. Delete one before duplicating.' };
      renderAll();
      return;
    }
    var w = clean(src);
    w.id = uniqueId((src.id || 'work-type') + '-copy');
    w.name = uniqueName((src.name.trim() || 'Work type') + ' copy');
    w._k = 'wt' + (++S.keySeq); w._saved = false;
    w._pos = src._pos; w._neg = src._neg;
    S.draft.splice(indexOfKey(k) + 1, 0, w);
    S.sel = w._k;
    announce('Duplicated as “' + w.name + '”. Save to keep it.');
    onEdit(true);
    focusTag('name');
  }

  function move(k, d) {
    var i = indexOfKey(k), j = i + d;
    if (i < 0 || j < 0 || j >= S.draft.length) return;
    var t = S.draft[i]; S.draft[i] = S.draft[j]; S.draft[j] = t;
    announce('Moved to position ' + (j + 1) + ' of ' + S.draft.length + '.');
    onEdit(true);
    if (!focusTag(d < 0 ? 'up' : 'down')) focusTag(d < 0 ? 'down' : 'up');
  }

  function removeWorkType(k) {
    var i = indexOfKey(k); if (i < 0) return;
    var w = S.draft[i];
    if (w._saved && refsFor(w.id).length) return;
    S.draft.splice(i, 1);
    S.pendingDelete = null;
    var next = S.draft[i] || S.draft[i - 1];
    S.sel = next ? next._k : null;
    announce('Deleted “' + (w.name || w.id) + '” from the draft. Save to apply.');
    onEdit(true);
    if (!(next && focusTag('item-' + next._k))) S.ui.addBtn.focus();
  }

  function moveCand(w, i, d) {
    var j = i + d; if (j < 0 || j >= w.candidates.length) return;
    var t = w.candidates[i]; w.candidates[i] = w.candidates[j]; w.candidates[j] = t;
    onEdit(true);
    if (!focusTag('c' + j + (d < 0 ? '-up' : '-down'))) focusTag('c' + j + '-model');
  }

  function removeCand(w, i) {
    w.candidates.splice(i, 1);
    onEdit(true);
    var n = Math.min(i, w.candidates.length - 1);
    if (n < 0 || !focusTag('c' + n + '-model')) focusTag('c-add');
  }

  // ---------- save bar ----------

  function renderActions() {
    var ui = S.ui;
    var d = dirty();
    var ws = S.scope === 'workspace';
    ui.state.className = 'save-state' + (d ? ' is-dirty' : '');
    ui.state.textContent = S.saving ? 'Saving work types…'
      : S.resetting ? 'Resetting to global…'
        : S.loading ? 'Loading…'
          : d ? 'Unsaved work type changes'
            : ws ? (S.base && S.base.has_override ? 'Saved. Some work types differ from global.' : 'Saved. Following global work types.')
              : 'Saved';
    ui.saveBtn.disabled = !d || busy();
    ui.discardBtn.disabled = !d || busy();
    ui.resetBtn.hidden = !(ws && S.base && S.base.has_override);
    ui.resetBtn.disabled = busy();
    ui.addBtn.disabled = busy();
    updateEditorDisabled();
    renderImport();
  }

  function discard() {
    if (!S.base || busy()) return;
    adoptSnapshot(S.base);
    S.notice = null; S.pendingDelete = null;
    invalidateTry();
    renderAll(true);
    S.ui.addBtn.focus();
  }

  function adoptSnapshot(snap) {
    var oldKeys = new Map();
    S.draft.forEach(function (w) { if (w.id) oldKeys.set(w.id, w._k); });
    var selId = (byKey(S.sel) || {}).id;
    S.base = snap;
    var used = new Set();
    S.draft = snap.work_types.map(function (w) {
      var k = oldKeys.has(w.id) && !used.has(oldKeys.get(w.id)) ? oldKeys.get(w.id) : null;
      if (k) used.add(k);
      return toDraft(w, k);
    });
    var keep = null;
    S.draft.forEach(function (w) { if (w.id === selId) keep = w._k; });
    S.sel = keep || (S.draft[0] ? S.draft[0]._k : null);
    S.editorKey = null;
  }

  function save() {
    if (!dirty() || busy()) return;
    if (S.draft.length > LIM.types) {
      S.notice = { kind: 'bad', text: 'A scope can have at most ' + LIM.types + ' work types. Delete ' + (S.draft.length - LIM.types) + ' before saving. Your draft is kept.' };
      renderAll();
      S.ui.saveBtn.focus();
      return;
    }
    var v = validate();
    var firstBad = null;
    S.draft.forEach(function (w) { if (!firstBad && v[w._k].count) firstBad = w; });
    if (firstBad) {
      S.notice = { kind: 'bad', text: 'Fix the highlighted fields before saving. Your draft is kept.' };
      S.sel = firstBad._k;
      renderAll(true);
      var inv = S.ui.editor.querySelector('[aria-invalid="true"]');
      if (inv) inv.focus();
      return;
    }
    var scope = S.scope;
    S.saving = true; S.notice = null;
    renderAll();
    api('PUT', API, { revision: S.base.revision, work_types: S.draft.map(clean) }).then(function (r) {
      if (scope !== S.scope) return;
      S.saving = false;
      if (r.ok && r.data && Array.isArray(r.data.work_types)) {
        adoptSnapshot(normSnap(r.data));
        S.notice = { kind: 'ok', text: 'Work types saved.' };
        renderAll(true);
        emit('harness-router:work-types-saved');
        emit('harness-router:work-types-catalog', committed());
        return;
      }
      if (r.ok) {
        S.notice = { kind: 'ok', text: 'Work types saved.' };
        emit('harness-router:work-types-saved');
        load(scope, null, true);
        return;
      }
      S.notice = r.status === 409 ? { kind: 'conflict' } : { kind: 'bad', text: failText(r, 'save work types') };
      renderAll();
      focusTag(r.status === 409 ? 'keep' : '') || S.ui.saveBtn.focus();
    });
  }

  function askReset() {
    if (busy()) return;
    S.pendingReset = true;
    renderAll();
    focusTag('reset-cancel');
  }

  function doReset() {
    if (busy() || !S.base) return;
    var scope = S.scope;
    S.pendingReset = false; S.resetting = true; S.notice = null;
    renderAll();
    api('DELETE', API, { revision: S.base.revision }).then(function (r) {
      if (scope !== S.scope) return;
      S.resetting = false;
      if (r.ok) {
        S.draft = [];
        emit('harness-router:work-types-saved');
        if (r.data && Array.isArray(r.data.work_types)) {
          adoptSnapshot(normSnap(r.data));
          S.notice = { kind: 'ok', text: 'Work types reset to global.' };
          invalidateTry();
          renderAll(true);
          emit('harness-router:work-types-catalog', committed());
        } else {
          S.notice = { kind: 'ok', text: 'Work types reset to global.' };
          load(scope, null, true);
        }
        S.ui.addBtn.focus();
        return;
      }
      S.notice = r.status === 409 ? { kind: 'conflict' } : { kind: 'bad', text: failText(r, 'reset work types') };
      renderAll();
      focusTag('keep') || S.ui.resetBtn.focus();
    });
  }

  // ---------- try a prompt ----------

  function invalidateTry() {
    S.trySeq++;
    if (S.trying) { S.trying = false; }
    var res = S.ui && S.ui.tryResult;
    if (res && res.firstChild && !res.hasAttribute('data-stale')) {
      res.setAttribute('data-stale', '');
      var card = res.querySelector('.pv-card');
      if (card) card.classList.add('is-stale');
      res.insertBefore(h('p', { class: 'pv-note pv-note--stale' }, ['The draft changed after this result. Run it again to see the current decision.']), res.firstChild);
    }
  }

  function renderTryState() {
    var ui = S.ui;
    ui.tryBtn.disabled = S.trying || !S.base || S.loading;
    ui.tryBtn.textContent = S.trying ? 'Running decision…' : 'Run decision';
    ui.tryBtn.setAttribute('aria-busy', S.trying ? 'true' : 'false');
  }

  function runTry() {
    if (S.trying || !S.base) return;
    var prompt = S.ui.tryPrompt.value;
    clear(S.ui.tryResult);
    S.ui.tryResult.removeAttribute('data-stale');
    if (!prompt.trim()) {
      S.ui.tryPrompt.setAttribute('aria-invalid', 'true');
      S.ui.tryResult.appendChild(h('p', { class: 'rule-error', role: 'alert' }, ['Enter a prompt to try.']));
      S.ui.tryPrompt.focus();
      return;
    }
    var seq = ++S.trySeq;
    var scope = S.scope;
    var fromDraft = dirty();
    S.trying = true;
    renderTryState();
    S.ui.tryResult.appendChild(h('p', { class: 'pv-note', role: 'status' }, ['Asking the decision model…']));
    api('POST', API + '/try', {
      revision: S.base.revision,
      work_types: S.draft.map(clean),
      prompt: prompt,
      harness: S.ui.tryHarness.value.trim()
    }).then(function (r) {
      if (seq !== S.trySeq || scope !== S.scope) return; // stale: draft or scope changed
      S.trying = false;
      renderTryState();
      clear(S.ui.tryResult);
      if (!r.ok) {
        S.ui.tryResult.appendChild(h('div', { class: 'notice notice--bad', role: 'alert' }, [
          h('p', null, [r.status === 409 ? 'Work types changed since you loaded them. Load the latest, then try again.' : failText(r, 'run the decision')]),
          h('div', { class: 'notice-actions' }, [btn('Retry', 'btn--small', runTry, { 'data-wt-focus': 'try-retry' })])
        ]));
        return;
      }
      S.ui.tryResult.appendChild(resultCard(r.data || {}, fromDraft));
    });
  }

  function resultCard(d, fromDraft) {
    var rows = [];
    function line(k, val) {
      if (val === null || val === undefined || val === '') return;
      rows.push(h('div', { class: 'pv-line' }, [h('dt', { class: 'pv-key' }, [k]), h('dd', { class: 'pv-val' }, [String(val)])]));
    }
    var conf = d.confidence;
    if (typeof conf === 'number') conf = conf <= 1 ? Math.round(conf * 100) + '%' : String(conf);
    line('Destination', d.destination);
    line('Work type', d.work_type);
    line('Model', d.model);
    line('Decision model', d.decision_model);
    line('Confidence', conf);
    line('Reason', d.reason);
    var kids = [h('p', { class: 'pv-head' }, [fromDraft ? 'Decision using your unsaved draft' : 'Decision using saved work types'])];
    var msg = safeServerMessage(d);
    if (msg && !rows.length) kids.push(h('p', { class: 'pv-note pv-note--bad' }, [msg]));
    if (rows.length) kids.push(h('dl', null, rows));
    var el = strArr(d.eligible_models);
    if (el.length) {
      kids.push(h('p', { class: 'pv-note' }, ['Eligible models']));
      kids.push(h('ul', { class: 'pv-chain' }, el.map(function (m) { return h('li', null, [h('span', { class: 'measured' }, [m])]); })));
    }
    if (!rows.length && !msg) kids.push(h('p', { class: 'pv-note' }, ['The gateway returned no decision.']));
    return h('div', { class: 'pv-card' }, kids);
  }

  // ---------- load ----------

  function load(scope, authedFetch, force) {
    if (typeof authedFetch === 'function') S.fetch = authedFetch;
    if (!S.fetch || !mount()) return Promise.resolve();
    scope = scope === 'workspace' ? 'workspace' : 'global';
    var same = scope === S.scope;
    var keepDraft = same && !force && dirty();
    if (!same) {
      S.scope = scope;
      S.base = null; S.draft = []; S.sel = null; S.editorKey = null;
      S.notice = null; S.pendingDelete = null; S.pendingReset = false;
      S.saving = false; S.resetting = false;
      S.trying = false; S.trySeq++;
      IMP.tier = null; IMP.cap = null; IMP.capFor = null; IMP.status = '';
      clear(S.ui.tryResult);
    }
    var seq = ++S.loadSeq;
    S.loading = true; S.loadError = null;
    renderAll();
    return api('GET', API).then(function (r) {
      if (seq !== S.loadSeq || scope !== S.scope) return;
      S.loading = false;
      if (!r.ok || !r.data) {
        S.loadError = failText(r.ok ? { status: 500 } : r, 'load work types');
        renderAll();
        return;
      }
      var snap = normSnap(r.data);
      if (keepDraft && dirty()) {
        if (sameRefData(S.base, snap)) {
          S.base.revision = snap.revision;
          S.base.chains = snap.chains; // tier chains are import sources only
        } else {
          S.notice = { kind: 'newer' };
        }
        renderAll();
      } else {
        adoptSnapshot(snap);
        if (!(force && S.notice && S.notice.kind === 'ok')) S.notice = null;
        invalidateTry();
        renderAll(true);
      }
      emit('harness-router:work-types-catalog', snap.work_types.map(clean));
    });
  }

  window.RouterWorkTypes = { load: load, dirty: dirty, busy: busy };
})();
