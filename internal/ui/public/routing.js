(() => {
  'use strict';

  const $ = (id) => document.getElementById(id);

  const state = {
    snap: null,        // last snapshot the server confirmed
    draft: null,       // { tiers: {name: [model]}, rules: [{uid, name, enabled, harness, workspace, keywords, target}] }
    tierOrder: [],
    saving: false,
    loading: false,
    draftVersion: 0,   // bumped on every draft edit; preview results remember the version they ran against
    previewGen: 0,     // in-flight preview marker; older responses are dropped
    lastPreview: null, // { version, card }
    uid: 0,
  };

  // ---------- DOM helpers (textContent only; the CSP forbids inline anything) ----------

  function el(tag, props, ...children) {
    const n = document.createElement(tag);
    if (props) {
      for (const [k, v] of Object.entries(props)) {
        if (v == null) continue;
        if (k === 'class') n.className = v;
        else if (k === 'text') n.textContent = v;
        else if (k === 'dataset') Object.assign(n.dataset, v);
        else if (k === 'for' || k.startsWith('aria-') || k === 'role') n.setAttribute(k, v);
        else if (k in n) n[k] = v;
        else n.setAttribute(k, v);
      }
    }
    for (const c of children) if (c != null) n.append(c);
    return n;
  }

  // ---------- snapshot and draft ----------

  function normalizeSnapshot(data) {
    // Null prototype: tier IDs are arbitrary strings, including "__proto__"
    // and "constructor", which a plain object mishandles.
    const tiers = Object.create(null);
    if (data && data.tiers) {
      for (const [name, chain] of Object.entries(data.tiers)) {
        tiers[name] = Array.isArray(chain) ? chain.map(String) : [];
      }
    }
    return {
      revision: data && typeof data.revision === 'string' ? data.revision : '',
      models: data && Array.isArray(data.models) ? data.models.map(String) : [],
      tiers,
      rules: data && Array.isArray(data.rules) ? data.rules.map((r) => ({
        name: typeof r.name === 'string' ? r.name : '',
        enabled: !!r.enabled,
        harness: typeof r.harness === 'string' ? r.harness : '',
        workspace: typeof r.workspace === 'string' ? r.workspace : '',
        keywords: Array.isArray(r.keywords) ? r.keywords.map(String) : [],
        target: typeof r.target === 'string' ? r.target : '',
      })) : [],
    };
  }

  function draftFromSnapshot(snap) {
    // Null prototype for the same reason as normalizeSnapshot: lookups and
    // assignments by tier ID must never touch Object.prototype.
    const tiers = Object.create(null);
    for (const [t, c] of Object.entries(snap.tiers)) tiers[t] = c.slice();
    return {
      tiers,
      rules: snap.rules.map((r) => ({ uid: ++state.uid, ...r, keywords: r.keywords.slice() })),
    };
  }

  function canon(tiers, rules) {
    return JSON.stringify({
      t: state.tierOrder.map((t) => [t, tiers[t] || []]),
      r: rules.map((r) => [r.name, r.enabled, r.harness, r.workspace, r.keywords, r.target]),
    });
  }

  function isDirty() {
    if (!state.snap || !state.draft) return false;
    return canon(state.draft.tiers, state.draft.rules) !== canon(state.snap.tiers, state.snap.rules);
  }

  function cleanRule(r) {
    return {
      name: r.name.trim(),
      enabled: !!r.enabled,
      harness: r.harness.trim(),
      workspace: r.workspace.trim(),
      keywords: r.keywords.map((k) => k.trim()).filter(Boolean),
      target: r.target,
    };
  }

  function configPayload() {
    return {
      tiers: Object.fromEntries(state.tierOrder.map((t) => [t, (state.draft.tiers[t] || []).slice()])),
      rules: state.draft.rules.map(cleanRule),
    };
  }

  // The gateway requires a nonempty default tier, and a private tier that was
  // saved with models must keep at least one; every other tier may be emptied.
  function tierMustStayFilled(tier) {
    return tier === 'default' || (tier === 'private' && (state.snap.tiers[tier] || []).length > 0);
  }

  // The gateway refuses a rule target that names an empty tier.
  function eligibleTierTargets() {
    return state.tierOrder.filter((t) => (state.draft.tiers[t] || []).length > 0);
  }

  function markChanged() {
    state.draftVersion++;
    updateSavebar();
    markPreviewStale();
  }

  // ---------- banners and busy state ----------

  function clearBanners() {
    $('notice').hidden = true;
    $('error').hidden = true;
  }

  function showNotice(msg) {
    $('error').hidden = true;
    const n = $('notice');
    n.textContent = msg;
    n.hidden = false;
  }

  function showError(msg, opts) {
    $('notice').hidden = true;
    $('error-msg').textContent = msg;
    $('error-retry').hidden = !(opts && opts.retry);
    $('error-reload').hidden = !(opts && opts.reload);
    $('error').hidden = false;
  }

  function setBusy(busy) {
    $('workbench').inert = busy;
    updateSavebar();
  }

  function updateSavebar() {
    const dirty = isDirty();
    const stateEl = $('save-state');
    if (state.saving) {
      stateEl.textContent = 'Saving the draft…';
    } else if (dirty) {
      stateEl.textContent = 'Unsaved changes — new requests still use the saved configuration';
    } else {
      stateEl.textContent = 'No unsaved changes';
    }
    stateEl.classList.toggle('is-dirty', dirty && !state.saving);
    $('save').disabled = !dirty || state.saving;
    $('save').textContent = state.saving ? 'Saving…' : 'Save changes';
    $('discard').disabled = !dirty || state.saving;
  }

  // ---------- auth ----------

  function showAuth() {
    $('auth').hidden = false;
    $('main').inert = true;
    $('loading').hidden = true;
  }

  function hideAuth() {
    $('auth').hidden = true;
    $('main').inert = false;
  }

  async function exchangeTicket() {
    const m = location.hash.match(/[#&]ticket=([^&]+)/);
    if (!m) return;
    // Drop the ticket from history before anything else runs; it never reaches the query string.
    history.replaceState(null, '', location.pathname + location.search);
    try {
      await fetch('/_router/ui/exchange', {
        method: 'POST',
        credentials: 'same-origin',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ ticket: decodeURIComponent(m[1]) }),
      });
    } catch {
      // Includes a malformed ticket fragment.
      // The config load below will surface the failure as a signed-out state.
    }
  }

  async function readErr(r) {
    let text = '';
    try { text = await r.text(); } catch { return 'no response body'; }
    try {
      const j = JSON.parse(text);
      if (j && typeof j.error === 'string') return j.error;
      if (j && typeof j.message === 'string') return j.message;
    } catch { /* plain text */ }
    const t = text.trim();
    return t ? t.slice(0, 300) : 'status ' + r.status;
  }

  // ---------- load and adopt ----------

  function adoptSnapshot(data, replaceDraft) {
    state.snap = normalizeSnapshot(data);
    state.tierOrder = Object.keys(state.snap.tiers);
    $('revision').textContent = state.snap.revision || '—';
    if (replaceDraft || !state.draft) {
      state.draft = draftFromSnapshot(state.snap);
    } else {
      // A kept draft adopts any tier the server added since, at its server chain.
      for (const t of state.tierOrder) {
        if (!state.draft.tiers[t]) state.draft.tiers[t] = state.snap.tiers[t].slice();
      }
    }
    state.draftVersion++;
    renderAll();
    updateSavebar();
    markPreviewStale();
  }

  async function loadConfig(opts) {
    if (state.loading) return;
    state.loading = true;
    const force = !!(opts && opts.force);
    if (!state.snap) $('loading').hidden = false;
    try {
      const r = await fetch('/api/routing', { credentials: 'same-origin' });
      if (r.status === 401 || r.status === 403) { showAuth(); return; }
      if (!r.ok) {
        $('loading').hidden = true;
        showError('Could not load the routing configuration (' + (await readErr(r)) + ').', { retry: true });
        return;
      }
      const data = await r.json();
      // A dirty draft survives a reload unless the reload was asked for explicitly.
      const kept = !force && isDirty();
      adoptSnapshot(data, !kept);
      $('loading').hidden = true;
      $('savebar').hidden = false;
      $('workbench').hidden = false;
      if (force) showNotice('Loaded the latest saved configuration; the previous draft was discarded.');
      else if (kept) showNotice('Reloaded the saved configuration; your unsaved draft is kept.');
    } catch {
      $('loading').hidden = true;
      showError('Could not reach the gateway. Check that harness-router is running, then retry.', { retry: true });
    } finally {
      state.loading = false;
    }
  }

  // ---------- rendering: tier chains ----------

  function modelSelect(current, props) {
    const s = el('select', props);
    const models = state.snap.models;
    if (current && !models.includes(current)) {
      s.append(el('option', { value: current, text: current + ' (not available)' }));
    }
    for (const m of models) s.append(el('option', { value: m, text: m }));
    s.value = current;
    return s;
  }

  function renderTiers() {
    const wrap = $('tiers');
    wrap.textContent = '';
    $('tiers-empty').hidden = state.tierOrder.length > 0;
    for (const tier of state.tierOrder) {
      const chain = state.draft.tiers[tier] || [];
      const list = el('ol', { class: 'chain' });
      chain.forEach((model, i) => {
        const role = i === 0 ? 'primary' : 'fallback ' + i;
        const item = el('li', { class: 'chain-item' },
          el('span', { class: 'chain-role', text: role }),
          modelSelect(model, {
            'aria-label': 'Tier ' + tier + ', choice ' + (i + 1) + ' of ' + chain.length,
            dataset: { tier, idx: String(i) },
          }),
          el('div', { class: 'chain-ctl' },
            el('button', {
              type: 'button', class: 'btn btn--small', text: 'Up', disabled: i === 0,
              'aria-label': 'Move choice ' + (i + 1) + ' of tier ' + tier + ' up',
              dataset: { act: 'chain-up', tier, idx: String(i) },
            }),
            el('button', {
              type: 'button', class: 'btn btn--small', text: 'Down', disabled: i === chain.length - 1,
              'aria-label': 'Move choice ' + (i + 1) + ' of tier ' + tier + ' down',
              dataset: { act: 'chain-down', tier, idx: String(i) },
            }),
            el('button', {
              type: 'button', class: 'btn btn--small btn--danger', text: 'Remove', disabled: chain.length === 1 && tierMustStayFilled(tier),
              'aria-label': 'Remove choice ' + (i + 1) + ' from tier ' + tier,
              dataset: { act: 'chain-del', tier, idx: String(i) },
            }),
          ),
        );
        list.append(item);
      });
      const emptyNote = chain.length ? null : el('p', { class: 'hint', text: 'No models. Requests never route here, and rules cannot target this tier until a model is added.' });
      const add = el('button', {
        type: 'button', class: 'btn btn--small add-chain', text: chain.length ? 'Add fallback model' : 'Add a model',
        'aria-label': (chain.length ? 'Add a fallback model to tier ' : 'Add a model to tier ') + tier,
        disabled: state.snap.models.length === 0,
        dataset: { act: 'chain-add', tier },
      });
      wrap.append(el('fieldset', { class: 'tier' }, el('legend', { text: tier }), list, emptyNote, add));
    }
  }

  // ---------- rendering: rules ----------

  function ruleLabel(r, i) {
    return r.name.trim() || 'rule ' + (i + 1);
  }

  function ruleNode(r, i, total) {
    const label = ruleLabel(r, i);
    const idp = 'r' + r.uid;
    const eligibleTiers = eligibleTierTargets();
    const targets = new Set([...eligibleTiers, ...state.snap.models]);

    const targetSel = el('select', { id: idp + '-target', dataset: { field: 'target', uid: String(r.uid) } });
    if (r.target && !targets.has(r.target)) {
      const note = state.tierOrder.includes(r.target) ? ' (empty tier)' : ' (not available)';
      targetSel.append(el('option', { value: r.target, text: r.target + note }));
    }
    if (!r.target) targetSel.append(el('option', { value: '', text: 'Pick a target' }));
    if (eligibleTiers.length) {
      const g = el('optgroup', { label: 'Tiers' });
      for (const t of eligibleTiers) g.append(el('option', { value: t, text: t }));
      targetSel.append(g);
    }
    if (state.snap.models.length) {
      const g = el('optgroup', { label: 'Models' });
      for (const m of state.snap.models) g.append(el('option', { value: m, text: m }));
      targetSel.append(g);
    }
    targetSel.value = r.target;

    const phrases = el('fieldset', { class: 'phrases' }, el('legend', { text: 'Phrases' }));
    r.keywords.forEach((kw, j) => {
      phrases.append(el('div', { class: 'phrase-row' },
        el('input', {
          type: 'text', value: kw, autocomplete: 'off', spellcheck: false,
          'aria-label': 'Phrase ' + (j + 1) + ' of ' + label,
          dataset: { kw: String(j), uid: String(r.uid) },
        }),
        el('button', {
          type: 'button', class: 'btn btn--small btn--danger', text: 'Remove',
          'aria-label': 'Remove phrase ' + (j + 1) + ' of ' + label,
          dataset: { act: 'phrase-del', uid: String(r.uid), idx: String(j) },
        }),
      ));
    });
    phrases.append(
      el('p', { class: 'hint', text: 'Literal, case-insensitive match against the latest user message; any one phrase is enough.' }),
      el('button', {
        type: 'button', class: 'btn btn--small', text: 'Add phrase',
        'aria-label': 'Add a phrase to ' + label,
        dataset: { act: 'phrase-add', uid: String(r.uid) },
      }),
    );

    return el('li', { class: 'rule' + (r.enabled ? '' : ' is-off'), dataset: { uid: String(r.uid) } },
      el('div', { class: 'rule-bar' },
        el('span', { class: 'rule-pos measured', text: String(i + 1), 'aria-label': 'Priority ' + (i + 1) }),
        el('label', { class: 'check' },
          el('input', {
            type: 'checkbox', checked: r.enabled,
            'aria-label': label + ' enabled',
            dataset: { field: 'enabled', uid: String(r.uid) },
          }),
          ' Enabled',
        ),
        el('div', { class: 'rule-ctl' },
          el('button', {
            type: 'button', class: 'btn btn--small', text: 'Up', disabled: i === 0,
            'aria-label': 'Move ' + label + ' up', dataset: { act: 'rule-up', uid: String(r.uid) },
          }),
          el('button', {
            type: 'button', class: 'btn btn--small', text: 'Down', disabled: i === total - 1,
            'aria-label': 'Move ' + label + ' down', dataset: { act: 'rule-down', uid: String(r.uid) },
          }),
          el('button', {
            type: 'button', class: 'btn btn--small btn--danger', text: 'Delete',
            'aria-label': 'Delete ' + label, dataset: { act: 'rule-del', uid: String(r.uid) },
          }),
        ),
      ),
      el('div', { class: 'rule-grid' },
        el('div', { class: 'field' },
          el('label', { for: idp + '-name', text: 'Name' }),
          el('input', { id: idp + '-name', type: 'text', value: r.name, placeholder: 'Code review', autocomplete: 'off', spellcheck: false, dataset: { field: 'name', uid: String(r.uid) } }),
          el('p', { class: 'hint', text: 'A unique label; it appears as the matched rule in traces and previews.' }),
        ),
        el('div', { class: 'field' },
          el('label', { for: idp + '-target', text: 'Target' }),
          targetSel,
          el('p', { class: 'hint', text: 'A tier chain or a single model from the gateway.' }),
        ),
        el('div', { class: 'field' },
          el('label', { for: idp + '-harness', text: 'Harness' }),
          el('input', { id: idp + '-harness', class: 'in-mono', type: 'text', value: r.harness, autocomplete: 'off', spellcheck: false, dataset: { field: 'harness', uid: String(r.uid) } }),
          el('p', { class: 'hint', text: 'Optional. Exact harness ID; empty matches any harness.' }),
        ),
        el('div', { class: 'field' },
          el('label', { for: idp + '-workspace', text: 'Workspace' }),
          el('input', { id: idp + '-workspace', class: 'in-mono', type: 'text', value: r.workspace, autocomplete: 'off', spellcheck: false, dataset: { field: 'workspace', uid: String(r.uid) } }),
          el('p', { class: 'hint', text: 'Optional. Absolute directory (POSIX, Windows drive or UNC); matches it and everything beneath it.' }),
        ),
        phrases,
      ),
      el('p', { class: 'rule-error', hidden: true, dataset: { err: String(r.uid) } }),
    );
  }

  function renderRules() {
    const list = $('rules');
    list.textContent = '';
    const rules = state.draft.rules;
    $('rules-empty').hidden = rules.length > 0;
    // The empty state carries its own Add a rule button; one control at a time.
    $('add-rule').hidden = rules.length === 0;
    rules.forEach((r, i) => list.append(ruleNode(r, i, rules.length)));
  }

  function renderAll() {
    renderTiers();
    renderRules();
  }

  function refocus(selectors) {
    for (const sel of selectors) {
      const n = document.querySelector(sel);
      if (n && !n.disabled) { n.focus(); return; }
    }
  }

  // ---------- validation ----------

  function validate() {
    const byUid = new Map(); // uid -> [messages]
    const invalid = new Map(); // uid -> Set(fieldName)
    const names = new Map(); // lowercase name -> first uid
    const targets = new Set([...eligibleTierTargets(), ...state.snap.models]);
    const add = (uid, field, msg) => {
      if (!byUid.has(uid)) { byUid.set(uid, []); invalid.set(uid, new Set()); }
      byUid.get(uid).push(msg);
      if (field) invalid.get(uid).add(field);
    };
    for (const r of state.draft.rules) {
      const c = cleanRule(r);
      if (!c.name) {
        add(r.uid, 'name', 'Name the rule.');
      } else {
        const key = c.name.toLowerCase();
        if (names.has(key)) {
          add(r.uid, 'name', 'Another rule is already named "' + c.name + '"; names must be unique.');
          add(names.get(key), 'name', 'Another rule is also named "' + c.name + '"; names must be unique.');
        } else {
          names.set(key, r.uid);
        }
      }
      if (!c.harness && !c.workspace && c.keywords.length === 0) {
        add(r.uid, null, 'Add at least one condition: a harness, a workspace or a phrase.');
      }
      if (c.workspace && !/^(\/|[A-Za-z]:[\\/]|\\\\)/.test(c.workspace)) {
        add(r.uid, 'workspace', 'Workspace must be an absolute path, such as /Users/you/project, C:\\work\\project or \\\\server\\share.');
      }
      if (!c.target) {
        add(r.uid, 'target', 'Pick a target tier or model.');
      } else if (!targets.has(c.target)) {
        if (state.tierOrder.includes(c.target)) {
          add(r.uid, 'target', 'Tier "' + c.target + '" has no models; add one to it or pick another target.');
        } else {
          add(r.uid, 'target', 'Target "' + c.target + '" is not in the current configuration.');
        }
      }
    }
    const tierErrors = [];
    for (const t of state.tierOrder) {
      for (const m of state.draft.tiers[t] || []) {
        if (!state.snap.models.includes(m)) {
          tierErrors.push('Tier ' + t + ' includes "' + m + '", which is no longer available; pick another model.');
        }
      }
      if (tierMustStayFilled(t) && !(state.draft.tiers[t] || []).length) {
        tierErrors.push('Tier ' + t + ' needs at least one model.');
      }
    }
    return { byUid, invalid, tierErrors, ok: byUid.size === 0 && tierErrors.length === 0 };
  }

  function showValidation(v) {
    for (const li of $('rules').children) {
      const uid = Number(li.dataset.uid);
      const errEl = li.querySelector('[data-err]');
      const msgs = v.byUid.get(uid);
      errEl.hidden = !msgs;
      errEl.textContent = msgs ? msgs.join(' ') : '';
      for (const field of ['name', 'target', 'workspace']) {
        const input = li.querySelector('[data-field="' + field + '"]');
        if (input) {
          const bad = !!(v.invalid.get(uid) && v.invalid.get(uid).has(field));
          if (bad) input.setAttribute('aria-invalid', 'true');
          else input.removeAttribute('aria-invalid');
        }
      }
    }
    return v.ok;
  }

  function clearValidation() {
    showValidation({ byUid: new Map(), invalid: new Map(), tierErrors: [], ok: true });
  }

  // ---------- rule and chain mutations ----------

  function ruleByUid(uid) {
    return state.draft.rules.find((r) => r.uid === uid);
  }

  function moveInArray(arr, i, delta) {
    const j = i + delta;
    if (j < 0 || j >= arr.length) return false;
    const [x] = arr.splice(i, 1);
    arr.splice(j, 0, x);
    return true;
  }

  function addRule(example) {
    const defaultTarget = eligibleTierTargets()[0] || state.snap.models[0] || '';
    const rule = example
      ? { uid: ++state.uid, name: 'Code review', enabled: true, harness: '', workspace: '', keywords: ['code review', 'review this change'], target: defaultTarget }
      : { uid: ++state.uid, name: '', enabled: true, harness: '', workspace: '', keywords: [''], target: defaultTarget };
    state.draft.rules.push(rule);
    markChanged();
    renderRules();
    const name = document.getElementById('r' + rule.uid + '-name');
    if (name) name.focus();
    if (example) showNotice('Example rule added to the draft only. Edit it to fit your work, then Save changes — or Discard changes to drop it.');
  }

  function onPolicyClick(e) {
    const btn = e.target.closest('button[data-act]');
    if (!btn || state.saving) return;
    const act = btn.dataset.act;
    const uid = btn.dataset.uid ? Number(btn.dataset.uid) : null;
    const tier = btn.dataset.tier;
    const idx = btn.dataset.idx ? Number(btn.dataset.idx) : null;

    if (act === 'chain-up' || act === 'chain-down') {
      const delta = act === 'chain-up' ? -1 : 1;
      if (moveInArray(state.draft.tiers[tier], idx, delta)) {
        markChanged();
        renderTiers();
        const ni = idx + delta;
        refocus([
          '[data-act="' + act + '"][data-tier="' + CSS.escape(tier) + '"][data-idx="' + ni + '"]',
          '[data-act="' + (act === 'chain-up' ? 'chain-down' : 'chain-up') + '"][data-tier="' + CSS.escape(tier) + '"][data-idx="' + ni + '"]',
        ]);
      }
    } else if (act === 'chain-del') {
      const chain = state.draft.tiers[tier];
      if (chain.length > 1 || !tierMustStayFilled(tier)) {
        chain.splice(idx, 1);
        markChanged();
        renderTiers();
        // An emptied tier leaves the rule target options.
        if (!chain.length) renderRules();
        refocus([
          '[data-act="chain-del"][data-tier="' + CSS.escape(tier) + '"][data-idx="' + Math.min(idx, chain.length - 1) + '"]',
          '[data-act="chain-add"][data-tier="' + CSS.escape(tier) + '"]',
        ]);
      }
    } else if (act === 'chain-add') {
      const chain = state.draft.tiers[tier];
      chain.push(chain[chain.length - 1] || state.snap.models[0]);
      markChanged();
      renderTiers();
      // A tier that just gained its first model becomes a rule target option.
      if (chain.length === 1) renderRules();
      const sel = document.querySelector('select[data-tier="' + CSS.escape(tier) + '"][data-idx="' + (chain.length - 1) + '"]');
      if (sel) sel.focus();
    } else if (act === 'rule-up' || act === 'rule-down') {
      const i = state.draft.rules.findIndex((r) => r.uid === uid);
      if (moveInArray(state.draft.rules, i, act === 'rule-up' ? -1 : 1)) {
        markChanged();
        renderRules();
        refocus([
          '[data-act="' + act + '"][data-uid="' + uid + '"]',
          '[data-act="' + (act === 'rule-up' ? 'rule-down' : 'rule-up') + '"][data-uid="' + uid + '"]',
        ]);
      }
    } else if (act === 'rule-del') {
      const i = state.draft.rules.findIndex((r) => r.uid === uid);
      const label = ruleLabel(state.draft.rules[i], i);
      if (!window.confirm('Delete ' + label + ' from the draft? Discard changes can restore it only if it was saved before.')) return;
      state.draft.rules.splice(i, 1);
      markChanged();
      renderRules();
      $(state.draft.rules.length ? 'add-rule' : 'empty-add').focus();
    } else if (act === 'phrase-add') {
      ruleByUid(uid).keywords.push('');
      markChanged();
      renderRules();
      const r = ruleByUid(uid);
      const input = document.querySelector('input[data-uid="' + uid + '"][data-kw="' + (r.keywords.length - 1) + '"]');
      if (input) input.focus();
    } else if (act === 'phrase-del') {
      const r = ruleByUid(uid);
      r.keywords.splice(idx, 1);
      markChanged();
      renderRules();
      refocus([
        'input[data-uid="' + uid + '"][data-kw="' + Math.min(idx, r.keywords.length - 1) + '"]',
        '[data-act="phrase-add"][data-uid="' + uid + '"]',
      ]);
    }
  }

  function onPolicyInput(e) {
    const t = e.target;
    if (t.dataset.kw != null) {
      ruleByUid(Number(t.dataset.uid)).keywords[Number(t.dataset.kw)] = t.value;
      markChanged();
      return;
    }
    const field = t.dataset.field;
    if (!field) return;
    const r = ruleByUid(Number(t.dataset.uid));
    if (!r) return;
    if (field === 'enabled') {
      r.enabled = t.checked;
      t.closest('.rule').classList.toggle('is-off', !r.enabled);
    } else {
      r[field] = t.value;
    }
    markChanged();
  }

  function onTierChange(e) {
    const t = e.target;
    if (t.tagName === 'SELECT' && t.dataset.tier != null) {
      state.draft.tiers[t.dataset.tier][Number(t.dataset.idx)] = t.value;
      markChanged();
    }
  }

  // ---------- save and discard ----------

  async function save() {
    if (state.saving || !isDirty()) return;
    clearBanners();
    const v = validate();
    showValidation(v);
    if (!v.ok) {
      const msgs = [];
      if (v.byUid.size) msgs.push('Fix the highlighted rules.');
      msgs.push(...v.tierErrors);
      showError(msgs.join(' '));
      const firstBad = document.querySelector('[aria-invalid="true"], .rule-error:not([hidden])');
      if (firstBad) firstBad.scrollIntoView({ block: 'center' });
      return;
    }
    state.saving = true;
    setBusy(true);
    try {
      const r = await fetch('/api/routing', {
        method: 'PUT',
        credentials: 'same-origin',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ revision: state.snap.revision, ...configPayload() }),
      });
      if (r.status === 401 || r.status === 403) { showAuth(); return; }
      if (r.status === 409) {
        showError('The configuration changed elsewhere since this page loaded, so the save was refused. Your draft is kept in this tab: review it against the change, or discard it and load the latest.', { reload: true });
        return;
      }
      if (r.status === 400) {
        showError('The gateway rejected the draft: ' + (await readErr(r)), {});
        return;
      }
      if (!r.ok) {
        showError('Saving failed (' + (await readErr(r)) + '). The draft is kept in this tab.', {});
        return;
      }
      const snap = await r.json();
      adoptSnapshot(snap, true);
      clearValidation();
      showNotice('Saved. New requests route with revision ' + (state.snap.revision || 'unknown') + '.');
    } catch {
      showError('Could not reach the gateway to save. The draft is kept in this tab; retry when the gateway is back.');
    } finally {
      state.saving = false;
      setBusy(false);
      updateSavebar();
      $('save').focus();
    }
  }

  function discard() {
    if (!isDirty() || state.saving) return;
    if (!window.confirm('Discard all unsaved changes and return to the saved configuration?')) return;
    state.draft = draftFromSnapshot(state.snap);
    markChanged();
    renderAll();
    clearBanners();
    clearValidation();
    showNotice('Draft discarded; showing the saved configuration.');
  }

  // ---------- preview ----------

  function pvMessage(msg, bad) {
    const box = $('pv-result');
    box.textContent = '';
    box.append(el('p', { class: 'pv-note' + (bad ? ' pv-note--bad' : ''), text: msg }));
    state.lastPreview = null;
  }

  function markPreviewStale() {
    const p = state.lastPreview;
    if (!p || p.version === state.draftVersion) return;
    if (!p.card.classList.contains('is-stale')) {
      p.card.classList.add('is-stale');
      p.card.append(el('p', { class: 'pv-note pv-note--stale', text: 'The draft changed after this preview ran. Run it again to reflect the current draft.' }));
    }
  }

  function renderDecision(d, version) {
    const box = $('pv-result');
    box.textContent = '';
    const card = el('div', { class: 'pv-card' },
      el('p', { class: 'pv-head', text: d.matched_rule ? 'Matched rule: ' + d.matched_rule : 'No rule matched' }),
    );
    const line = (key, val, mono) => card.append(el('p', { class: 'pv-line' },
      el('span', { class: 'pv-key', text: key }),
      el('span', { class: 'pv-val' + (mono ? ' measured' : ''), text: val }),
    ));
    if (d.tier) line('Route', d.tier, true);
    if (d.stage) line('Stage', d.stage, true);
    // No confidence line: the preview never invokes the classifier, so any
    // confidence in the response is a placeholder, not a score.
    if (d.reason) line('Reason', String(d.reason));
    if (d.private) card.append(el('p', { class: 'pv-note', text: 'Private routing: only local backends are eligible. The reason above says what made this request private.' }));
    if (Array.isArray(d.chain) && d.chain.length) {
      card.append(el('p', { class: 'pv-key', text: 'Eligible backends, in order' }));
      const ol = el('ol', { class: 'pv-chain' });
      d.chain.forEach((m, i) => ol.append(el('li', null,
        el('span', { class: 'pv-role', text: i === 0 ? 'primary' : 'fallback ' + i }),
        el('span', { class: 'measured', text: String(m) }),
      )));
      card.append(ol);
    } else if (d.stage === 'B') {
      card.append(el('p', { class: 'pv-note pv-note--auto', text: 'Automatic classification required: no rule picked a route, so the classifier chooses the tier when a real request runs. This preview does not invoke it.' }));
    } else {
      card.append(el('p', { class: 'pv-note', text: 'No eligible backends for this route.' }));
    }
    box.append(card);
    state.lastPreview = { version, card };
    markPreviewStale();
  }

  async function runPreview(e) {
    e.preventDefault();
    if (state.saving) return;
    const prompt = $('pv-prompt').value;
    if (!prompt.trim()) {
      pvMessage('Type a sample prompt to preview against.', true);
      $('pv-prompt').focus();
      return;
    }
    const v = validate();
    showValidation(v);
    if (!v.ok) {
      pvMessage('Fix the highlighted rules first — the preview runs the draft as it would be saved.', true);
      return;
    }
    const gen = ++state.previewGen;
    const version = state.draftVersion;
    const btn = $('pv-run');
    btn.disabled = true;
    btn.textContent = 'Previewing…';
    try {
      const r = await fetch('/api/routing/preview', {
        method: 'POST',
        credentials: 'same-origin',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          ...configPayload(),
          prompt,
          harness: $('pv-harness').value.trim(),
          cwd: $('pv-cwd').value.trim(),
        }),
      });
      if (gen !== state.previewGen) return; // a newer preview owns the panel
      if (r.status === 401 || r.status === 403) { showAuth(); return; }
      if (!r.ok) {
        pvMessage('The gateway could not preview this request: ' + (await readErr(r)), true);
        return;
      }
      const d = await r.json();
      if (gen !== state.previewGen) return;
      renderDecision(d, version);
    } catch {
      if (gen === state.previewGen) pvMessage('Could not reach the gateway for the preview.', true);
    } finally {
      if (gen === state.previewGen) {
        btn.disabled = false;
        btn.textContent = 'Preview route';
      }
    }
  }

  // ---------- boot ----------

  function bind() {
    $('save').addEventListener('click', save);
    $('discard').addEventListener('click', discard);
    $('add-rule').addEventListener('click', () => addRule(false));
    $('empty-add').addEventListener('click', () => addRule(false));
    $('empty-example').addEventListener('click', () => addRule(true));
    $('error-dismiss').addEventListener('click', () => { $('error').hidden = true; });
    $('error-retry').addEventListener('click', () => { clearBanners(); loadConfig(); });
    $('error-reload').addEventListener('click', () => { clearBanners(); loadConfig({ force: true }); });
    $('auth-retry').addEventListener('click', () => { hideAuth(); loadConfig(); });
    $('preview-form').addEventListener('submit', runPreview);
    const policy = document.querySelector('.policy');
    policy.addEventListener('click', onPolicyClick);
    policy.addEventListener('input', onPolicyInput);
    $('tiers').addEventListener('change', onTierChange);
    window.addEventListener('beforeunload', (e) => {
      if (isDirty()) {
        e.preventDefault();
        e.returnValue = '';
      }
    });
    // The dev hot-reload client asks before reloading; hold the reload while
    // unsaved edits or an in-flight save would be lost. Manual navigation
    // still goes through the beforeunload prompt above.
    window.addEventListener('harness-router:before-dev-reload', (e) => {
      if (isDirty() || state.saving) e.preventDefault();
    });
  }

  async function boot() {
    bind();
    await exchangeTicket();
    loadConfig();
  }

  boot();
})();
