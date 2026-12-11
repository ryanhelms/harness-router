(() => {
  'use strict';

  const $ = (id) => document.getElementById(id);

  const state = {
    scope: 'global',   // 'global' | 'workspace'; a fresh tab always opens on global
    snap: null,        // last snapshot the server confirmed for the current scope
    draft: null,       // { tiers: {name: [model]}, rules: [{uid, name, enabled, harness, workspace, keywords, target}] }
    tierOrder: [],
    saving: false,
    restoring: false,
    loadGen: 0,        // in-flight load marker; older responses are dropped
    loadPromise: null, // the newest in-flight load, so a follow-up refresh can wait for it
    draftVersion: 0,   // bumped on every draft edit; preview results remember the version they ran against
    previewGen: 0,     // in-flight preview marker; older responses are dropped
    lastPreview: null, // { version, card }
    workTypes: null,   // [{id, name, enabled}] from the work-types catalog event, or null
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

  // The UI never shows a full local path; a workspace is named by its last segment.
  function baseName(p) {
    const parts = String(p).split(/[\\/]+/).filter(Boolean);
    return parts.length ? parts[parts.length - 1] : '';
  }

  // ---------- per-tab view session ----------

  const VIEW_KEY = 'harness-router-view';
  const VIEW_RE = /^[a-f0-9]{32}$/;

  function getView() {
    let v = null;
    try { v = sessionStorage.getItem(VIEW_KEY); } catch { return null; }
    return typeof v === 'string' && VIEW_RE.test(v) ? v : null;
  }

  function setView(v) {
    try { sessionStorage.setItem(VIEW_KEY, v); } catch { /* shell below */ }
  }

  function clearView() {
    try { sessionStorage.removeItem(VIEW_KEY); } catch { /* nothing to clear */ }
  }

  // A plain hash (#overview, #h-traces, #main) is anchor navigation, never a
  // ticket, and must not disturb an authorized session. A present ticket key
  // with an empty value returns '' — distinct from null for a missing key —
  // because an empty ticket must still scrub the tab like a rejected one.
  function ticketFromHash() {
    const m = location.hash.match(/(?:^#|&)ticket=([^&]*)/);
    return m ? m[1] : null;
  }

  // A job deep link (#job=<id>) may ride along with a ticket; it is kept when
  // its ID is plain, so the jobs list can open it after the exchange.
  const JOB_PART_RE = /^job=[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$/;

  function stripTicketFromHash() {
    const rest = location.hash.replace(/^#/, '').split('&')
      .filter((p) => p && !p.startsWith('ticket='));
    const job = rest.find((p) => JOB_PART_RE.test(p));
    const anchor = job ? '#' + job
      : (rest.length === 1 && /^[A-Za-z][\w.:-]*$/.test(rest[0]) ? '#' + rest[0] : '');
    history.replaceState(null, '', location.pathname + location.search + anchor);
  }

  async function exchangeTicket() {
    const ticket = ticketFromHash();
    if (ticket == null) return;
    // A fresh ticket fragment, even an empty one, supersedes whatever this
    // tab held before.
    clearView();
    // Drop the ticket from history before anything else runs; it never reaches
    // the query string, and any plain anchor riding along is kept.
    stripTicketFromHash();
    // An empty ticket has nothing to exchange; boot falls through to the
    // signed-out shell exactly as it does for a rejected ticket.
    if (!ticket) return;
    try {
      const r = await fetch('/_router/ui/exchange', {
        method: 'POST',
        credentials: 'same-origin',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ ticket: decodeURIComponent(ticket) }),
      });
      if (!r.ok) return;
      const j = await r.json();
      if (j && j.ok === true && typeof j.view === 'string' && VIEW_RE.test(j.view)) {
        setView(j.view);
      }
    } catch {
      // Includes a malformed ticket fragment; boot falls through to the signed-out shell.
    }
  }

  // Every authenticated call carries the per-tab view header; the view never
  // appears in this page's address bar or links. Resolves null when signed out.
  function authedFetch(path, opts) {
    const view = getView();
    if (!view) return Promise.resolve(null);
    const o = opts || {};
    return fetch(path, {
      ...o,
      credentials: 'same-origin',
      headers: { ...(o.headers || {}), 'X-Harness-Router-View': view },
    });
  }

  // ---------- work types and jobs: work-types.js and the images panel's jobs.js ----------
  // Both are optional: a missing or throwing module never blocks this editor.

  function workTypesApi() {
    const w = window.RouterWorkTypes;
    return w && typeof w === 'object' ? w : null;
  }

  function wtCall(name, fallback, ...args) {
    const w = workTypesApi();
    if (!w || typeof w[name] !== 'function') return fallback;
    try { return w[name](...args); } catch { return fallback; }
  }

  function wtDirty() { return !!wtCall('dirty', false); }
  function wtBusy() { return !!wtCall('busy', false); }

  // Loads work types for the scope the radios show; never a scope the page has
  // not switched to yet.
  function wtLoad() {
    const checked = document.querySelector('input[name="scope"]:checked');
    const scope = checked && checked.value === 'workspace' ? 'workspace' : 'global';
    if (scope !== state.scope) return;
    const p = wtCall('load', null, scope, authedFetch);
    if (p && typeof p.catch === 'function') p.catch(() => {});
  }

  // A refresh after a legacy write: skipped while a work-type write runs; the
  // module keeps its own drafts.
  function wtRefresh() {
    if (!wtBusy()) wtLoad();
  }

  // ---------- image jobs panel ----------
  // The jobs list is the images plugin's <images-jobs>. The section shows
  // only when GET /api/plugins lists that panel; without it the section stays
  // hidden and nothing else is requested.
  let jobsState = 'idle'; // idle | loading | started
  async function jobsStart() {
    const section = $('workspace-jobs');
    if (!section || jobsState !== 'idle') return;
    jobsState = 'loading';
    let listed = false;
    try {
      const r = await authedFetch('/api/plugins', { cache: 'no-store' });
      const data = r && r.ok ? await r.json() : null;
      const list = data && Array.isArray(data.panels) ? data.panels : [];
      listed = list.some((p) => p && p.plugin === 'images' && p.element === 'images-jobs' && p.module === '/plugins/images/jobs.js');
    } catch { /* no panel list: leave the section hidden */ }
    if (!listed) { jobsState = 'idle'; return; }
    jobsState = 'started';
    const node = document.createElement('images-jobs');
    section.append(node);
    section.hidden = false;
    const script = document.createElement('script');
    script.type = 'module';
    script.src = '/plugins/images/jobs.js';
    document.head.append(script);
    customElements.whenDefined('images-jobs').then(() => {
      try { node.start(authedFetch); } catch { /* the jobs list reports its own failures */ }
    });
  }
  // ---------- end image jobs panel ----------

  // The catalog the work-types module last advertised, or null when none was
  // (older gateway, or the module is absent): only then are work type IDs
  // valid rule targets.
  function normalizeCatalog(list) {
    if (!Array.isArray(list)) return null;
    const out = [];
    const seen = new Set();
    for (const w of list) {
      if (!w || typeof w.id !== 'string' || !w.id || seen.has(w.id)) continue;
      seen.add(w.id);
      out.push({
        id: w.id,
        name: typeof w.name === 'string' && w.name.trim() ? w.name.trim() : w.id,
        enabled: w.enabled !== false,
      });
    }
    return out;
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
      workspace: data && typeof data.workspace === 'string' ? data.workspace : '',
      scope: data && data.scope === 'workspace' ? 'workspace' : 'global',
      hasOverride: !!(data && data.has_override),
      // Global, read-only gateway settings shown on the page and never sent
      // back in a PUT. A snapshot without routing_mode comes from a gateway
      // that predates routing modes and behaves tier-first.
      routingMode: data && data.routing_mode === 'provider_first' ? 'provider_first' : 'tier_first',
      decisionModels: data && Array.isArray(data.decision_models) ? data.decision_models.map(String) : [],
      // Read-only setup status: true only when a selected decision model is
      // verified. Null when the snapshot predates setup_verified — the status
      // is unknown then, not failed. hasDecisionModels tells an explicitly
      // empty selection apart from a legacy snapshot without the list at all.
      setupVerified: data && typeof data.setup_verified === 'boolean' ? data.setup_verified : null,
      hasDecisionModels: !!(data && Array.isArray(data.decision_models)),
      minConfidence: data && typeof data.min_confidence === 'number' && isFinite(data.min_confidence)
        && data.min_confidence >= 0 && data.min_confidence <= 1 ? data.min_confidence : null,
      decisionTimeoutMs: data && typeof data.decision_timeout_ms === 'number' && isFinite(data.decision_timeout_ms)
        && data.decision_timeout_ms > 0 ? Math.round(data.decision_timeout_ms) : null,
      tiers,
      // Where each visible rule comes from, keyed by its stable id: "global"
      // or "workspace". resetIds lists inherited rules this workspace changed.
      ruleSources: data && data.rule_sources && typeof data.rule_sources === 'object' ? Object.assign(Object.create(null), data.rule_sources) : Object.create(null),
      resetIds: new Set(data && Array.isArray(data.reset_ids) ? data.reset_ids.filter((x) => typeof x === 'string') : []),
      diagnostics: data && Array.isArray(data.diagnostics) ? data.diagnostics.filter((d) => d && typeof d.rule === 'string') : [],
      rules: data && Array.isArray(data.rules) ? data.rules.map((r) => ({
        // The gateway's stable rule id. It rides through every edit and save
        // so a renamed or reordered rule stays the same rule. New rules have
        // none until the gateway assigns one.
        id: typeof r.id === 'string' ? r.id : '',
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
      r: rules.map((r) => [r.id || '', r.name, r.enabled, r.harness, r.workspace, r.keywords, r.target]),
    });
  }

  function isDirty() {
    if (!state.snap || !state.draft) return false;
    return canon(state.draft.tiers, state.draft.rules) !== canon(state.snap.tiers, state.snap.rules);
  }

  // What a rule draft was built against: the saved rules and tiers plus the
  // scope and inheritance they came from. Two snapshots with equal prints
  // differ only in revision and server metadata, so a dirty draft may move to
  // the newer revision without hiding anyone else's change. Tier keys are
  // sorted so server key order cannot read as a change.
  function rulesPrint(s) {
    return JSON.stringify({
      s: s.scope,
      w: s.workspace,
      o: s.hasOverride,
      t: Object.keys(s.tiers).sort().map((t) => [t, s.tiers[t]]),
      r: s.rules.map((r) => [r.id || '', r.name, r.enabled, r.harness, r.workspace, r.keywords, r.target]),
      src: Object.keys(s.ruleSources).sort().map((k) => [k, s.ruleSources[k]]),
    });
  }

  function cleanRule(r) {
    const out = {};
    if (typeof r.id === 'string' && r.id) out.id = r.id;
    return Object.assign(out, {
      name: r.name.trim(),
      enabled: !!r.enabled,
      harness: r.harness.trim(),
      workspace: r.workspace.trim(),
      keywords: r.keywords.map((k) => k.trim()).filter(Boolean),
      target: r.target,
    });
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

  // Work type IDs are rule targets only when the gateway advertised a catalog.
  function workTypeIds() {
    return state.workTypes ? state.workTypes.map((w) => w.id) : [];
  }

  function allTargets() {
    return new Set([...eligibleTierTargets(), ...state.snap.models, ...workTypeIds()]);
  }

  function markChanged() {
    state.draftVersion++;
    updateSavebar();
    markPreviewStale();
    refreshOrigins();
  }

  // Edits to an inherited rule change its origin label in place, without a
  // re-render that would move focus.
  function refreshOrigins() {
    if (!state.snap || !state.draft) return;
    for (const li of $('rules').querySelectorAll('.rule')) {
      const r = ruleByUid(Number(li.dataset.uid));
      const bar = li.querySelector('.rule-bar');
      if (!r || !bar) continue;
      const o = ruleOrigin(r);
      let chip = bar.querySelector('.rule-origin');
      if (!o) { if (chip) chip.remove(); continue; }
      if (!chip) { chip = el('span'); bar.querySelector('.rule-pos').after(chip); }
      chip.className = 'rule-origin' + (o.tone ? ' rule-origin--' + o.tone : '');
      chip.textContent = o.text;
    }
  }

  // ---------- routing mode copy ----------
  // The gateway's routing mode is global configuration, edited only in
  // ~/.harness-router/config.yaml; this page describes whichever policy is
  // active and never offers controls for it. The decision settings block
  // (see Decision below) renders the policy metadata.

  function isProviderFirst() {
    return !!(state.snap && state.snap.routingMode === 'provider_first');
  }

  const MODE_COPY = {
    provider_first: {
      modeLabel: 'Provider-first',
      modeNote: 'Provider-first: a request stays with its native provider unless the decision model confidently moves it. With work types, the decision model can pick a work type and one of the generation models that work type allows. For a legacy rule that nominates a local candidate, it can only approve that candidate or decline it. After an inconclusive, invalid or failed vote, the gateway asks the next eligible decision model while the shared timeout has time left. With no confident answer by the deadline, the request stays with its native provider. Requests with privacy requirements run locally or are refused.',
      pagehead: 'The first enabled rule that matches decides, deterministically. A rule can constrain selection to a work type, and the decision model then picks one of its eligible local candidates. A legacy rule nominates an explicitly local model, or a tier whose models are all local, for the decision model to approve or decline. With no matching work-type rule, the decision model may still match a configured work type before the request goes to its native provider. Requests with privacy requirements run locally or are refused, never sent to a remote provider.',
      emptyRules: 'No rules yet. The decision model can still match a prompt to an enabled work type and move it to one of that type\'s eligible local candidates; otherwise the request stays with its harness\'s native model and provider. Requests with privacy requirements still run locally or are refused, never sent to a remote provider. Add a rule to constrain matching work to a work type, or to nominate an explicitly local model or an all-local tier for the decision model to approve or decline.',
      tiersNote: 'A tier is an ordered fallback chain. In provider-first mode a rule can move work to a tier only when every model configured in it is local; a tier with any remote member leaves matching requests with the native provider. Tiers themselves come from the gateway configuration file.',
      previewNote: 'Runs the decision against this draft exactly as shown, unsaved edits included. Routing only: no model is invoked — not even the decision model — and the prompt stays on this machine.',
      targetHint: 'A tier or a single model. Only an explicitly local model, or a tier whose configured models are all local, can move a matching request; any other target leaves it with the native provider.',
      targetHintTypes: 'A work type limits the decision model to that type\'s eligible local candidates. A model, or a tier whose models are all local, is a legacy nomination the decision model approves or declines; any other target leaves the request with its native provider.',
    },
    tier_first: {
      modeLabel: 'Tier-first',
      modeNote: 'Tier-first: matched requests route to a tier\'s fallback chain, and unmatched requests follow session affinity or the automatic classifier.',
      pagehead: 'The first enabled rule that matches a request picks its route. Built-in routing for privacy, explicit overrides, tool continuations and large context runs first and can override a match. Unmatched requests follow session affinity or the automatic classifier.',
      emptyRules: 'No rules yet. Built-in routing for privacy, explicit overrides, tool continuations and large context still runs. Session affinity and the automatic classifier still handle everything else. Add a rule to pin work you recognize to a tier or model of your choice, such as sending code review to your strongest tier.',
      tiersNote: 'The gateway tries compatible models in this order. Tiers themselves come from the gateway configuration file.',
      previewNote: 'Runs the decision against this draft exactly as shown, unsaved edits included. Routing only: no model is invoked and the prompt stays on this machine.',
      targetHint: 'A tier chain or a single model from the gateway.',
      targetHintTypes: 'A work type from the editor above, a tier chain or a single model from the gateway.',
    },
  };

  function modeCopy() {
    return MODE_COPY[isProviderFirst() ? 'provider_first' : 'tier_first'];
  }

  function applyModeCopy() {
    const c = modeCopy();
    // The page heading note describes work types and stays fixed; the
    // mode-specific rule copy lives with the rules.
    $('rules-mode-note').textContent = c.pagehead;
    $('rules-empty-note').textContent = c.emptyRules;
    $('tiers-note').textContent = c.tiersNote;
    $('preview-note').textContent = c.previewNote;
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
    updateScopeUI();
    updateSavebar();
    Decision.sync(); // Verify & apply waits for a rule write to finish
  }

  function scopeLabel() {
    return state.scope === 'global' ? 'the global defaults' : 'this workspace';
  }

  function updateSavebar() {
    const dirty = isDirty();
    // Rule writes and Verify & apply share one configuration revision, so
    // they never run at the same time.
    const held = Decision.busy();
    const stateEl = $('save-state');
    if (state.saving) {
      stateEl.textContent = 'Saving the rule draft to ' + scopeLabel() + '…';
    } else if (state.restoring) {
      stateEl.textContent = 'Restoring the global rules and tier chains…';
    } else if (dirty && held) {
      stateEl.textContent = 'Unsaved rule changes to ' + scopeLabel() + ' — Save rules waits until the decision settings finish';
    } else if (dirty) {
      stateEl.textContent = 'Unsaved rule changes to ' + scopeLabel() + ' — new requests still use the saved configuration';
    } else {
      stateEl.textContent = 'No unsaved rule changes';
    }
    stateEl.classList.toggle('is-dirty', dirty && !state.saving && !state.restoring);
    $('save').disabled = !dirty || state.saving || state.restoring || held;
    $('save').textContent = state.saving ? 'Saving…' : 'Save rules';
    $('discard').disabled = !dirty || state.saving || state.restoring;
  }

  // ---------- scope ----------

  function setScopeRadios() {
    $('scope-global').checked = state.scope === 'global';
    $('scope-workspace').checked = state.scope === 'workspace';
  }

  function updateScopeUI() {
    const busy = state.saving || state.restoring;
    $('scope-global').disabled = busy;
    $('scope-workspace').disabled = busy;
    setScopeRadios();
    const snap = state.snap;
    const ws = snap && snap.workspace ? baseName(snap.workspace) : '';
    $('scope-ws-name').textContent = ws ? '(' + ws + ')' : '';
    const note = $('scope-note');
    const restore = $('restore-global');
    let noteText = '';
    let showRestore = false;
    if (!snap) {
      noteText = '';
    } else if (state.scope === 'global') {
      // The global response's has_override describes the global scope itself,
      // never this workspace, so the note makes no claim about local overrides.
      noteText = 'Global work types, rules and tier chains apply to every workspace that has not overridden them.';
    } else if (snap.hasOverride) {
      noteText = 'This workspace overrides some settings. Each work type is overridden on its own; Reset to global in the work type editor affects work types only. Edited rules replace the whole rule list here, and edited tier chains replace only those chains. Everything else still follows the global defaults.';
      showRestore = true;
    } else {
      noteText = 'This workspace follows the global defaults. Saving an edit overrides only what you change: a single work type, the whole rule list, or one tier chain.';
    }
    // The note is a polite live region; rewriting the same text would re-announce
    // it on every busy-state repaint.
    if (note.textContent !== noteText) note.textContent = noteText;
    restore.hidden = !showRestore;
    if (showRestore) restore.disabled = busy || Decision.busy();
  }

  function resetPreviewButton() {
    const btn = $('pv-run');
    btn.disabled = false;
    btn.textContent = 'Preview route';
  }

  // ---------- confirmation dialog ----------
  // The in-page replacement for window.confirm on the two workspace-protecting
  // actions: discarding a dirty draft on a scope switch, and removing a
  // workspace override. The native <dialog> traps focus, cancels on Escape and
  // restores focus to the opener by itself; its close event fires once per
  // open, so an accepted action cannot apply twice.

  const confirmCtl = { onAccept: null, onCancel: null };

  function openConfirm(opts) {
    const dlg = $('confirm');
    if (dlg.open) return; // one question at a time
    $('confirm-h').textContent = opts.title;
    $('confirm-p').textContent = opts.body;
    $('confirm-accept').textContent = opts.acceptLabel;
    $('confirm-cancel').textContent = opts.cancelLabel;
    confirmCtl.onAccept = opts.onAccept || null;
    confirmCtl.onCancel = opts.onCancel || null;
    // Escape closes without touching returnValue, so it must start empty.
    dlg.returnValue = '';
    dlg.showModal();
    $('confirm-cancel').focus(); // the safe answer is the default
  }

  function onConfirmClose() {
    const run = $('confirm').returnValue === 'accept' ? confirmCtl.onAccept : confirmCtl.onCancel;
    confirmCtl.onAccept = null;
    confirmCtl.onCancel = null;
    if (run) run();
  }

  function focusScopeRadio() {
    $(state.scope === 'global' ? 'scope-global' : 'scope-workspace').focus();
  }

  function applyScopeSwitch(next) {
    state.scope = next;
    // A preview that is still in flight belongs to the old scope; drop it.
    state.previewGen++;
    resetPreviewButton();
    $('pv-result').textContent = '';
    state.lastPreview = null;
    clearBanners();
    updateScopeUI();
    loadConfig({ force: true, quiet: true });
    // The radios now show the new scope, so work types follow it.
    wtLoad();
  }

  function onScopeChange(e) {
    const next = e.target.value === 'workspace' ? 'workspace' : 'global';
    if (next === state.scope) return;
    // A rule or work-type write in flight belongs to this scope; finish it first.
    if (state.saving || state.restoring || wtBusy()) {
      setScopeRadios();
      if (wtBusy()) showNotice('A work type change is still saving. Switch scope once it finishes.');
      return;
    }
    const rulesDirty = isDirty();
    const typesDirty = wtDirty();
    if (rulesDirty || typesDirty) {
      // The radios keep showing the current scope while the dialog asks.
      setScopeRadios();
      const what = rulesDirty && typesDirty ? 'unsaved rule and work type changes'
        : (rulesDirty ? 'unsaved rule changes' : 'unsaved work type changes');
      openConfirm({
        title: 'Discard unsaved changes?',
        body: 'This scope has ' + what + '. Switching to ' +
          (next === 'global' ? 'the global defaults' : 'this workspace') + ' discards them.',
        acceptLabel: 'Discard and switch',
        cancelLabel: 'Keep editing',
        onAccept: () => {
          // A save or restore may have started from this dialog's opener race;
          // re-check before discarding anything. Dirty state is not re-checked:
          // the user already chose to discard it.
          if (state.saving || state.restoring || wtBusy()) { setScopeRadios(); focusScopeRadio(); return; }
          applyScopeSwitch(next);
          focusScopeRadio();
        },
        onCancel: focusScopeRadio,
      });
      return;
    }
    applyScopeSwitch(next);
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
    applyModeCopy();
    Decision.renderMeta();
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
    updateScopeUI();
    updateSavebar();
    markPreviewStale();
  }

  function loadConfig(opts) {
    const p = loadConfigOnce(opts);
    state.loadPromise = p;
    p.then(() => { if (state.loadPromise === p) state.loadPromise = null; });
    return p;
  }

  // Never rejects: every failure lands in a banner.
  async function loadConfigOnce(opts) {
    const force = !!(opts && opts.force);
    const quiet = !!(opts && opts.quiet);
    const scope = state.scope;
    const gen = ++state.loadGen;
    if (!state.snap) $('loading').hidden = false;
    try {
      const r = await authedFetch('/api/routing?scope=' + encodeURIComponent(scope));
      if (gen !== state.loadGen) return; // a newer load or restore owns the page
      if (!r || r.status === 401) { showAuth(); return; }
      if (!r.ok) {
        $('loading').hidden = true;
        showError('Could not load the routing configuration (' + (await readErr(r)) + ').', { retry: true });
        return;
      }
      const data = await r.json();
      if (gen !== state.loadGen) return;
      // A dirty draft survives a reload unless the reload was asked for explicitly.
      const kept = !force && isDirty();
      if (kept && rulesPrint(normalizeSnapshot(data)) !== rulesPrint(state.snap)) {
        // The saved rules or tiers moved under this draft. Advancing its
        // baseline would let the next save overwrite that change, so the
        // draft keeps its original revision and Save changes reports the
        // conflict until the user chooses to load the latest.
        $('loading').hidden = true;
        showError('The saved ' + (scope === 'global' ? 'global rules' : 'rules for this workspace') +
          ' changed elsewhere. Your unsaved rule draft is kept, but Save rules will report a conflict until you discard it and load the latest.', { reload: true });
        return;
      }
      adoptSnapshot(data, !kept);
      $('loading').hidden = true;
      $('meta-box').hidden = false;
      $('scope-box').hidden = false;
      $('savebar').hidden = false;
      $('workbench').hidden = false;
      if (force && !quiet) showNotice('Loaded the latest saved configuration; the previous draft was discarded.');
      else if (kept && !quiet) showNotice('Reloaded the saved configuration; your unsaved draft is kept.');
    } catch {
      if (gen !== state.loadGen) return;
      $('loading').hidden = true;
      showError('Could not reach the gateway. Check that harness-router is running, then retry.', { retry: true });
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

  // The workspace condition is a fixed choice, never a typed path: any
  // workspace, the bound workspace (shown by basename only), or a condition
  // kept from an earlier configuration (shown by a neutral label so no stored
  // path is ever displayed). Option values are opaque tokens — no filesystem
  // path ever enters a DOM attribute; the real paths live only in JS memory
  // (state.snap.workspace and legacyWorkspaceBySelect), where onPolicyInput
  // resolves them. Re-renders triggered by other fields rebuild the same
  // options from the rule's stored value, so a legacy value survives until
  // this control itself is changed. Keyed weakly by the select element itself:
  // rule UIDs grow without bound across reads, saves and scope switches, and
  // an unmounted control's entry must be collectable with it.
  const legacyWorkspaceBySelect = new WeakMap(); // select element -> originally saved workspace path
  function workspaceSelect(r, idp) {
    const s = el('select', { id: idp + '-workspace', dataset: { field: 'workspace', uid: String(r.uid) } });
    s.append(el('option', { value: 'any', text: 'Any workspace' }));
    const bound = state.snap.workspace;
    if (bound) {
      const name = baseName(bound);
      s.append(el('option', { value: 'bound', text: 'This workspace' + (name ? ' (' + name + ')' : '') }));
    }
    if (r.workspace && !isBoundWorkspace(r.workspace)) {
      legacyWorkspaceBySelect.set(s, r.workspace);
      s.append(el('option', { value: 'legacy', text: 'Existing workspace condition (kept as saved)' }));
    }
    s.value = !r.workspace ? 'any' : (isBoundWorkspace(r.workspace) ? 'bound' : 'legacy');
    return s;
  }

  // A gateway that scopes the editor to the viewer writes the bound
  // workspace as "."; older gateways write its full path. Both mean here.
  function isBoundWorkspace(v) {
    return !!v && (v === '.' || v === state.snap.workspace);
  }

  function boundWorkspaceValue(current) {
    if (isBoundWorkspace(current)) return current;
    return state.snap.rules.some((x) => x.workspace === '.') ? '.' : state.snap.workspace;
  }

  // Inheritance, shown only where it means something: in the workspace scope.
  function ruleOrigin(r) {
    if (state.snap.scope !== 'workspace') return null;
    if (!r.id) return { text: 'New in this draft', tone: 'cool' };
    const src = state.snap.ruleSources[r.id];
    const saved = state.snap.rules.find((x) => x.id === r.id);
    const edited = saved && canon([], [saved]) !== canon([], [r]);
    if (src === 'global') return edited ? { text: 'Inherited from global, edited here', tone: 'warn' } : { text: 'Inherited from global', tone: '' };
    if (src === 'workspace') return state.snap.resetIds.has(r.id) ? { text: 'Global rule changed for this workspace', tone: 'warn' } : { text: 'This workspace only', tone: 'cool' };
    return null;
  }

  function ruleDiagnostic(r) {
    const saved = r.id ? state.snap.rules.find((x) => x.id === r.id) : null;
    if (!saved || saved.name !== r.name) return '';
    const d = state.snap.diagnostics.find((x) => x.rule === r.name);
    if (!d) return '';
    return d.earlier_rule ? 'The earlier rule “' + d.earlier_rule + '” matches first whenever this one would, so this rule never applies.'
      : 'An earlier rule matches first whenever this one would.';
  }

  function targetHint() {
    const c = modeCopy();
    return state.workTypes && state.workTypes.length ? c.targetHintTypes : c.targetHint;
  }

  // Builds a rule's target options from the current tiers, models and any
  // advertised work types, keeping the rule's own value selected even when it
  // is no longer offered. Rebuilt in place on catalog changes, so the rest of
  // the rule — and focus — is untouched.
  function fillTargetSelect(sel, r) {
    sel.textContent = '';
    const eligibleTiers = eligibleTierTargets();
    const targets = allTargets();
    const types = state.workTypes || [];
    if (r.target && !targets.has(r.target)) {
      const note = state.tierOrder.includes(r.target) ? ' (empty tier)' : ' (not available)';
      sel.append(el('option', { value: r.target, text: r.target + note }));
    }
    if (!r.target) sel.append(el('option', { value: '', text: 'Pick a target' }));
    if (types.length) {
      const g = el('optgroup', { label: 'Work types' });
      for (const w of types) {
        if (!w.enabled && w.id !== r.target) continue;
        const label = (w.name !== w.id ? w.name + ' (' + w.id + ')' : w.id) + (w.enabled ? '' : ', turned off');
        g.append(el('option', { value: w.id, text: label }));
      }
      if (g.children.length) sel.append(g);
    }
    if (eligibleTiers.length) {
      const g = el('optgroup', { label: 'Tiers' });
      for (const t of eligibleTiers) g.append(el('option', { value: t, text: t }));
      sel.append(g);
    }
    if (state.snap.models.length) {
      const g = el('optgroup', { label: 'Models' });
      for (const m of state.snap.models) g.append(el('option', { value: m, text: m }));
      sel.append(g);
    }
    sel.value = r.target;
  }

  function onWorkTypesCatalog(e) {
    const next = normalizeCatalog(e && e.detail);
    if (!next) return;
    state.workTypes = next;
    if (!state.snap || !state.draft) return;
    // Only the target options and hints change; drafts and focus stay put.
    for (const sel of $('rules').querySelectorAll('select[data-field="target"]')) {
      const r = ruleByUid(Number(sel.dataset.uid));
      if (r) fillTargetSelect(sel, r);
    }
    for (const hint of $('rules').querySelectorAll('[id$="-target-hint"]')) hint.textContent = targetHint();
    // Errors already on screen are re-checked against the new catalog.
    if ($('rules').querySelector('.rule-error:not([hidden])')) showValidation(validate());
  }

  function ruleNode(r, i, total) {
    const label = ruleLabel(r, i);
    const idp = 'r' + r.uid;
    const targetSel = el('select', {
      id: idp + '-target', 'aria-describedby': idp + '-target-hint',
      dataset: { field: 'target', uid: String(r.uid) },
    });
    fillTargetSelect(targetSel, r);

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

    const origin = ruleOrigin(r);
    const shadow = ruleDiagnostic(r);
    return el('li', { class: 'rule' + (r.enabled ? '' : ' is-off'), dataset: { uid: String(r.uid), ruleId: r.id || '' } },
      el('div', { class: 'rule-bar' },
        el('span', { class: 'rule-pos measured', text: String(i + 1), 'aria-label': 'Priority ' + (i + 1) }),
        origin ? el('span', { class: 'rule-origin' + (origin.tone ? ' rule-origin--' + origin.tone : ''), text: origin.text }) : null,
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
          el('p', { class: 'hint', id: idp + '-target-hint', text: targetHint() }),
        ),
        el('div', { class: 'field' },
          el('label', { for: idp + '-harness', text: 'Harness' }),
          el('input', { id: idp + '-harness', class: 'in-mono', type: 'text', value: r.harness, autocomplete: 'off', spellcheck: false, dataset: { field: 'harness', uid: String(r.uid) } }),
          el('p', { class: 'hint', text: 'Optional. Exact harness ID; empty matches any harness.' }),
        ),
        el('div', { class: 'field' },
          el('label', { for: idp + '-workspace', text: 'Workspace' }),
          workspaceSelect(r, idp),
          el('p', { class: 'hint', text: 'Optional. A condition saved earlier is kept until you change this choice; changing it cannot be undone from here.' }),
        ),
        phrases,
      ),
      shadow ? el('p', { class: 'rule-shadow', text: shadow }) : null,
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
    const targets = allTargets();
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
      if (!c.target) {
        add(r.uid, 'target', state.workTypes && state.workTypes.length
          ? 'Pick a target work type, tier or model.'
          : 'Pick a target tier or model.');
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
    if (example) showNotice('Example rule added to the draft only. Edit it to fit your work, then Save rules — or Discard rule changes to drop it.');
  }

  function onPolicyClick(e) {
    const btn = e.target.closest('button[data-act]');
    if (!btn || state.saving || state.restoring) return;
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
    } else if (field === 'workspace') {
      // The select carries opaque tokens only; the real value is resolved
      // from memory, so no DOM value — and nothing typed into the page —
      // can introduce a new workspace path.
      if (t.value === 'bound') r.workspace = boundWorkspaceValue(r.workspace);
      else if (t.value === 'legacy') r.workspace = legacyWorkspaceBySelect.has(t) ? legacyWorkspaceBySelect.get(t) : r.workspace;
      else r.workspace = '';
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

  // ---------- save, discard and restore ----------

  async function save() {
    if (state.saving || state.restoring || Decision.busy() || !isDirty()) return;
    clearBanners();
    const v = validate();
    showValidation(v);
    if (!v.ok) {
      const msgs = [];
      if (v.byUid.size) msgs.push('Fix the highlighted rules.');
      msgs.push(...v.tierErrors);
      showError(msgs.join(' '));
      // Tier errors live in the collapsed legacy area; open it so they show.
      if (v.tierErrors.length) $('legacy').open = true;
      const firstBad = document.querySelector('.policy [aria-invalid="true"], .policy .rule-error:not([hidden])');
      if (firstBad) firstBad.scrollIntoView({ block: 'center' });
      return;
    }
    const scope = state.scope;
    const gen = ++state.loadGen; // a save supersedes any in-flight load
    state.saving = true;
    setBusy(true);
    try {
      const r = await authedFetch('/api/routing?scope=' + encodeURIComponent(scope), {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ revision: state.snap.revision, ...configPayload() }),
      });
      if (!r || r.status === 401) { showAuth(); return; }
      if (r.status === 409) {
        showError('The ' + (scope === 'global' ? 'global' : 'workspace') + ' configuration changed elsewhere since this page loaded, so the save was refused. Your draft is kept in this tab: review it against the change, or discard it and load the latest.', { reload: true });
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
      if (scope !== state.scope || gen !== state.loadGen) return; // scope moved on; drop the stale reply
      adoptSnapshot(snap, true);
      clearValidation();
      showNotice('Saved to ' + scopeLabel() + '. New requests route with revision ' + (state.snap.revision || 'unknown') + '.');
      // The write moved the shared revision; bring the settings baseline along
      // without touching a settings draft, and let work types refresh theirs.
      Decision.afterRuleWrite();
      wtRefresh();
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
    if (!isDirty() || state.saving || state.restoring) return;
    if (!window.confirm('Discard all unsaved changes and return to the saved configuration?')) return;
    state.draft = draftFromSnapshot(state.snap);
    markChanged();
    renderAll();
    clearBanners();
    clearValidation();
    showNotice('Draft discarded; showing the saved configuration.');
  }

  function confirmRestoreGlobal() {
    if (state.saving || state.restoring || Decision.busy() || state.scope !== 'workspace') return;
    if (!state.snap || !state.snap.hasOverride) return;
    const dirtyNote = isDirty() ? ' The unsaved draft in this tab is discarded as well.' : '';
    openConfirm({
      title: 'Restore global rules and tier chains?',
      body: 'This deletes this workspace\'s rule list and edited tier chains on the server; they cannot be restored from this page. Work type overrides are not affected.' + dirtyNote,
      acceptLabel: 'Restore global rules and tier chains',
      cancelLabel: 'Keep the override',
      onAccept: restoreGlobal,
    });
  }

  // Deletes the workspace override on the server and re-inherits the global
  // defaults. Destructive and revision-guarded, so it runs only behind the
  // confirmation above, re-checks its guards on entry and refuses to race a
  // save or another restore.
  async function restoreGlobal() {
    if (state.saving || state.restoring || Decision.busy() || state.scope !== 'workspace') return;
    if (!state.snap || !state.snap.hasOverride) return;
    clearBanners();
    const gen = ++state.loadGen; // the restore supersedes any in-flight load
    state.restoring = true;
    const btn = $('restore-global');
    btn.textContent = 'Restoring…';
    setBusy(true);
    try {
      const r = await authedFetch('/api/routing?scope=workspace', {
        method: 'DELETE',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ revision: state.snap.revision }),
      });
      if (!r || r.status === 401) { showAuth(); return; }
      if (r.status === 409) {
        showError('The configuration changed elsewhere since this page loaded, so the restore was refused. Load the latest, review it, then restore again if you still want to.', { reload: true });
        return;
      }
      if (!r.ok) {
        showError('Restoring the global rules and tier chains failed (' + (await readErr(r)) + '). Nothing was changed.', {});
        return;
      }
      const snap = await r.json();
      if (state.scope !== 'workspace' || gen !== state.loadGen) return;
      adoptSnapshot(snap, true);
      clearValidation();
      showNotice('Restored the global rules and tier chains for this workspace, revision ' + (state.snap.revision || 'unknown') + '.');
      Decision.afterRuleWrite();
      wtRefresh();
    } catch {
      showError('Could not reach the gateway to restore the defaults. Nothing was changed; retry when the gateway is back.');
    } finally {
      state.restoring = false;
      btn.textContent = 'Restore global rules and tier chains';
      setBusy(false);
      updateSavebar();
      if (!btn.hidden && !btn.disabled) btn.focus();
      else $('scope-workspace').focus();
    }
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

  // New gateways report a destination ('provider', 'local', 'block',
  // 'pending'); older ones report tier/stage only, and that legacy shape must
  // keep rendering. No confidence line in either shape: the preview never
  // invokes the decision model or classifier, so any confidence in the
  // response is a placeholder, not a score.
  function renderDecision(d, version) {
    const box = $('pv-result');
    box.textContent = '';
    const card = el('div', { class: 'pv-card' },
      el('p', { class: 'pv-head', text: d.matched_rule ? 'Matched rule: ' + d.matched_rule : 'No rule matched' }),
    );
    const line = (key, val, mono, cls) => card.append(el('p', { class: 'pv-line' },
      el('span', { class: 'pv-key', text: key }),
      el('span', { class: 'pv-val' + (mono ? ' measured' : '') + (cls ? ' ' + cls : ''), text: val }),
    ));
    const note = (text, cls) => card.append(el('p', { class: 'pv-note' + (cls ? ' ' + cls : ''), text }));
    const chain = Array.isArray(d.chain) && d.chain.length ? d.chain : null;
    const chainList = (label) => {
      if (!chain) return;
      card.append(el('p', { class: 'pv-key', text: label }));
      const ol = el('ol', { class: 'pv-chain' });
      chain.forEach((m, i) => ol.append(el('li', null,
        el('span', { class: 'pv-role', text: i === 0 ? 'primary' : 'fallback ' + i }),
        el('span', { class: 'measured', text: String(m) }),
      )));
      card.append(ol);
    };
    const dest = typeof d.destination === 'string' ? d.destination : '';

    if (dest === 'provider') {
      line('Destination', 'Native provider');
      if (d.reason) line('Reason', String(d.reason));
      note('The request stays with the harness\'s own model and provider; the router does not redirect it, so there is no routed backend to show.');
    } else if (dest === 'local') {
      line('Destination', 'Local model');
      if (d.tier) line('Route', String(d.tier), true);
      if (d.reason) line('Reason', String(d.reason));
      chainList('Local models, in fallback order');
      if (d.private) note('Private routing: only local backends are eligible. The reason above says what made this request private.');
    } else if (dest === 'block') {
      line('Destination', 'Blocked', false, 'pv-val--block');
      if (d.reason) line('Reason', String(d.reason));
      note('The gateway refuses this request instead of sending it to any model, local or remote.');
    } else if (dest === 'pending') {
      line('Destination', 'Decision pending');
      if (d.tier) line('Local candidate', String(d.tier), true);
      if (d.reason) line('Reason', String(d.reason));
      chainList('Candidate models, in fallback order');
      note('Pending is a candidate, not an approval. On a real request the decision model checks whether this work fits the local candidate; the preview does not call it. A confident no ends voting. An inconclusive or failed verdict passes to the next eligible decision model within one shared deadline. If every model is exhausted, the request goes to the native provider, unless it is private.', 'pv-note--auto');
    } else if (dest) {
      // A destination value this page does not know yet: show it as reported.
      line('Destination', dest, true);
      if (d.tier) line('Route', String(d.tier), true);
      if (d.reason) line('Reason', String(d.reason));
      chainList('Models reported by the gateway, in order');
    } else {
      // Legacy response shape: tier/stage, no destination field.
      if (d.tier) line('Route', String(d.tier), true);
      if (d.stage) line('Stage', String(d.stage), true);
      if (d.reason) line('Reason', String(d.reason));
      if (d.private) note('Private routing: only local backends are eligible. The reason above says what made this request private.');
      if (chain) {
        chainList('Eligible backends, in order');
      } else if (d.stage === 'B') {
        note(isProviderFirst()
          ? 'No rule nominated a local candidate, so a real request stays with its harness\'s native model and provider. This preview invokes no model.'
          : 'Automatic classification required: no rule picked a route, so the classifier chooses the tier when a real request runs. This preview does not invoke it.', 'pv-note--auto');
      } else {
        note('No eligible backends for this route.');
      }
    }
    box.append(card);
    state.lastPreview = { version, card };
    markPreviewStale();
  }

  async function runPreview(e) {
    e.preventDefault();
    if (state.saving || state.restoring) return;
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
    const scope = state.scope;
    const gen = ++state.previewGen;
    const version = state.draftVersion;
    const btn = $('pv-run');
    btn.disabled = true;
    btn.textContent = 'Previewing…';
    try {
      // The working directory is never sent: the gateway previews against the
      // canonical workspace it was launched in.
      const r = await authedFetch('/api/routing/preview?scope=' + encodeURIComponent(scope), {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          ...configPayload(),
          prompt,
          harness: $('pv-harness').value.trim(),
        }),
      });
      if (gen !== state.previewGen) return; // a newer preview or a scope switch owns the panel
      if (!r || r.status === 401) { showAuth(); return; }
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
      if (gen === state.previewGen) resetPreviewButton();
    }
  }

  // ---------- decision settings: gateway-wide, edited in place ----------
  // One global list of decision models, a confidence threshold and a timeout,
  // independent of the rule scope. Loading and rendering are a GET only; the
  // single PUT runs from Verify & apply. API keys live only in password fields
  // and this closure's memory: never in storage, a URL, the console, a data
  // attribute or a message. They are cleared after apply, discard, any
  // conflict and pagehide. Rule writes and this PUT share one configuration
  // revision, so they never run together, and each refreshes the other's
  // baseline only where no draft would be silently rebased.

  const Decision = (() => {
    const ENDPOINT = '/api/decision-settings';
    const MAX_ROWS = 16;
    const MAX_TIMEOUT = 120000;
    const ID_RE = /^[A-Za-z0-9][A-Za-z0-9._/@:-]{0,255}$/;
    const SUBQ_MODEL = 'subq-snap-1.3';
    const TEV1_4B = 'tev1:4b';
    const NAME_RULE = 'Start with a letter or digit and use only letters, digits and . _ / @ : -';
    const KINDS = ['saved', 'local', 'subq', 'systemone'];
    const KIND_LABELS = {
      saved: 'Saved model',
      local: 'Local Ollama (Tev1)',
      subq: 'SubQ Snap',
      systemone: 'System One-compatible endpoint',
    };
    const CONFLICT_409 = 'The saved settings changed in another session or with a rule save, so nothing was applied. Your draft is kept and any API keys were cleared. Rebase the draft on the latest settings, or discard it.';
    const STALE = 'The saved settings changed elsewhere after this draft began. Your draft is kept and any API keys were cleared. Rebase it on the latest settings, or discard it.';

    // Verification failures (422) are worded by the gateway from a fixed set
    // with no address, model or key in them; these and only these are shown
    // verbatim.
    const SAFE_422 = new Set([
      'Verification timed out. Check the endpoint or increase the decision timeout.',
      'Verification could not authenticate. Check the API key for the selected service.',
      'Local verification failed. Check the Ollama address and that the installed model supports decisions.',
      'The model did not confidently approve and decline the two verification tasks. Check the model and confidence threshold.',
      'Verification failed. Check that the selected model and endpoint are available and support the configured decision protocol.',
    ]);

    // Validation failures (400) may wrap other gateway text. Only these fixed
    // fragments are recognized, each answered in local wording; anything else
    // gets a generic message, so no submitted value is ever echoed.
    const SAFE_400 = [
      ['choose 1–16 models', 'Choose 1 to 16 models, a confidence from 0 to 1 and a timeout from 1 to 120000 ms.'],
      ['invalid configuration model ID', 'A model name is not valid. ' + NAME_RULE + '.'],
      ['select a saved model by configuration ID only', 'Pick saved models from the list only.'],
      ['the SubQ preset uses its fixed', 'SubQ Snap uses its fixed endpoint and model.'],
      ['select an installed Ollama decision model', 'Enter a valid Ollama model tag, such as tev1:4b.'],
      ['select a System One model ID', 'Enter a valid model ID for the System One endpoint.'],
      ['the base URL must use HTTPS', 'Addresses must use HTTPS, or HTTP on a loopback IP, with no credentials, query or fragment.'],
      ['local Ollama requires a loopback IP', 'Local Ollama needs a loopback IP address, such as http://127.0.0.1:11434.'],
      ['enter a valid bearer key', 'An API key is not a valid bearer key. Re-enter it.'],
    ];

    const ds = {
      mode: 'loading', // 'loading' | 'edit' | 'readonly' (older gateway) | 'error'
      base: null,      // the last settings snapshot the server confirmed
      rows: [],        // draft: [{uid, kind, id, model, url}], in fallback order
      confidence: '',  // draft field text, exactly as typed
      timeout: '',
      margin: '',
      keys: new Map(), // row uid -> API key typed in this tab; memory only
      conflict: false, // the saved settings moved under this draft: rebase or discard first
      phase: '',       // '' | 'verifying' | 'syncing' | 'refreshing'
      validated: false,
      addKind: '',
      loadGen: 0,      // in-flight GET marker; older responses are dropped
      uid: 0,
    };

    // ----- snapshot -----

    function normalize(d) {
      if (!d || typeof d !== 'object' || typeof d.revision !== 'string' || !Array.isArray(d.decision_models)) return null;
      if (d.routing_mode !== 'provider_first' && d.routing_mode !== 'tier_first') return null;
      const num = (v, ok) => (typeof v === 'number' && isFinite(v) && ok(v) ? v : null);
      return {
        revision: d.revision,
        routingMode: d.routing_mode,
        decisionModels: d.decision_models.filter((m) => typeof m === 'string' && m),
        availableModels: Array.isArray(d.available_models)
          ? d.available_models.filter((m) => m && typeof m.id === 'string' && m.id).map((m) => ({
            id: m.id,
            model: typeof m.model === 'string' ? m.model : '',
            provider: typeof m.provider === 'string' ? m.provider : '',
          }))
          : [],
        minConfidence: num(d.min_confidence, (v) => v >= 0 && v <= 1),
        decisionTimeoutMs: num(d.decision_timeout_ms, (v) => v >= 1 && Number.isInteger(v)),
        // A gateway that predates the margin omits it: the field stays
        // hidden and the PUT leaves it out.
        hasMargin: typeof d.work_type_margin === 'number',
        workTypeMargin: num(d.work_type_margin, (v) => v >= 0 && v <= 1),
        setupVerified: d.setup_verified === true,
        hasDecisionModels: true,
      };
    }

    // The settings a draft edits. Equal values mean only the revision or
    // server metadata moved, so a draft may follow without hiding a change.
    function sameSettings(a, b) {
      return a.routingMode === b.routingMode
        && JSON.stringify(a.decisionModels) === JSON.stringify(b.decisionModels)
        && a.minConfidence === b.minConfidence
        && a.decisionTimeoutMs === b.decisionTimeoutMs
        && a.hasMargin === b.hasMargin
        && a.workTypeMargin === b.workTypeMargin;
    }

    async function fetchSettings() {
      let r;
      try { r = await authedFetch(ENDPOINT); } catch { return { network: true }; }
      if (!r || r.status === 401) return { auth: true };
      // A gateway that predates this endpoint answers 404 (or 405/501).
      if (r.status === 404 || r.status === 405 || r.status === 501) return { unsupported: true };
      if (!r.ok) return { status: r.status };
      let data;
      try { data = await r.json(); } catch { return { unsupported: true }; }
      const snap = normalize(data);
      return snap ? { snap } : { unsupported: true };
    }

    // ----- draft -----

    function pf() { return !!ds.base && ds.base.routingMode === 'provider_first'; }

    function stripOllama(tag) { return tag.startsWith('ollama/') ? tag.slice(7) : tag; }

    // The configuration ID the gateway files a row under, mirroring its own
    // defaults; used to keep a model from appearing twice.
    function effectiveId(r) {
      if (r.kind === 'saved') return r.id;
      if (r.kind === 'local') return r.id || 'ollama/' + stripOllama(r.model);
      if (r.kind === 'subq') return 'subq/' + SUBQ_MODEL;
      return r.id || 'systemone/' + r.model;
    }

    function savedRow(id) { return { uid: ++ds.uid, kind: 'saved', id, model: '', url: '' }; }

    function availableById() { return new Map(ds.base.availableModels.map((m) => [m.id, m])); }

    function savedLeft() {
      const taken = new Set(ds.rows.map(effectiveId));
      return ds.base.availableModels.filter((m) => !taken.has(m.id));
    }

    function numDiffers(text, n) {
      const t = String(text).trim();
      if (n == null) return t !== '';
      return t === '' || Number(t) !== n;
    }

    function settingsDirty() {
      if (ds.mode !== 'edit' || !ds.base) return false;
      const active = ds.base.decisionModels;
      if (ds.rows.length !== active.length) return true;
      if (ds.rows.some((r, i) => r.kind !== 'saved' || r.id !== active[i])) return true;
      return numDiffers(ds.confidence, ds.base.minConfidence) || numDiffers(ds.timeout, ds.base.decisionTimeoutMs)
        || (ds.base.hasMargin && numDiffers(ds.margin, ds.base.workTypeMargin));
    }

    function clearKeys() {
      ds.keys.clear();
      for (const input of $('ds-list').querySelectorAll('input[data-ds-key]')) input.value = '';
    }

    function payloadRows() {
      return ds.rows.map((r) => {
        if (r.kind === 'saved') return { provider: 'saved', id: r.id };
        const key = (ds.keys.get(r.uid) || '').trim();
        let o;
        if (r.kind === 'local') {
          o = { provider: 'local', model: r.model };
          if (r.id) o.id = r.id;
          if (r.url) o.url = r.url;
          return o;
        }
        if (r.kind === 'subq') o = { provider: 'subq' };
        else {
          o = { provider: 'systemone', model: r.model, url: r.url };
          if (r.id) o.id = r.id;
        }
        if (key) o.api_key = key;
        return o;
      });
    }

    function urlOk(s, local) {
      if (/[?#\s]/.test(s)) return false;
      let u;
      try { u = new URL(s); } catch { return false; }
      if (u.username || u.password || !u.hostname) return false;
      const loopback = /^127(\.\d{1,3}){3}$/.test(u.hostname) || u.hostname === '[::1]';
      if (local) {
        return (u.protocol === 'http:' || u.protocol === 'https:') && loopback;
      }
      return u.protocol === 'https:' || (u.protocol === 'http:' && loopback);
    }

    // ----- messages -----

    function clearMsgs() {
      $('ds-notice').hidden = true;
      $('ds-error').hidden = true;
    }

    function showDsNotice(msg, focus) {
      $('ds-error').hidden = true;
      const n = $('ds-notice');
      n.textContent = msg;
      n.hidden = false;
      if (focus) n.focus();
    }

    function showDsError(msg, opts) {
      $('ds-notice').hidden = true;
      $('ds-error-msg').textContent = msg;
      $('ds-rebase').hidden = !(opts && opts.rebase);
      $('ds-reload').hidden = !(opts && opts.reload);
      $('ds-retry').hidden = !(opts && opts.retry);
      $('ds-error').hidden = false;
    }

    function announce(msg) {
      const live = $('ds-live');
      live.textContent = '';
      setTimeout(() => { live.textContent = msg; }, 50);
    }

    function setPhase(p) {
      ds.phase = p;
      updateBar();
      updateSavebar();
      updateScopeUI();
    }

    // ----- metadata: the active settings, read-only -----

    function renderMeta() {
      const edit = ds.mode === 'edit' && !!ds.base;
      const s = edit ? ds.base : state.snap;
      const grid = $('meta-grid');
      if (!s) {
        grid.hidden = true;
        $('meta-mode-note').textContent = '';
        return;
      }
      grid.hidden = false;
      const c = MODE_COPY[s.routingMode === 'provider_first' ? 'provider_first' : 'tier_first'];
      $('meta-mode').textContent = c.modeLabel;
      $('meta-mode-note').textContent = c.modeNote;
      const models = $('meta-models');
      models.textContent = '';
      if (s.decisionModels.length) {
        const ol = el('ol', { class: 'meta-models' });
        s.decisionModels.forEach((m, i) => ol.append(el('li', null,
          el('span', { class: 'meta-role', text: i === 0 ? 'primary' : 'fallback ' + i }),
          el('span', { class: 'measured', text: m }),
        )));
        models.append(ol);
      } else {
        models.textContent = 'None selected';
      }
      const cmd = (t) => el('span', { class: 'measured', text: t });
      const setupItem = $('meta-setup-item');
      const setup = $('meta-setup');
      setup.textContent = '';
      if (s.setupVerified === true) {
        setup.textContent = 'Verified';
        setupItem.hidden = false;
      } else if (edit || s.setupVerified === false || (s.hasDecisionModels && !s.decisionModels.length)) {
        setup.append('Not verified');
        const hint = el('p', { class: 'hint' });
        if (edit && s.decisionModels.length) {
          hint.append('Verify & apply below checks it. Or run ', cmd('harness-router setup --current'), '.');
        } else if (edit) {
          hint.append('Choose a model below, then Verify & apply. Or run ', cmd('harness-router setup'), '.');
        } else if (s.decisionModels.length) {
          hint.append('Run ', cmd('harness-router setup --current'), ' to verify the current choice, or ', cmd('harness-router setup'), ' to choose again.');
        } else {
          hint.append('Run ', cmd('harness-router setup'), ' to choose and verify a local model or SubQ.');
        }
        setup.append(hint);
        setupItem.hidden = false;
      } else {
        // Legacy snapshot without setup_verified: unknown is not a failure.
        setupItem.hidden = true;
      }
      $('meta-confidence').textContent = s.minConfidence == null ? '—' : String(s.minConfidence);
      $('meta-timeout').textContent = s.decisionTimeoutMs == null ? '—' : s.decisionTimeoutMs + ' ms';
      $('meta-margin-item').hidden = !s.hasMargin;
      $('meta-margin').textContent = s.workTypeMargin == null ? '—' : String(s.workTypeMargin);
    }

    // ----- rendering: the draft -----

    function rowDesc(r, avail) {
      if (r.kind === 'saved') {
        const m = avail.get(r.id);
        if (!m) return 'Saved model, not listed by the gateway';
        return 'Saved model' + (m.model && m.model !== r.id ? ', ' + m.model : '') + (m.provider ? ', ' + m.provider : '');
      }
      if (r.kind === 'local') return 'Local Ollama, ' + (r.url || 'default address') + (r.id ? ', tag ' + r.model : '');
      if (r.kind === 'subq') return 'SubQ Snap on SubQ’s hosted endpoint';
      return 'System One endpoint, model ' + r.model + ', ' + r.url;
    }

    function rowNode(r, i, n, avail) {
      const name = effectiveId(r);
      const role = i === 0 ? 'primary' : 'fallback ' + i;
      const uid = String(r.uid);
      const errId = 'ds-err-' + uid;
      const main = el('div', { class: 'ds-row-main' },
        el('p', { class: 'ds-row-name measured', text: name }),
        el('p', { class: 'ds-row-meta', text: rowDesc(r, avail) }),
      );
      if (r.kind === 'subq' || r.kind === 'systemone') {
        const kid = 'ds-key-' + uid;
        const input = el('input', {
          id: kid, type: 'password', autocomplete: 'new-password', spellcheck: false, autocapitalize: 'off',
          'aria-describedby': kid + '-hint', dataset: { dsKey: uid },
        });
        // Set as a property, never an attribute, so the key is not serialized into markup.
        input.value = ds.keys.get(r.uid) || '';
        main.append(el('div', { class: 'field ds-key' },
          el('label', { for: kid }, 'API key', el('span', { class: 'visually-hidden', text: ' for ' + name })),
          input,
          el('p', {
            class: 'hint', id: kid + '-hint',
            text: r.kind === 'subq'
              ? 'Optional. Empty uses the gateway’s saved key or SUBQ_API_KEY.'
              : 'Optional. Empty keeps any key already saved for this endpoint.',
          }),
        ));
      }
      main.append(el('p', { class: 'rule-error', id: errId, hidden: true, dataset: { dsErr: uid } }));
      return el('li', { class: 'ds-row', dataset: { uid } },
        el('span', { class: 'chain-role', text: role }),
        main,
        el('div', { class: 'chain-ctl' },
          el('button', {
            type: 'button', class: 'btn btn--small', text: 'Up', disabled: i === 0,
            'aria-label': 'Move ' + name + ' up from ' + role, dataset: { dsAct: 'up', uid },
          }),
          el('button', {
            type: 'button', class: 'btn btn--small', text: 'Down', disabled: i === n - 1,
            'aria-label': 'Move ' + name + ' down from ' + role, dataset: { dsAct: 'down', uid },
          }),
          el('button', {
            type: 'button', class: 'btn btn--small btn--danger', text: 'Remove',
            'aria-label': 'Remove ' + name, 'aria-describedby': errId, dataset: { dsAct: 'del', uid },
          }),
        ),
      );
    }

    function renderList() {
      const list = $('ds-list');
      list.textContent = '';
      const avail = availableById();
      ds.rows.forEach((r, i) => list.append(rowNode(r, i, ds.rows.length, avail)));
      const empty = ds.rows.length === 0;
      list.hidden = empty;
      $('ds-empty').hidden = !empty;
      $('ds-empty-note').textContent = pf()
        ? 'No decision model selected. Tev1 4B decides locally through Ollama: add it, or pick another kind below. Then Verify & apply.'
        : 'No decision model selected. Add a saved model below, then Verify & apply.';
      $('ds-quick').hidden = !pf();
      if (ds.validated) showValidation(validate());
    }

    function presetValue() {
      const r = document.querySelector('input[name="ds-preset"]:checked');
      return r ? r.value : TEV1_4B;
    }

    function toggleCustom() {
      $('ds-local-tag-field').hidden = presetValue() !== 'custom';
    }

    function renderAdd() {
      const providerFirst = pf();
      const left = savedLeft();
      // Tier-first takes saved IDs only. Provider-first leads with saved
      // models when any are left, otherwise with local Tev1.
      const kinds = [];
      if (!providerFirst || left.length) kinds.push('saved');
      if (providerFirst) kinds.push('local', 'subq', 'systemone');
      if (!kinds.includes(ds.addKind)) ds.addKind = kinds[0];
      const kindSel = $('ds-kind');
      if (kindSel.dataset.kinds !== kinds.join(' ')) {
        kindSel.textContent = '';
        for (const k of kinds) kindSel.append(el('option', { value: k, text: KIND_LABELS[k] }));
        kindSel.dataset.kinds = kinds.join(' ');
      }
      kindSel.value = ds.addKind;
      for (const k of KINDS) $('ds-pane-' + k).hidden = k !== ds.addKind;
      $('ds-tier-note').hidden = providerFirst;

      const savedSel = $('ds-saved');
      const prev = savedSel.value;
      savedSel.textContent = '';
      for (const m of left) {
        const extra = [m.model && m.model !== m.id ? m.model : '', m.provider].filter(Boolean).join(', ');
        savedSel.append(el('option', { value: m.id, text: extra ? m.id + ' (' + extra + ')' : m.id }));
      }
      if (left.some((m) => m.id === prev)) savedSel.value = prev;
      savedSel.disabled = !left.length;
      toggleCustom();

      let note = '';
      if (ds.rows.length >= MAX_ROWS) {
        note = 'The list is full: 16 models at most.';
      } else if (ds.addKind === 'saved' && !left.length) {
        note = ds.base.availableModels.length
          ? 'Every saved model is already in the list.'
          : 'No saved models yet. Add one to the gateway configuration first.';
      } else if (ds.addKind === 'subq' && ds.rows.some((r) => effectiveId(r) === 'subq/' + SUBQ_MODEL)) {
        note = 'SubQ Snap is already in the list.';
      }
      $('ds-add-note').textContent = note;
      $('ds-add-note').hidden = !note;
      $('ds-add-btn').disabled = !!note;
    }

    function updateBar() {
      if (ds.mode !== 'edit' || !ds.base) return;
      const dirty = settingsDirty();
      const ruleBusy = state.saving || state.restoring;
      let text;
      if (ds.phase === 'verifying') text = 'Verifying the selected models with the gateway…';
      else if (ds.phase === 'syncing') text = 'Applied. Refreshing the rule editor’s revision…';
      else if (ds.phase === 'refreshing') text = 'Checking the latest saved settings…';
      else if (ds.conflict) text = 'The saved settings changed elsewhere. Rebase or discard this draft.';
      else if (ruleBusy) text = 'Verify & apply waits until the rule change finishes.';
      else if (dirty) text = 'Unsaved settings changes — the active settings keep running until you Verify & apply';
      else if (!ds.base.setupVerified) text = 'The active selection is not verified yet.';
      else text = 'No unsaved settings changes';
      const st = $('ds-state');
      // A polite live region: rewriting the same text would re-announce it.
      if (st.textContent !== text) st.textContent = text;
      st.classList.toggle('is-dirty', (dirty || ds.conflict) && !ds.phase);
      const verifying = ds.phase === 'verifying';
      // The draft is frozen while the PUT is in flight. No aria-busy here: it
      // would hold back the status line announcing the pending check.
      $('ds-body').disabled = verifying;
      const apply = $('ds-apply');
      // A clean, verified, nonempty selection can be re-checked on request
      // (never automatically); the same PUT runs with the saved values.
      const recheck = !dirty && ds.base.setupVerified && ds.base.decisionModels.length > 0;
      apply.disabled = !!ds.phase || ruleBusy || ds.conflict || (!dirty && ds.base.setupVerified && !recheck);
      apply.textContent = verifying ? 'Verifying…' : (recheck ? 'Verify current settings' : 'Verify & apply');
      $('ds-discard').disabled = !!ds.phase || (!dirty && !ds.conflict);
    }

    function render() {
      $('ds-loading').hidden = ds.mode !== 'loading';
      $('ds-form').hidden = ds.mode !== 'edit';
      $('meta-readonly').hidden = ds.mode !== 'readonly';
      renderMeta();
      if (ds.mode !== 'edit') return;
      renderList();
      renderAdd();
      updateBar();
    }

    function adopt(snap, replaceDraft) {
      ds.base = snap;
      ds.mode = 'edit';
      $('ds-margin-field').hidden = !snap.hasMargin;
      if (replaceDraft) {
        ds.rows = snap.decisionModels.map((id) => savedRow(id));
        ds.confidence = snap.minConfidence == null ? '' : String(snap.minConfidence);
        ds.timeout = snap.decisionTimeoutMs == null ? '' : String(snap.decisionTimeoutMs);
        ds.margin = snap.workTypeMargin == null ? '' : String(snap.workTypeMargin);
        ds.keys.clear();
        ds.validated = false;
        $('ds-confidence').value = ds.confidence;
        $('ds-timeout').value = ds.timeout;
        $('ds-margin').value = ds.margin;
        fieldError('ds-confidence', '');
        fieldError('ds-timeout', '');
        fieldError('ds-margin', '');
        $('ds-list-err').textContent = '';
        $('ds-list-err').hidden = true;
      }
      render();
    }

    // A fresh snapshot while editing: a clean draft follows it; a dirty draft
    // moves to it only when the settings it edits are unchanged; otherwise
    // the draft stays on its old revision and the user rebases or discards.
    function syncTo(fresh) {
      if (!settingsDirty() && !ds.conflict) {
        adopt(fresh, true);
        return;
      }
      if (sameSettings(ds.base, fresh)) {
        ds.conflict = false;
        adopt(fresh, false);
        return;
      }
      ds.conflict = true;
      clearKeys();
      updateBar();
      showDsError(STALE, { rebase: true, reload: true });
    }

    // ----- validation -----

    function validate() {
      const rows = new Map();
      const add = (uid, msg) => {
        if (!rows.has(uid)) rows.set(uid, []);
        rows.get(uid).push(msg);
      };
      const providerFirst = pf();
      const avail = availableById();
      const active = new Set(ds.base.decisionModels);
      const seen = new Set();
      for (const r of ds.rows) {
        if (!providerFirst && r.kind !== 'saved') add(r.uid, 'Tier-first routing accepts saved models only. Remove this row.');
        if (r.kind === 'saved' && !avail.has(r.id) && !active.has(r.id)) add(r.uid, 'This saved model is no longer available. Remove it.');
        const id = effectiveId(r);
        if (seen.has(id)) add(r.uid, 'This model is already higher in the list. Remove one.');
        seen.add(id);
      }
      let list = '';
      if (!ds.rows.length) list = 'Add at least one decision model.';
      else if (ds.rows.length > MAX_ROWS) list = 'Keep the list to 16 models or fewer.';
      const c = ds.confidence.trim();
      const cn = Number(c);
      const confidence = c === '' || !isFinite(cn) || cn < 0 || cn > 1 ? 'Enter a number from 0 to 1.' : '';
      const t = ds.timeout.trim();
      const tn = Number(t);
      const timeout = !/^\d+$/.test(t) || tn < 1 || tn > MAX_TIMEOUT ? 'Enter whole milliseconds from 1 to 120000.' : '';
      let margin = '';
      if (ds.base.hasMargin) {
        const m = ds.margin.trim();
        const mn = Number(m);
        margin = m === '' || !isFinite(mn) || mn < 0 || mn > 1 ? 'Enter a number from 0 to 1.' : '';
      }
      return { rows, list, confidence, timeout, margin, ok: !rows.size && !list && !confidence && !timeout && !margin };
    }

    function fieldError(id, msg) {
      const input = $(id);
      const err = $(id + '-err');
      if (msg) input.setAttribute('aria-invalid', 'true');
      else input.removeAttribute('aria-invalid');
      err.textContent = msg;
      err.hidden = !msg;
    }

    function showValidation(v) {
      for (const li of $('ds-list').children) {
        const msgs = v.rows.get(Number(li.dataset.uid));
        const err = li.querySelector('[data-ds-err]');
        err.textContent = msgs ? msgs.join(' ') : '';
        err.hidden = !msgs;
      }
      const le = $('ds-list-err');
      le.textContent = v.list;
      le.hidden = !v.list;
      fieldError('ds-confidence', v.confidence);
      fieldError('ds-timeout', v.timeout);
      fieldError('ds-margin', v.margin || '');
    }

    function focusFirstInvalid(v) {
      if (v.list) { refocus(ds.rows.length || !pf() ? ['#ds-kind'] : ['#ds-quick']); return; }
      const bad = ds.rows.find((r) => v.rows.has(r.uid));
      if (bad) { refocus(['[data-ds-act="del"][data-uid="' + bad.uid + '"]']); return; }
      if (v.confidence) { $('ds-confidence').focus(); return; }
      if (v.timeout) { $('ds-timeout').focus(); return; }
      if (v.margin) $('ds-margin').focus();
    }

    function changed() {
      if (ds.validated) showValidation(validate());
      updateBar();
    }

    // ----- draft edits -----

    const ADD_INPUTS = ['ds-local-tag', 'ds-local-url', 'ds-local-id', 'ds-so-id', 'ds-so-model', 'ds-so-url'];

    function clearAddErr() {
      for (const id of ADD_INPUTS) $(id).removeAttribute('aria-invalid');
      $('ds-add-err').textContent = '';
      $('ds-add-err').hidden = true;
    }

    function pushRow(row) {
      row.uid = ++ds.uid;
      ds.rows.push(row);
      renderList();
      renderAdd();
      changed();
      const i = ds.rows.length - 1;
      announce('Added ' + effectiveId(row) + ' as ' + (i === 0 ? 'primary' : 'fallback ' + i) + '.');
      return row;
    }

    function addRow() {
      if (ds.mode !== 'edit' || ds.phase === 'verifying') return;
      clearAddErr();
      const fail = (msg, fieldId) => {
        $('ds-add-err').textContent = msg;
        $('ds-add-err').hidden = false;
        if (fieldId) {
          $(fieldId).setAttribute('aria-invalid', 'true');
          $(fieldId).focus();
        }
      };
      if (ds.rows.length >= MAX_ROWS) return fail('The list holds 16 models at most.');
      const kind = ds.addKind;
      let row;
      if (kind === 'saved') {
        const id = $('ds-saved').value;
        if (!id) return fail('Every saved model is already in the list.');
        row = { kind, id, model: '', url: '' };
      } else if (kind === 'local') {
        const preset = presetValue();
        const tag = preset === 'custom' ? $('ds-local-tag').value.trim() : preset;
        if (!tag) return fail('Enter an Ollama model tag, such as tev1:4b.', 'ds-local-tag');
        if (!ID_RE.test(stripOllama(tag))) return fail('That is not a valid model tag. ' + NAME_RULE + '.', 'ds-local-tag');
        const url = $('ds-local-url').value.trim();
        if (url && !urlOk(url, true)) return fail('Use a loopback IP address such as http://127.0.0.1:11434, with no credentials, query or fragment.', 'ds-local-url');
        const id = $('ds-local-id').value.trim();
        if (id && !ID_RE.test(id)) return fail('That name is not valid. ' + NAME_RULE + '.', 'ds-local-id');
        row = { kind, id, model: tag, url };
      } else if (kind === 'subq') {
        row = { kind, id: '', model: SUBQ_MODEL, url: '' };
      } else {
        const id = $('ds-so-id').value.trim();
        const model = $('ds-so-model').value.trim();
        const url = $('ds-so-url').value.trim();
        if (id && !ID_RE.test(id)) return fail('That name is not valid. ' + NAME_RULE + '.', 'ds-so-id');
        if (!model) return fail('Enter the model ID the endpoint serves.', 'ds-so-model');
        if (!ID_RE.test(model)) return fail('That model ID is not valid. ' + NAME_RULE + '.', 'ds-so-model');
        if (!url) return fail('Enter the endpoint’s base URL.', 'ds-so-url');
        if (!urlOk(url, false)) return fail('Use an https:// address, or http:// on 127.x.x.x or [::1], with no credentials, query or fragment.', 'ds-so-url');
        row = { kind: 'systemone', id, model, url };
      }
      if (ds.rows.some((r) => effectiveId(r) === effectiveId(row))) return fail('That model is already in the list.');
      const added = pushRow(row);
      if (kind === 'local') for (const id of ['ds-local-tag', 'ds-local-url', 'ds-local-id']) $(id).value = '';
      if (kind === 'systemone') for (const id of ['ds-so-id', 'ds-so-model', 'ds-so-url']) $(id).value = '';
      // A row that takes a key gets focus there; otherwise stay ready to add another.
      refocus(['#ds-key-' + added.uid, '#ds-add-btn', '#ds-apply']);
    }

    function quickAdd() {
      if (ds.mode !== 'edit' || ds.phase === 'verifying' || ds.rows.length) return;
      pushRow({ kind: 'local', id: '', model: TEV1_4B, url: '' });
      $('ds-apply').focus();
    }

    function onListClick(e) {
      const btn = e.target.closest('button[data-ds-act]');
      if (!btn || ds.phase === 'verifying') return;
      const uid = Number(btn.dataset.uid);
      const i = ds.rows.findIndex((r) => r.uid === uid);
      if (i < 0) return;
      const act = btn.dataset.dsAct;
      const name = effectiveId(ds.rows[i]);
      if (act === 'up' || act === 'down') {
        const delta = act === 'up' ? -1 : 1;
        if (!moveInArray(ds.rows, i, delta)) return;
        renderList();
        changed();
        refocus([
          '[data-ds-act="' + act + '"][data-uid="' + uid + '"]',
          '[data-ds-act="' + (act === 'up' ? 'down' : 'up') + '"][data-uid="' + uid + '"]',
        ]);
        const j = i + delta;
        announce(name + ' moved to ' + (j === 0 ? 'primary' : 'fallback ' + j) + '.');
      } else if (act === 'del') {
        ds.rows.splice(i, 1);
        ds.keys.delete(uid);
        renderList();
        renderAdd();
        changed();
        const next = ds.rows[Math.min(i, ds.rows.length - 1)];
        if (next) refocus(['[data-ds-act="del"][data-uid="' + next.uid + '"]']);
        else refocus(pf() ? ['#ds-quick'] : ['#ds-kind']);
        announce('Removed ' + name + '.');
      }
    }

    function onListInput(e) {
      const t = e.target;
      if (!t.dataset || t.dataset.dsKey == null) return;
      const uid = Number(t.dataset.dsKey);
      if (t.value) ds.keys.set(uid, t.value);
      else ds.keys.delete(uid);
      changed();
    }

    // ----- server round trips -----

    async function load() {
      if (ds.phase) return;
      $('meta-box').hidden = false;
      const gen = ++ds.loadGen;
      const res = await fetchSettings();
      if (gen !== ds.loadGen) return;
      if (res.auth) { showAuth(); return; }
      if (res.snap) {
        if (ds.mode === 'edit') {
          syncTo(res.snap);
        } else {
          $('ds-error').hidden = true;
          adopt(res.snap, true);
        }
        return;
      }
      // A working editor keeps its baseline; a later apply reports any conflict.
      if (ds.mode === 'edit') return;
      if (res.unsupported) {
        // Older gateway: show the policy from the rules snapshot, read-only,
        // without blocking the rule editor.
        ds.mode = 'readonly';
        $('ds-error').hidden = true;
        render();
        return;
      }
      ds.mode = 'error';
      render();
      showDsError(res.network
        ? 'Could not reach the gateway for the decision settings. Rules still work; retry when the gateway is back.'
        : 'Could not load the decision settings (status ' + res.status + '). Rules still work; retry when the gateway is ready.', { retry: true });
    }

    async function refetchInto(onSnap) {
      setPhase('refreshing');
      const gen = ++ds.loadGen;
      const res = await fetchSettings();
      setPhase('');
      if (gen !== ds.loadGen) return;
      if (res.auth) { showAuth(); return; }
      if (!res.snap) {
        showDsError('Could not load the latest decision settings. Your draft is kept; try again.', { rebase: ds.conflict, reload: true });
        return;
      }
      onSnap(res.snap);
    }

    function rebase() {
      if (ds.phase || ds.mode !== 'edit') return;
      refetchInto((snap) => {
        ds.conflict = false;
        ds.validated = true; // flag rows the latest settings no longer allow
        adopt(snap, false);
        showDsNotice('Draft rebased on the latest settings. Review it, re-enter any API keys, then Verify & apply.', true);
      });
    }

    function reloadLatest() {
      if (ds.phase || ds.mode !== 'edit') return;
      clearKeys();
      refetchInto((snap) => {
        ds.conflict = false;
        adopt(snap, true);
        showDsNotice('Loaded the latest decision settings; the settings draft was discarded.', true);
      });
    }

    function confirmDiscard() {
      if (ds.phase || (!settingsDirty() && !ds.conflict)) return;
      openConfirm({
        title: 'Discard settings changes?',
        body: 'The decision settings draft and any API keys typed here are cleared. The active settings stay as they are.',
        acceptLabel: 'Discard changes',
        cancelLabel: 'Keep editing',
        onAccept: () => {
          if (ds.phase) return;
          if (ds.conflict) { reloadLatest(); return; }
          adopt(ds.base, true);
          showDsNotice('Settings draft discarded; the form shows the active settings.');
          refocus(['#ds-apply', '#ds-kind']);
        },
      });
    }

    async function gatewayError(r) {
      try {
        const j = await r.json();
        return j && typeof j.error === 'string' ? j.error : '';
      } catch {
        return '';
      }
    }

    async function failureMessage(r) {
      const kept = ' The active settings are unchanged and your draft is kept.';
      if (r.status === 422) {
        const m = await gatewayError(r);
        return (SAFE_422.has(m) ? m : 'Verification failed. Check that each model is reachable and supports decisions.') + kept;
      }
      if (r.status === 400) {
        const m = await gatewayError(r);
        const hit = SAFE_400.find(([frag]) => m.includes(frag));
        return (hit ? hit[1] : 'The gateway refused these settings. Check each model’s name, tag and address, then try again.') + kept;
      }
      if (r.status === 403) return 'The gateway refused this page’s origin. Reopen the editor with harness-router ui.' + kept;
      if (r.status === 413) return 'The request is too large. Shorten the names, addresses or keys.' + kept;
      return 'Applying failed (status ' + r.status + '). Retry when the gateway is ready.' + kept;
    }

    // After the settings moved, refresh the rules baseline for the active
    // scope. loadConfig keeps a dirty rule draft, advancing its baseline only
    // when the saved rules and tiers are unchanged, and reports a conflict
    // otherwise. A load already in flight (a scope switch) finishes first.
    async function refreshRules() {
      if (state.loadPromise) await state.loadPromise;
      await loadConfig({ quiet: true });
    }

    async function apply() {
      if (ds.mode !== 'edit' || ds.phase || state.saving || state.restoring) return;
      clearMsgs();
      if (ds.conflict) { showDsError(STALE, { rebase: true, reload: true }); return; }
      const v = validate();
      ds.validated = true;
      showValidation(v);
      if (!v.ok) {
        showDsError('Fix the highlighted settings, then Verify & apply.');
        focusFirstInvalid(v);
        return;
      }
      ds.validated = false;
      ++ds.loadGen; // drop any settings GET still in flight
      setPhase('verifying');
      let r = null;
      try {
        r = await authedFetch(ENDPOINT, {
          method: 'PUT',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify(Object.assign({
            revision: ds.base.revision,
            decision_models: payloadRows(),
            min_confidence: Number(ds.confidence.trim()),
            decision_timeout_ms: Number(ds.timeout.trim()),
          }, ds.base.hasMargin ? { work_type_margin: Number(ds.margin.trim()) } : {})),
        });
      } catch {
        setPhase('');
        showDsError('Could not reach the gateway. Nothing was applied and your draft is kept.');
        return;
      }
      if (!r || r.status === 401) {
        setPhase('');
        showDsError('The session ended before anything was applied. Your draft is kept; reconnect, then Verify & apply again.');
        showAuth();
        return;
      }
      if (r.status === 409) {
        setPhase('');
        clearKeys();
        ds.conflict = true;
        updateBar();
        showDsError(CONFLICT_409, { rebase: true, reload: true });
        return;
      }
      if (!r.ok) {
        const msg = await failureMessage(r);
        setPhase('');
        showDsError(msg);
        return;
      }
      let snap = null;
      try { snap = normalize(await r.json()); } catch { snap = null; }
      if (!snap) {
        // Whatever happened, this reply cannot prove it; never claim success.
        setPhase('');
        clearKeys();
        showDsError('The gateway answered, but its reply could not be read. Load the latest settings to see what is active.', { reload: true });
        return;
      }
      ds.conflict = false;
      adopt(snap, true); // the applied draft becomes the baseline; keys are cleared with it
      if (snap.setupVerified) {
        showDsNotice('Verified and applied. New requests use these decision settings.', true);
      } else {
        showDsError('Saved, but the gateway reports the selection as not verified. Check the models, then Verify & apply again.');
      }
      setPhase('syncing');
      await refreshRules();
      setPhase('');
      wtRefresh();
    }

    // A rule save or restore moved the shared revision. A clean settings
    // draft follows; a dirty one advances only if the settings it edits are
    // unchanged, otherwise it waits for an explicit rebase or discard.
    async function afterRuleWrite() {
      if (ds.mode === 'error') { load(); return; }
      if (ds.mode !== 'edit' || ds.phase) return;
      setPhase('refreshing');
      const gen = ++ds.loadGen;
      const res = await fetchSettings();
      setPhase('');
      if (gen !== ds.loadGen) return;
      if (res.auth) { showAuth(); return; }
      if (!res.snap) {
        if (settingsDirty()) showDsError('Rules were saved, but the settings revision could not be refreshed. If Verify & apply reports a conflict, rebase the draft.');
        return;
      }
      syncTo(res.snap);
    }

    function bind() {
      $('ds-form').addEventListener('submit', (e) => e.preventDefault());
      $('ds-apply').addEventListener('click', apply);
      $('ds-discard').addEventListener('click', confirmDiscard);
      $('ds-quick').addEventListener('click', quickAdd);
      $('ds-add-btn').addEventListener('click', addRow);
      // Enter in the add area adds the row; it never submits the settings.
      $('ds-add').addEventListener('keydown', (e) => {
        if (e.key === 'Enter' && e.target.tagName === 'INPUT') {
          e.preventDefault();
          addRow();
        }
      });
      $('ds-kind').addEventListener('change', (e) => {
        ds.addKind = e.target.value;
        clearAddErr();
        renderAdd();
      });
      for (const radio of document.querySelectorAll('input[name="ds-preset"]')) {
        radio.addEventListener('change', () => {
          clearAddErr();
          toggleCustom();
          if (presetValue() === 'custom') $('ds-local-tag').focus();
        });
      }
      $('ds-list').addEventListener('click', onListClick);
      $('ds-list').addEventListener('input', onListInput);
      $('ds-confidence').addEventListener('input', (e) => { ds.confidence = e.target.value; changed(); });
      $('ds-timeout').addEventListener('input', (e) => { ds.timeout = e.target.value; changed(); });
      $('ds-margin').addEventListener('input', (e) => { ds.margin = e.target.value; changed(); });
      $('ds-rebase').addEventListener('click', rebase);
      $('ds-reload').addEventListener('click', reloadLatest);
      $('ds-retry').addEventListener('click', () => { clearMsgs(); load(); });
      $('ds-error-dismiss').addEventListener('click', () => { $('ds-error').hidden = true; });
    }

    return {
      bind,
      load,
      afterRuleWrite,
      renderMeta,
      sync: updateBar,
      busy: () => !!ds.phase,
      hasUnsaved: () => settingsDirty() || !!ds.phase,
      clearKeys,
    };
  })();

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
    $('auth-retry').addEventListener('click', async () => {
      hideAuth();
      await exchangeTicket();
      if (!getView()) { showAuth(); return; }
      loadConfig();
      Decision.load(); // keeps a settings draft; adopts only where safe
      jobsStart();
      wtLoad();
    });
    $('scope-global').addEventListener('change', onScopeChange);
    $('scope-workspace').addEventListener('change', onScopeChange);
    $('restore-global').addEventListener('click', confirmRestoreGlobal);
    $('confirm-accept').addEventListener('click', () => $('confirm').close('accept'));
    $('confirm-cancel').addEventListener('click', () => $('confirm').close());
    $('confirm').addEventListener('close', onConfirmClose);
    $('preview-form').addEventListener('submit', runPreview);
    const policy = document.querySelector('.policy');
    policy.addEventListener('click', onPolicyClick);
    policy.addEventListener('input', onPolicyInput);
    $('tiers').addEventListener('change', onTierChange);
    Decision.bind();
    window.addEventListener('beforeunload', (e) => {
      if (isDirty() || Decision.hasUnsaved() || wtDirty() || wtBusy()) {
        e.preventDefault();
        e.returnValue = '';
      }
    });
    // The dev hot-reload client asks before reloading; hold the reload while
    // unsaved edits (rules, work types or decision settings) or an in-flight
    // write would be lost. Manual navigation still goes through the
    // beforeunload prompt.
    window.addEventListener('harness-router:before-dev-reload', (e) => {
      if (isDirty() || Decision.hasUnsaved() || state.saving || state.restoring || wtDirty() || wtBusy()) e.preventDefault();
    });
    // The work-types module advertises its catalog; IDs become rule targets.
    window.addEventListener('harness-router:work-types-catalog', onWorkTypesCatalog);
    // A work-type save moved the shared revision. Both legacy loads keep any
    // draft and rebase it only where nothing it edits changed.
    window.addEventListener('harness-router:work-types-saved', async () => {
      if (!getView()) return;
      if (state.loadPromise) await state.loadPromise; // a scope switch finishes first
      // A rule write in flight adopts its own reply; a load now would drop it.
      if (!state.saving && !state.restoring && state.snap) loadConfig({ quiet: true });
      Decision.load();
    });
    // Typed API keys never outlive the page, including in the back/forward cache.
    window.addEventListener('pagehide', () => Decision.clearKeys());
  }

  async function boot() {
    bind();
    await exchangeTicket();
    // No valid per-tab view — whether the tab opened without a ticket, the
    // exchange was rejected, or storage is unavailable — shows the sign-in
    // shell instead of spinning on a load that can only fail.
    if (!getView()) { showAuth(); return; }
    // Independent reads: a failure in any never blocks the others.
    loadConfig();
    Decision.load();
    jobsStart();
    wtLoad();
  }

  boot();
})();
