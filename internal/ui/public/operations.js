'use strict';
// Managed sessions, runs on several targets, and harness onboarding for the
// workspace console (index.html only). Every request goes through
// window.RouterOps.post (router-ops.js), which binds it to the signed workspace; no
// request body carries a cwd. Nodes are built with createElement/textContent:
// nothing the gateway returns is parsed as HTML or used as a URL.
//
// Contracts (internal/sessions/types.go, internal/harnesses):
//   session start {target, mode, key, install_if_missing?, sign_in?} -> {session}
//     (start never carries a prompt; the first prompt is a separate send)
//   session claim {id} -> {controller}; send {id, prompt, key, controller} -> {turn}
//   session events {id, after, wait_ms, limit} -> {events, next, gap, done}
//   session diff {id} -> {diff, truncated}   (id: a session or a child turn)
//   fanout run {targets, prompt, mode, key, install_if_missing?, sign_in?} -> {group}
//   fanout events / results {id} -> labeled events / {group: {id, status, children}}
//   harness list -> {harnesses: [Info]}; doctor {target} -> Info
//   harness install|login|ensure {target} -> Operation; operation|cancel {id} -> Operation
(() => {
  const Ops = window.RouterOps;
  if (!Ops || typeof Ops.post !== 'function') return;

  // ---------- helpers ----------

  function el(tag, cls, text) {
    const n = document.createElement(tag);
    if (cls) n.className = cls;
    if (text != null) n.textContent = text;
    return n;
  }

  function btn(text, cls) {
    const b = el('button', 'btn btn--small' + (cls ? ' ' + cls : ''), text);
    b.type = 'button';
    return b;
  }

  function str(v) {
    return typeof v === 'string' ? v : typeof v === 'number' && isFinite(v) ? String(v) : '';
  }

  function validId(id) {
    return typeof id === 'string' && id.length > 0 && id.length <= 128 && /^[A-Za-z0-9_.:-]+$/.test(id);
  }

  function validToken(t) {
    return typeof t === 'string' && /^[A-Za-z0-9_.:-]{1,128}$/.test(t);
  }

  function fmtWhen(v) {
    const d = new Date(str(v));
    if (isNaN(d)) return '';
    return d.toLocaleString('en-GB', { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false });
  }

  function fmtClock(v) {
    const d = new Date(str(v));
    return isNaN(d) ? '' : d.toLocaleTimeString('en-GB', { hour12: false });
  }

  function fmtElapsed(ms) {
    if (typeof ms !== 'number' || !isFinite(ms) || ms <= 0) return '';
    if (ms < 1000) return Math.round(ms) + ' ms';
    const s = ms / 1000;
    if (s < 60) return s.toFixed(1) + ' s';
    return Math.floor(s / 60) + ' min ' + Math.round(s % 60) + ' s';
  }

  function fmtCount(n) {
    return Number(n).toLocaleString('en-US');
  }

  function seqOf(v) {
    return typeof v === 'number' && isFinite(v) && v >= 0 ? Math.floor(v) : null;
  }

  function sleep(ms, signal) {
    return new Promise((resolve) => {
      const t = setTimeout(resolve, ms);
      if (signal) signal.addEventListener('abort', () => { clearTimeout(t); resolve(); }, { once: true });
    });
  }

  function confirmRow(question, yesText, yesCls, onYes, onNo) {
    const wrap = el('div', 'op-confirm');
    wrap.setAttribute('role', 'group');
    wrap.setAttribute('aria-label', question);
    const no = btn('Keep as is');
    const yes = btn(yesText, yesCls || 'btn--danger');
    no.addEventListener('click', onNo);
    yes.addEventListener('click', onYes);
    wrap.append(el('p', 'op-confirm-q', question), no, yes);
    return wrap;
  }

  // ---------- operation errors ----------
  // A failed CLI operation reaches the browser as HTTP 400 with {"error": text},
  // so the kind of failure is read from the text. Only short plain prose is
  // ever shown; anything that looks like a link, a code or a token is withheld.

  function serverText(err) {
    const d = err && err.data;
    const raw = d && (typeof d.error === 'string' ? d.error : d.error && typeof d.error.message === 'string' ? d.error.message : '');
    const s = typeof raw === 'string' ? raw.trim() : '';
    if (!s || s.length > 200) return '';
    if (/[\u0000-\u001f\u007f]/.test(s) || /https?:|www\.|[A-Za-z0-9_-]{24,}|\b[A-Z0-9]{4}-[A-Z0-9]{4}\b/.test(s)) return '';
    return s;
  }

  function kindOf(err) {
    if (!err) return 'unknown';
    if (err.name === 'AbortError') return 'abort';
    if (err.unauthorized || err.status === 401) return 'auth';
    const t = serverText(err).toLowerCase();
    if (/unknown workspace operation|unsupported operation/.test(t) || err.status === 404 && !t || err.status === 405 || err.status === 501) return 'unsupported';
    if (/not found|unavailable in this workspace/.test(t) || err.status === 404) return 'missing';
    if (/controller required/.test(t) || err.status === 403 && /control/.test(t)) return 'control';
    if (/denied by workspace policy|policy denied/.test(t)) return 'denied';
    if (/conflicts with the current state|already/.test(t) || err.status === 409) return 'conflict';
    if (/setup|verify a decision model/.test(t) || err.status === 412) return 'setup';
    if (/no isolated worktree/.test(t)) return 'no-worktree';
    if (!err.status) return 'offline';
    return 'other';
  }

  function errorText(err, what) {
    const said = serverText(err);
    switch (kindOf(err)) {
      case 'abort': return '';
      case 'auth': return 'The dashboard session ended. Run harness-router ui for a fresh link, then try again.';
      case 'unsupported': return 'This gateway cannot ' + what + ' yet. Update harness-router, then reload.';
      case 'missing': return 'Could not ' + what + ': it is no longer in this workspace.';
      case 'control': return 'Could not ' + what + ': another tab or client holds control of this session.';
      case 'denied': return 'Could not ' + what + ': this workspace’s routing policy blocks native dispatch for that prompt.';
      case 'conflict': return 'Could not ' + what + ': ' + (said ? said.replace(/\.$/, '') : 'it conflicts with the current state') + '. Refresh, then try again.';
      case 'setup': return 'Could not ' + what + ': verify a decision model with harness-router setup first.';
      case 'offline': return 'Could not ' + what + ': the gateway did not answer.';
      default: return 'Could not ' + what + (said ? ': ' + said.replace(/\.$/, '') : '') + '.';
    }
  }

  function post(fetchFn, command, action, args, signal) {
    return Ops.post(fetchFn, command, action, args, signal);
  }

  // ---------- run states ----------
  // Session: starting, ready, busy, detached, failed, stopped.
  // Turn: queued, running, completed, failed, canceled, interrupted.
  // Group: running, complete, partial.

  const STATE = {
    starting: ['Starting', 'chip--cool', true],
    queued: ['Queued', 'chip--cool', true],
    running: ['Running', 'chip--cool', true],
    busy: ['Working on a turn', 'chip--cool', true],
    ready: ['Ready for input', '', true],
    detached: ['Detached, send to resume', 'chip--warn', true],
    completed: ['Finished', 'chip--ok', false],
    complete: ['All targets finished', 'chip--ok', false],
    partial: ['Finished, not all succeeded', 'chip--warn', false],
    canceled: ['Canceled', 'chip--warn', false],
    interrupted: ['Interrupted', 'chip--warn', false],
    stopped: ['Stopped', 'chip--warn', false],
    failed: ['Failed', 'chip--bad', false],
  };

  function runState(status) {
    const s = str(status).toLowerCase();
    const v = STATE[s];
    if (v) return { text: v[0], tone: v[1], live: v[2] };
    if (!s) return { text: 'No status reported', tone: '', live: false };
    return { text: 'Status ' + s.replace(/[_-]/g, ' '), tone: '', live: false };
  }

  function turnLive(status) {
    const s = str(status).toLowerCase();
    return s === 'queued' || s === 'running';
  }

  function groupLive(g) {
    return str(g.status).toLowerCase() === 'running' || !g.children.length || g.children.some((c) => turnLive(c.status));
  }

  // ---------- response cleaning ----------
  // Worktree and artifact paths are absolute directories under the user's
  // home. They are kept only as a signal that a diff exists, never rendered.

  function cleanSession(s) {
    if (!s || typeof s !== 'object' || !validId(str(s.id))) return null;
    return {
      id: str(s.id), target: str(s.target), mode: str(s.mode), status: str(s.status), model: str(s.model),
      turn: str(s.turn_id), created: str(s.created), error: str(s.error), isolated: str(s.mode) === 'isolated' && !!str(s.worktree),
    };
  }

  function cleanUsage(u) {
    if (!u || typeof u !== 'object') return null;
    const n = (v) => (typeof v === 'number' && isFinite(v) && v >= 0 ? v : null);
    const out = { input: n(u.input_tokens), output: n(u.output_tokens) };
    return out.input == null && out.output == null ? null : out;
  }

  function cleanTurn(t) {
    if (!t || typeof t !== 'object' || !validId(str(t.id))) return null;
    return {
      id: str(t.id), session: str(t.session_id), group: str(t.group_id), retryOf: str(t.retry_of), target: str(t.target),
      status: str(t.status), model: str(t.model), final: typeof t.final === 'string' ? t.final : '',
      available: t.output_available === true, error: str(t.error),
      elapsed: typeof t.elapsed_ms === 'number' ? t.elapsed_ms : null, usage: cleanUsage(t.usage),
      changed: Array.isArray(t.artifacts) && t.artifacts.length > 0,
    };
  }

  function cleanGroup(g) {
    if (!g || typeof g !== 'object' || !validId(str(g.id))) return null;
    return { id: str(g.id), status: str(g.status), children: Array.isArray(g.children) ? g.children.map(cleanTurn).filter(Boolean) : [] };
  }

  function cleanEvent(e) {
    if (!e || typeof e !== 'object') return null;
    const seq = seqOf(e.seq);
    if (seq == null) return null;
    return {
      seq, at: str(e.at), type: str(e.type).toLowerCase(), text: typeof e.text === 'string' ? e.text : '',
      approval: str(e.approval), status: str(e.status), target: str(e.target), turn: str(e.turn_id), group: str(e.group_id), session: str(e.session_id),
    };
  }

  const EVENT_LABEL = {
    queued: 'Turn queued', running: 'Turn running', ready: 'Session ready', error: 'Error', delta: 'Output',
    tool: 'Tool use', activity: 'Activity', approval: 'Approval requested', final: 'Final answer', stopped: 'Session stopped',
  };

  function eventLabel(e) {
    return EVENT_LABEL[e.type] || (e.type ? e.type.replace(/[_.-]/g, ' ') : 'Event');
  }

  function usageText(u) {
    if (!u) return '';
    const parts = [];
    if (u.input != null) parts.push(fmtCount(u.input) + ' input tokens');
    if (u.output != null) parts.push(fmtCount(u.output) + ' output tokens');
    return parts.join(', ');
  }

  // ---------- diff view (shared by sessions and run children) ----------

  const DIFF_LINES = 4000;

  function renderDiff(box, data) {
    box.replaceChildren();
    const diff = data && typeof data.diff === 'string' ? data.diff : '';
    if (!diff) {
      box.appendChild(el('p', 'job-note', 'No changes in the isolated copy.'));
      return;
    }
    const lines = diff.split('\n');
    if (lines[lines.length - 1] === '') lines.pop();
    let added = 0, removed = 0, files = 0;
    for (const l of lines) {
      if (l.startsWith('diff --git')) files++;
      else if (l.startsWith('+') && !l.startsWith('+++')) added++;
      else if (l.startsWith('-') && !l.startsWith('---')) removed++;
    }
    box.appendChild(el('p', 'ss-diff-sum', (files ? files + (files === 1 ? ' file, ' : ' files, ') : '') + fmtCount(added) + ' lines added, ' + fmtCount(removed) + ' removed'));
    if (data.truncated === true) {
      const n = el('p', 'notice-inline', 'The gateway shortened this diff. Open the isolated copy with the harness to see every change.');
      n.setAttribute('role', 'status');
      box.appendChild(n);
    }
    const pre = el('pre', 'ss-diff');
    pre.tabIndex = 0;
    pre.setAttribute('aria-label', 'Changes made in the isolated copy');
    const shown = lines.slice(0, DIFF_LINES);
    for (const l of shown) {
      let cls = 'ss-diff-line';
      if (l.startsWith('diff --git')) cls += ' ss-diff-file';
      else if (l.startsWith('@@')) cls += ' ss-diff-hunk';
      else if (l.startsWith('+') && !l.startsWith('+++')) cls += ' ss-diff-add';
      else if (l.startsWith('-') && !l.startsWith('---')) cls += ' ss-diff-del';
      pre.appendChild(el('span', cls, l + '\n'));
    }
    box.appendChild(pre);
    if (lines.length > shown.length) box.appendChild(el('p', 'hint', 'Showing the first ' + fmtCount(DIFF_LINES) + ' of ' + fmtCount(lines.length) + ' lines.'));
  }

  // One diff panel per id; each holds its own phase so a poll never resets it.
  function diffPanel(fetchFn, id, label) {
    const p = { id, phase: 'idle', data: null, msg: '', node: el('div', 'ss-diff-box') };
    const head = el('div', 'ss-diff-head');
    const b = btn('Show changes');
    const out = el('div', 'ss-diff-out');
    out.setAttribute('aria-live', 'polite');
    head.appendChild(b);
    p.node.append(head, out);
    const paint = () => {
      b.disabled = p.phase === 'loading' || p.phase === 'unsupported';
      b.textContent = p.phase === 'loading' ? 'Loading changes' : p.phase === 'shown' ? 'Hide changes' : p.phase === 'error' ? 'Try again' : 'Show changes';
      b.setAttribute('aria-expanded', String(p.phase === 'shown'));
      b.setAttribute('aria-label', b.textContent + ' ' + label);
      if (p.phase === 'loading') b.setAttribute('aria-busy', 'true'); else b.removeAttribute('aria-busy');
      if (p.phase === 'shown') renderDiff(out, p.data);
      else if (p.phase === 'error' || p.phase === 'unsupported') out.replaceChildren(el('p', 'job-error', p.msg));
      else out.replaceChildren();
    };
    b.addEventListener('click', async () => {
      if (p.phase === 'shown') { p.phase = 'idle'; paint(); return; }
      p.phase = 'loading';
      paint();
      try {
        p.data = await post(fetchFn, 'session', 'diff', { id });
        p.phase = 'shown';
      } catch (err) {
        const k = kindOf(err);
        p.phase = k === 'unsupported' ? 'unsupported' : 'error';
        p.msg = k === 'unsupported' ? 'This gateway cannot show changes yet. Update harness-router, then reload.'
          : k === 'no-worktree' ? 'This work ran without an isolated copy, so there are no changes to show.'
            : errorText(err, 'load the changes');
      }
      paint();
    });
    paint();
    return p;
  }

  // ---------- sessions and runs ----------

  const SS_KEY = 'harness-router-sessions:v2';
  const MAX_EVENTS = 500;
  const EVENT_WAIT_MS = 20000;
  const GROUP_WAIT_MS = 15000;
  const LIST_POLL_MS = 5000;
  const LIST_IDLE_MS = 20000;
  const MAX_FAILS = 5;
  const MAX_GROUPS = 12;
  const MAX_PROMPT = 64 * 1024;
  const MAX_TARGETS = 8;

  const ss = {
    started: false, fetchFn: null, root: null, nodes: null,
    stopped: false, unsupported: false, errMsg: '',
    sessions: [], listLoaded: false, listLoading: false, listTimer: null, listFails: 0, listSig: '',
    harnesses: null,          // from the harness list, or null until it answers
    chosen: new Set(), mode: 'read-only', install: false, signIn: false,
    submitting: false, startKey: '', startSig: '', sendKey: '', sendSig: '',
    groups: new Map(),        // id -> group record
    selected: null,           // { kind: 'session' | 'group', id }
    ctl: {},                  // session id -> controller token this tab holds
    cursors: {},
    obs: null,
    detailSig: '',
    drafts: new Map(),        // session id -> unsent prompt, memory only
  };

  function ssSave() {
    try {
      const cur = {};
      for (const [k, v] of Object.entries(ss.cursors).slice(-40)) cur[k] = v;
      const ctl = {};
      for (const [k, v] of Object.entries(ss.ctl).slice(-40)) ctl[k] = v;
      sessionStorage.setItem(SS_KEY, JSON.stringify({ sel: ss.selected, cur, ctl, groups: Array.from(ss.groups.keys()).slice(-MAX_GROUPS) }));
    } catch { /* memory only */ }
  }

  function ssRestore() {
    let saved = null;
    try { saved = JSON.parse(sessionStorage.getItem(SS_KEY) || 'null'); } catch { saved = null; }
    if (!saved || typeof saved !== 'object') return;
    if (saved.cur && typeof saved.cur === 'object') {
      for (const [k, v] of Object.entries(saved.cur)) if (validId(k) && seqOf(v) != null) ss.cursors[k] = seqOf(v);
    }
    if (saved.ctl && typeof saved.ctl === 'object') {
      for (const [k, v] of Object.entries(saved.ctl)) if (validId(k) && validToken(v)) ss.ctl[k] = v;
    }
    if (Array.isArray(saved.groups)) {
      for (const id of saved.groups.slice(-MAX_GROUPS)) if (validId(id)) ss.groups.set(id, newGroupRec({ id, status: '', children: [] }));
    }
    if (saved.sel && (saved.sel.kind === 'session' || saved.sel.kind === 'group') && validId(saved.sel.id)) ss.selected = { kind: saved.sel.kind, id: saved.sel.id };
  }

  function newGroupRec(g) {
    return { group: g, loop: false, ac: null, fails: 0, msg: '', cursor: 0, done: false, events: new Map(), gap: false, diffs: new Map(), open: new Set(), loaded: false };
  }

  // ----- layout, built once so typed text and focus survive every poll -----

  function ssBuild() {
    const N = {};
    const form = el('form', 'ss-compose');
    form.noValidate = true;
    form.setAttribute('aria-labelledby', 'h-ss-compose');
    const h = el('h3', 'ss-h', 'Start work');
    h.id = 'h-ss-compose';

    const targets = el('fieldset', 'ss-targets');
    targets.appendChild(el('legend', null, 'Targets'));
    N.targetBody = el('div', 'ss-target-list');
    N.targetHint = el('p', 'hint');
    N.targetHint.id = 'ss-target-hint';
    N.targetHint.textContent = 'One target opens a session you can steer. Several run the same prompt once on each, up to ' + MAX_TARGETS + '.';
    targets.append(N.targetBody, N.targetHint);

    const prep = el('fieldset', 'ss-prep');
    prep.appendChild(el('legend', null, 'If a target is not ready'));
    const mkCheck = (label, key) => {
      const lab = el('label', 'check');
      const cb = el('input');
      cb.type = 'checkbox';
      cb.checked = ss[key];
      cb.addEventListener('change', () => { ss[key] = cb.checked; N.targetSig = ''; ssRenderTargets(); });
      lab.append(cb, el('span', null, label));
      return lab;
    };
    prep.append(
      mkCheck('Install the CLI if it is missing', 'install'),
      mkCheck('Start the harness’s own sign-in if needed', 'signIn'),
      el('p', 'hint', 'Both are off unless you tick them. They run on this machine when the work starts.'),
    );

    const modeSet = el('fieldset', 'ss-mode');
    modeSet.appendChild(el('legend', null, 'Access'));
    const seg = el('div', 'seg');
    seg.setAttribute('role', 'group');
    seg.setAttribute('aria-label', 'Access');
    N.modeBtns = [];
    for (const [value, label] of [['read-only', 'Read-only'], ['isolated', 'Isolated copy']]) {
      const b = el('button', 'seg-btn', label);
      b.type = 'button';
      b.dataset.mode = value;
      b.setAttribute('aria-pressed', String(ss.mode === value));
      b.addEventListener('click', () => { ss.mode = value; for (const x of N.modeBtns) x.setAttribute('aria-pressed', String(x.dataset.mode === value)); });
      N.modeBtns.push(b);
      seg.appendChild(b);
    }
    modeSet.append(seg, el('p', 'hint', 'Read-only cannot change files. Isolated works on a separate copy of the workspace; you can review its changes after each turn.'));

    const pf = el('div', 'field');
    const plab = el('label', null, 'Prompt');
    plab.htmlFor = 'ss-prompt';
    N.prompt = el('textarea', null);
    N.prompt.id = 'ss-prompt';
    N.prompt.rows = 4;
    N.prompt.maxLength = MAX_PROMPT;
    N.prompt.spellcheck = false;
    N.prompt.setAttribute('aria-describedby', 'ss-prompt-hint');
    const phint = el('p', 'hint', 'Required for several targets. With one target, leave it empty to open the session and send later.');
    phint.id = 'ss-prompt-hint';
    pf.append(plab, N.prompt, phint);

    const bar = el('div', 'ss-submit');
    N.submit = el('button', 'btn btn--primary', 'Start');
    N.submit.type = 'submit';
    N.submitMsg = el('p', 'job-note');
    N.submitMsg.setAttribute('role', 'status');
    bar.append(N.submit, N.submitMsg);
    form.append(h, targets, prep, modeSet, pf, bar);
    form.addEventListener('submit', (e) => { e.preventDefault(); ssSubmit(); });

    const listWrap = el('div', 'ss-list-wrap');
    const lh = el('h3', 'ss-h', 'In this workspace');
    N.status = el('p', 'job-status');
    N.status.setAttribute('role', 'status');
    N.refresh = btn('Refresh sessions');
    N.refresh.addEventListener('click', () => { ss.stopped = false; ss.listFails = 0; ss.errMsg = ''; ssLoadList(); });
    const lbar = el('div', 'job-bar');
    lbar.append(N.status, N.refresh);
    N.list = el('div', 'ss-list');
    N.groupList = el('div', 'ss-list');
    listWrap.append(lh, lbar, N.list, N.groupList);

    N.detail = el('div', 'ss-detail');
    N.detail.hidden = true;
    N.head = el('div', 'ss-head');
    N.observe = el('div', 'ss-observe');
    N.gap = el('p', 'notice-inline');
    N.gap.setAttribute('role', 'status');
    N.gap.hidden = true;
    N.controls = el('div', 'ss-controls');
    N.diff = el('div', 'ss-diff-slot');

    N.sendBox = el('form', 'ss-send');
    N.sendBox.noValidate = true;
    const sf = el('div', 'field');
    const slab = el('label', null, 'Send to this session');
    slab.htmlFor = 'ss-send-text';
    N.sendText = el('textarea', null);
    N.sendText.id = 'ss-send-text';
    N.sendText.rows = 3;
    N.sendText.maxLength = MAX_PROMPT;
    N.sendText.spellcheck = false;
    N.sendText.addEventListener('input', () => { if (ss.obs) ss.drafts.set(ss.obs.id, N.sendText.value); });
    sf.append(slab, N.sendText);
    N.sendBtn = el('button', 'btn btn--small btn--primary', 'Send');
    N.sendBtn.type = 'submit';
    N.sendMsg = el('p', 'job-note');
    N.sendMsg.setAttribute('role', 'status');
    N.sendBox.append(sf, N.sendBtn, N.sendMsg);
    N.sendBox.addEventListener('submit', (e) => { e.preventDefault(); ssAct('send'); });

    N.logNote = el('p', 'hint');
    N.log = el('ol', 'ss-log');
    N.log.setAttribute('aria-label', 'Session events, oldest first');
    N.results = el('div', 'ss-results');
    N.live = el('p', 'visually-hidden');
    N.live.setAttribute('aria-live', 'polite');

    N.detail.append(N.head, N.observe, N.gap, N.controls, N.sendBox, N.diff, N.logNote, N.log, N.results, N.live);
    const grid = el('div', 'ss-grid');
    const side = el('div', 'ss-side');
    side.append(form, listWrap);
    grid.append(side, N.detail);
    ss.root.replaceChildren(grid);
    ss.nodes = N;
    ssRenderTargets();
  }

  function announce(text) {
    const n = ss.nodes && ss.nodes.live;
    if (!n || n._said === text) return;
    n._said = text;
    n.textContent = text;
  }

  // ----- composer -----

  // Whether a target may be picked given the opt-in preparation boxes.
  function targetUsable(h) {
    if (h.ready) return { ok: true, note: '' };
    if (!h.installed) return ss.install ? { ok: true, note: 'installs first' } : { ok: false, note: 'not installed' };
    const needsSignIn = h.next === 'login' || h.auth === 'signed-out';
    if (needsSignIn) return ss.signIn ? { ok: true, note: 'signs in first' } : { ok: false, note: 'needs sign-in' };
    return { ok: false, note: 'not ready' };
  }

  function ssSetHarnesses(list) {
    ss.harnesses = list;
    if (ss.nodes) ssRenderTargets();
  }

  function ssRenderTargets() {
    const N = ss.nodes;
    const sig = JSON.stringify([ss.harnesses, ss.install, ss.signIn]);
    if (sig === N.targetSig) return;
    N.targetSig = sig;
    const focus = N.targetBody.contains(document.activeElement) ? document.activeElement.value : null;
    if (!ss.harnesses) {
      N.targetBody.replaceChildren(el('p', 'empty', 'Targets appear once the harness check under Harnesses answers.'));
      return;
    }
    if (!ss.harnesses.length) {
      N.targetBody.replaceChildren(el('p', 'empty', 'The gateway reported no harness targets.'));
      return;
    }
    const frag = document.createDocumentFragment();
    for (const h of ss.harnesses) {
      const u = targetUsable(h);
      if (!u.ok) ss.chosen.delete(h.target);
      const lab = el('label', 'check ss-target');
      const cb = el('input');
      cb.type = 'checkbox';
      cb.value = h.target;
      cb.checked = ss.chosen.has(h.target);
      cb.disabled = !u.ok;
      cb.setAttribute('aria-describedby', 'ss-target-hint');
      cb.addEventListener('change', () => { if (cb.checked) ss.chosen.add(h.target); else ss.chosen.delete(h.target); });
      lab.append(cb, el('span', 'measured', h.target));
      if (u.note) lab.appendChild(el('span', 'ss-target-note', u.note));
      frag.appendChild(lab);
    }
    N.targetBody.replaceChildren(frag);
    if (focus != null) N.targetBody.querySelector('input[value="' + CSS.escape(focus) + '"]')?.focus({ preventScroll: true });
  }

  function ssSubmitNote(msg, bad) {
    const n = ss.nodes.submitMsg;
    n.textContent = msg;
    n.classList.toggle('job-error', !!bad);
  }

  function prepArgs(args) {
    if (ss.install) args.install_if_missing = true;
    if (ss.signIn) args.sign_in = true;
    return args;
  }

  async function ssSubmit() {
    if (ss.submitting || ss.stopped) return;
    const N = ss.nodes;
    const usable = new Set((ss.harnesses || []).filter((h) => targetUsable(h).ok).map((h) => h.target));
    const targets = Array.from(ss.chosen).filter((t) => usable.has(t));
    const prompt = N.prompt.value;
    const hasPrompt = prompt.trim().length > 0;
    if (!targets.length) { ssSubmitNote('Pick at least one target.', true); (N.targetBody.querySelector('input:not(:disabled)') || N.prompt).focus(); return; }
    if (targets.length > MAX_TARGETS) { ssSubmitNote('Pick at most ' + MAX_TARGETS + ' targets.', true); return; }
    if (targets.length > 1 && !hasPrompt) { ssSubmitNote('Enter a prompt to run on several targets.', true); N.prompt.focus(); return; }

    ss.submitting = true;
    N.submit.disabled = true;
    N.submit.setAttribute('aria-busy', 'true');
    N.submit.textContent = 'Starting';
    try {
      if (targets.length === 1) await ssStartOne(targets[0], hasPrompt ? prompt : '');
      else await ssStartMany(targets, prompt);
    } finally {
      ss.submitting = false;
      N.submit.removeAttribute('aria-busy');
      N.submit.textContent = 'Start';
      ssRenderList();
    }
  }

  // A single target: start the session, then claim it and send the first
  // prompt as its own request. Start and send keep separate request keys, each
  // reused only for a resend of the identical body.
  async function ssStartOne(target, prompt) {
    const N = ss.nodes;
    const startArgs = prepArgs({ target, mode: ss.mode });
    const sig = JSON.stringify(startArgs);
    if (sig !== ss.startSig || !ss.startKey) { ss.startKey = Ops.key(); ss.startSig = sig; }
    startArgs.key = ss.startKey;
    ssSubmitNote('Starting a session on ' + target + '.');
    let s;
    try {
      const data = await post(ss.fetchFn, 'session', 'start', startArgs);
      s = cleanSession(data.session);
      if (!s) throw Object.assign(new Error('unexpected response'), { status: 200 });
    } catch (err) {
      if (err && err.status) { ss.startKey = ''; ss.startSig = ''; }
      ssSubmitNote(errorText(err, 'start the session'), true);
      if (kindOf(err) === 'auth') ssHalt();
      return;
    }
    ss.startKey = '';
    ss.startSig = '';
    ss.sessions = [s].concat(ss.sessions.filter((x) => x.id !== s.id));
    N.prompt.value = '';
    ssSelect({ kind: 'session', id: s.id });
    ssAttach();
    ssLoadList();
    if (!prompt) { ssSubmitNote('Session started. Send it a prompt when it is ready.'); return; }
    // The prompt waits in this session's send box until it is accepted.
    ss.drafts.set(s.id, prompt);
    ss.nodes.sendText.value = prompt;
    ssSubmitNote('Session started. Sending the prompt.');
    const sent = await ssAct('send');
    ssSubmitNote(sent ? 'Session started and the prompt was sent.' : 'Session started, but the prompt was not sent. It is kept in the send box below.', !sent);
  }

  async function ssStartMany(targets, prompt) {
    const N = ss.nodes;
    const args = prepArgs({ targets, prompt, mode: ss.mode });
    const sig = JSON.stringify(args);
    if (sig !== ss.startSig || !ss.startKey) { ss.startKey = Ops.key(); ss.startSig = sig; }
    args.key = ss.startKey;
    ssSubmitNote('Starting on ' + targets.length + ' targets.');
    try {
      const data = await post(ss.fetchFn, 'fanout', 'run', args);
      const g = cleanGroup(data.group);
      if (!g) throw Object.assign(new Error('unexpected response'), { status: 200 });
      ss.startKey = '';
      ss.startSig = '';
      N.prompt.value = '';
      ssTrackGroup(g);
      ssSelect({ kind: 'group', id: g.id });
      ssSubmitNote('Started on ' + targets.length + ' targets. Each reports its own result.');
      ssLoadList();
    } catch (err) {
      // No answer may mean the gateway started it: keep the key so an identical resend cannot duplicate it.
      if (err && err.status) { ss.startKey = ''; ss.startSig = ''; }
      ssSubmitNote(errorText(err, 'start the run'), true);
      if (kindOf(err) === 'auth') ssHalt();
    }
  }

  // ----- session list -----

  function ssHalt() {
    ss.stopped = true;
    ss.errMsg = 'The dashboard session ended. Run harness-router ui for a fresh link.';
    clearTimeout(ss.listTimer);
    if (ss.obs && ss.obs.ac) ss.obs.ac.abort();
    for (const g of ss.groups.values()) if (g.ac) g.ac.abort();
    ssRender();
  }

  function ssListDelay() {
    if (ss.stopped || ss.unsupported) return 0;
    if (ss.listFails) return Math.min(LIST_POLL_MS * 2 ** ss.listFails, 60000);
    return ss.sessions.some((s) => ['starting', 'busy'].includes(s.status)) ? LIST_POLL_MS : LIST_IDLE_MS;
  }

  function ssScheduleList() {
    clearTimeout(ss.listTimer);
    ss.listTimer = null;
    if (document.visibilityState !== 'visible') return;
    const d = ssListDelay();
    if (d) ss.listTimer = setTimeout(() => { ss.listTimer = null; if (document.visibilityState === 'visible') ssLoadList(); }, d);
  }

  async function ssLoadList() {
    if (ss.listLoading || ss.stopped) return;
    clearTimeout(ss.listTimer);
    ss.listLoading = true;
    ssRenderList();
    try {
      const data = await post(ss.fetchFn, 'session', 'list', {});
      ss.sessions = Array.isArray(data.sessions) ? data.sessions.map(cleanSession).filter(Boolean) : [];
      if (ss.obs) { const cur = ss.sessions.find((x) => x.id === ss.obs.id); if (cur) ss.obs.session = cur; }
      ss.listLoaded = true;
      ss.listFails = 0;
      ss.errMsg = '';
    } catch (err) {
      const k = kindOf(err);
      if (k === 'auth') { ss.listLoading = false; ssHalt(); return; }
      if (k === 'unsupported') {
        ss.unsupported = true;
        ss.errMsg = 'This gateway does not run sessions yet. Update harness-router, then reload.';
      } else {
        ss.listFails++;
        ss.errMsg = errorText(err, 'load sessions') + (ss.listFails < MAX_FAILS ? ' Retrying.' : ' Use Refresh sessions to try again.');
        if (ss.listFails >= MAX_FAILS) ss.stopped = true;
      }
    } finally {
      ss.listLoading = false;
      ssRender();
      ssScheduleList();
    }
  }

  function ssRenderList() {
    const N = ss.nodes;
    if (!N) return;
    const n = ss.sessions.length;
    const busy = ss.sessions.filter((s) => s.status === 'busy' || s.status === 'starting').length;
    N.status.textContent = ss.errMsg || (ss.listLoading && !ss.listLoaded ? 'Loading sessions'
      : ss.listLoaded ? (n ? n + (n === 1 ? ' session' : ' sessions') + (busy ? ', ' + busy + ' working' : '') : 'No sessions yet') : '');
    N.status.classList.toggle('job-status--bad', !!ss.errMsg);
    N.refresh.disabled = ss.listLoading;
    N.submit.disabled = ss.submitting || ss.unsupported || ss.stopped;
    const sel = ss.selected;
    const sig = JSON.stringify([ss.listLoaded, sel, ss.sessions.map((s) => [s.id, s.status, s.target, s.mode]),
      Array.from(ss.groups.values(), (g) => [g.group.id, g.group.status, g.group.children.map((c) => [c.target, c.status])])]);
    if (sig === ss.listSig) return;
    ss.listSig = sig;
    const focusKey = N.list.contains(document.activeElement) || N.groupList.contains(document.activeElement) ? document.activeElement.dataset.key : null;
    if (!ss.listLoaded) N.list.replaceChildren();
    else if (!n) N.list.replaceChildren(el('p', 'empty', 'No sessions in this workspace yet. Start one with the form above.'));
    else {
      const ul = el('ul', 'job-list');
      ul.setAttribute('aria-label', 'Sessions');
      for (const s of ss.sessions) {
        const li = el('li', 'job-item');
        const b = el('button', 'job-row');
        b.type = 'button';
        b.dataset.key = 'session:' + s.id;
        b.setAttribute('aria-pressed', String(!!sel && sel.kind === 'session' && sel.id === s.id));
        const st = runState(s.status);
        b.append(el('span', 'job-row-name measured', s.target || 'unlabeled target'), el('span', 'chip ' + st.tone, st.text),
          el('span', 'job-row-when measured', fmtWhen(s.created)));
        b.addEventListener('click', () => ssSelect({ kind: 'session', id: s.id }));
        li.appendChild(b);
        ul.appendChild(li);
      }
      N.list.replaceChildren(ul);
    }
    if (!ss.groups.size) N.groupList.replaceChildren();
    else {
      const ul = el('ul', 'job-list');
      ul.setAttribute('aria-label', 'Runs on several targets started in this tab');
      for (const rec of Array.from(ss.groups.values()).reverse()) {
        const g = rec.group;
        const li = el('li', 'job-item');
        const b = el('button', 'job-row');
        b.type = 'button';
        b.dataset.key = 'group:' + g.id;
        b.setAttribute('aria-pressed', String(!!sel && sel.kind === 'group' && sel.id === g.id));
        const kids = g.children;
        const fin = kids.filter((c) => !turnLive(c.status)).length;
        const names = kids.map((c) => c.target).filter(Boolean);
        const st = runState(g.status);
        b.append(el('span', 'job-row-name', names.length ? 'Run on ' + names.join(', ') : 'Run on several targets'),
          el('span', 'chip ' + (g.status ? st.tone : 'chip--cool'), !rec.loaded ? 'Not checked yet' : g.status ? st.text + ', ' + fin + ' of ' + kids.length : 'Waiting for results'),
          el('span', 'job-row-when measured', g.id.slice(0, 12)));
        b.addEventListener('click', () => ssSelect({ kind: 'group', id: g.id }));
        li.appendChild(b);
        ul.appendChild(li);
      }
      N.groupList.replaceChildren(ul);
    }
    if (focusKey) for (const b of ss.root.querySelectorAll('.ss-list .job-row')) if (b.dataset.key === focusKey) { b.focus({ preventScroll: true }); break; }
  }

  // ----- selection and observation -----

  function ssSelect(sel) {
    const same = ss.selected && sel && ss.selected.kind === sel.kind && ss.selected.id === sel.id;
    if (same) return;
    ssDetach(true);
    if (ss.selected && ss.selected.kind === 'group') { const r = ss.groups.get(ss.selected.id); if (r && r.ac) r.ac.abort(); }
    ss.selected = sel;
    ss.detailSig = '';
    const N = ss.nodes;
    N.sendMsg.textContent = '';
    N.log.replaceChildren();
    N.diff.replaceChildren();
    N.results.replaceChildren();
    ssSave();
    if (sel && sel.kind === 'session') {
      const cur = ss.cursors[sel.id];
      N.sendText.value = ss.drafts.get(sel.id) || '';
      ss.obs = {
        id: sel.id, attached: false, paused: false, cursor: cur != null ? cur : 0, resumedFrom: cur != null && cur > 0 ? cur : null,
        gap: false, done: false, count: 0, lastDelta: null, trimmed: false, session: ss.sessions.find((s) => s.id === sel.id) || null,
        ac: null, gen: 0, fails: 0, note: '', busy: '', key: '', keySig: '', msg: '', bad: false, confirm: '',
        pending: new Set(), resolved: new Set(), diff: null,
      };
      ssGet();
      ssAttach();
    } else {
      ss.obs = null;
      N.sendText.value = '';
      if (sel && sel.kind === 'group') ssGroupLoop(sel.id);
    }
    ssRender();
  }

  async function ssGet() {
    const o = ss.obs;
    if (!o) return;
    try {
      const data = await post(ss.fetchFn, 'session', 'get', { id: o.id });
      if (ss.obs !== o) return;
      const s = cleanSession(data.session);
      if (s) o.session = s;
    } catch (err) {
      if (ss.obs !== o) return;
      if (kindOf(err) === 'auth') { ssHalt(); return; }
      if (kindOf(err) === 'missing') o.note = 'This session is no longer in this workspace.';
    }
    ssRenderDetail();
  }

  function ssAttach() {
    const o = ss.obs;
    if (!o || o.attached || ss.stopped) return;
    o.attached = true;
    o.done = false;
    o.note = '';
    o.gen++;
    ssEventLoop(o, o.gen);
    ssRenderDetail();
  }

  // Detach stops reading and keeps the cursor; the session keeps running.
  function ssDetach(quiet) {
    const o = ss.obs;
    if (!o || !o.attached) return;
    o.attached = false;
    o.gen++;
    if (o.ac) o.ac.abort();
    o.ac = null;
    if (!quiet) ssRenderDetail();
  }

  async function ssEventLoop(o, gen) {
    const alive = () => ss.obs === o && o.attached && o.gen === gen && !ss.stopped;
    while (alive()) {
      if (document.visibilityState !== 'visible') { o.paused = true; ssRenderObserve(); return; }
      o.paused = false;
      const ac = new AbortController();
      o.ac = ac;
      let data;
      try {
        data = await post(ss.fetchFn, 'session', 'events', { id: o.id, after: o.cursor, wait_ms: EVENT_WAIT_MS, limit: 200 }, ac.signal);
      } catch (err) {
        if (!alive()) return;
        const k = kindOf(err);
        if (k === 'abort') return;
        if (k === 'auth') { ssHalt(); return; }
        if (k === 'missing') { o.attached = false; o.note = 'This session is no longer in this workspace.'; ssRenderDetail(); return; }
        o.fails++;
        if (o.fails >= MAX_FAILS) { o.attached = false; o.note = errorText(err, 'read events') + ' Observation stopped; use Resume observing to try again.'; ssRenderDetail(); return; }
        o.note = errorText(err, 'read events') + ' Retrying.';
        ssRenderObserve();
        await sleep(Math.min(1000 * 2 ** o.fails, 15000), ac.signal);
        continue;
      }
      if (!alive()) return;
      o.fails = 0;
      o.note = '';
      ssTakeEvents(o, data);
      if (data.done === true) {
        o.done = true;
        o.attached = false;
        ssGet();
        ssLoadList();
        ssRenderDetail();
        return;
      }
    }
  }

  function ssTakeEvents(o, data) {
    if (data.gap === true) o.gap = true;
    const fresh = [];
    for (const raw of Array.isArray(data.events) ? data.events : []) {
      const e = cleanEvent(raw);
      if (e && e.seq > o.cursor) fresh.push(e);
    }
    fresh.sort((a, b) => a.seq - b.seq);
    const next = seqOf(data.next);
    const last = fresh.length ? fresh[fresh.length - 1].seq : o.cursor;
    o.cursor = Math.max(o.cursor, last, next != null ? next : 0);
    ss.cursors[o.id] = o.cursor;
    ssSave();
    if (fresh.length) {
      let refresh = false;
      for (const e of fresh) {
        if (e.type === 'approval' && e.approval) o.pending.add(e.approval);
        // The gateway emits no answer event: an approval settles when its turn ends.
        if (e.type === 'final' || (e.type === 'error' && e.turn) || e.type === 'stopped') {
          for (const id of o.pending) o.resolved.add(id);
          o.pending.clear();
          refresh = true;
        }
        if (o.session) {
          if (e.type === 'ready') o.session.status = 'ready';
          else if (e.type === 'running') o.session.status = 'busy';
          else if (e.type === 'stopped') o.session.status = 'stopped';
          else if (e.type === 'error' && !e.turn && e.status) o.session.status = e.status;
        }
      }
      o.count += fresh.length;
      ssAppendLog(o, fresh);
      if (refresh) { ssGet(); ssLoadList(); }
    }
    ssRenderDetail();
  }

  function eventNode(e, labelPrefix) {
    const li = el('li', 'ss-event' + (e.type === 'error' ? ' ss-event--bad' : e.type === 'final' ? ' ss-event--final' : ''));
    li.dataset.seq = String(e.seq);
    const meta = el('p', 'ss-event-meta');
    meta.append(el('span', 'measured', fmtClock(e.at)), el('span', 'ss-event-type', (labelPrefix || '') + eventLabel(e)));
    if (e.status && e.type !== 'ready' && e.type !== 'running' && e.type !== 'queued') {
      const st = runState(e.status);
      meta.appendChild(el('span', 'chip ' + st.tone, st.text));
    }
    li.appendChild(meta);
    if (e.text) li.appendChild(el('p', 'ss-event-text', e.text));
    return li;
  }

  // Streamed output arrives as many small delta events; consecutive deltas of
  // one turn join into a single entry. The log keeps at most MAX_EVENTS.
  function ssAppendLog(o, fresh) {
    const log = ss.nodes.log;
    for (const e of fresh) {
      const d = o.lastDelta;
      if (e.type === 'delta' && d && d.turn === e.turn && log.lastElementChild === d.li) {
        d.text.textContent += e.text;
        continue;
      }
      const li = eventNode(e);
      if (e.type === 'approval' && e.approval) {
        const row = el('div', 'ss-approve');
        row.dataset.approval = e.approval;
        li.appendChild(row);
        ssRenderApproval(o, row);
      }
      log.appendChild(li);
      o.lastDelta = e.type === 'delta' ? { li, turn: e.turn, text: li.querySelector('.ss-event-text') || li.appendChild(el('p', 'ss-event-text', '')) } : null;
    }
    while (log.children.length > MAX_EVENTS) {
      log.firstElementChild.remove();
      o.trimmed = true;
    }
  }

  function ssRenderApproval(o, row) {
    const id = row.dataset.approval;
    const mine = !!ss.ctl[o.id];
    const sig = JSON.stringify([o.resolved.has(id), mine, !!o.busy]);
    if (row._sig === sig) return; // unchanged: keep focus on its buttons
    row._sig = sig;
    if (o.resolved.has(id)) { row.replaceChildren(el('span', 'job-note', 'Answered or no longer pending')); return; }
    const allow = btn('Allow', 'btn--primary');
    const deny = btn('Deny', 'btn--danger');
    allow.disabled = deny.disabled = !mine || !!o.busy;
    allow.addEventListener('click', () => ssAct('approve', { approval: id, allow: true }));
    deny.addEventListener('click', () => ssAct('approve', { approval: id, allow: false }));
    row.replaceChildren(allow, deny);
    if (!mine) row.appendChild(el('span', 'job-note', 'Take control to answer.'));
  }

  function ssRenderObserve() {
    const o = ss.obs;
    const N = ss.nodes;
    if (!o) { N.observe.replaceChildren(); N.observe._sig = ''; return; }
    const n = o.count;
    let text;
    if (o.attached && o.paused) text = 'Observation paused while this tab is hidden. It resumes after event ' + o.cursor + ' when you return.';
    else if (o.attached) text = 'Observing live. ' + (n ? n + (n === 1 ? ' event' : ' events') + ' received, through event ' + o.cursor + '.' : 'Waiting for the next event.');
    else if (o.done) text = 'The session has ended. ' + n + (n === 1 ? ' event' : ' events') + ' read, through event ' + o.cursor + '.';
    else if (o.cursor) text = 'Detached after event ' + o.cursor + '. The session keeps running; Resume observing continues from there.';
    else text = 'Not observing. Observe reads this session’s events as they happen.';
    const phase = o.attached ? (o.paused ? 'Observation paused' : 'Observing live') : o.done ? 'Session ended' : o.cursor ? 'Detached' : '';
    announce(phase);
    const sig = JSON.stringify([o.id, text, o.attached, o.done, ss.stopped, o.note]);
    N.gap.hidden = !o.gap;
    N.gap.textContent = 'Some events expired before this tab read them. The log continues from the oldest event the gateway still held.';
    N.logNote.textContent = o.trimmed ? 'Only the latest ' + MAX_EVENTS + ' events are kept in this view.'
      : o.resumedFrom ? 'Showing events after event ' + o.resumedFrom + '; earlier ones were read before this page loaded.' : '';
    N.logNote.hidden = !N.logNote.textContent;
    if (N.observe._sig === sig) return;
    N.observe._sig = sig;
    const b = o.attached ? btn('Detach') : btn(o.cursor ? 'Resume observing' : 'Observe', 'btn--primary');
    b.dataset.act = 'observe';
    b.disabled = ss.stopped || (o.done && !o.attached);
    b.addEventListener('click', () => { if (o.attached) ssDetach(); else ssAttach(); ss.nodes.observe.querySelector('[data-act="observe"]')?.focus(); });
    const row = el('div', 'ss-observe-row');
    row.append(b, el('p', 'ss-progress', text));
    const hadFocus = N.observe.contains(document.activeElement);
    N.observe.replaceChildren(row);
    if (hadFocus) b.focus({ preventScroll: true });
    if (o.note) N.observe.appendChild(el('p', 'job-error', o.note));
  }

  function ssRenderDetail() {
    const N = ss.nodes;
    const sel = ss.selected;
    if (!sel) { N.detail.hidden = true; return; }
    N.detail.hidden = false;
    if (sel.kind === 'group') {
      N.observe.replaceChildren();
      N.observe._sig = '';
      N.controls.replaceChildren();
      N.gap.hidden = true;
      N.sendBox.hidden = true;
      N.logNote.hidden = true;
      N.log.hidden = true;
      N.diff.hidden = true;
      N.results.hidden = false;
      ssRenderGroup();
      return;
    }
    N.results.hidden = true;
    N.log.hidden = false;
    N.diff.hidden = false;
    const o = ss.obs;
    if (!o) return;
    const s = o.session;
    const st = runState(s && s.status);
    const mine = !!ss.ctl[o.id];
    const status = s ? s.status : '';
    const ended = status === 'stopped' || status === 'failed' || o.done;
    const working = status === 'busy' || status === 'starting';
    ssRenderObserve();
    for (const row of N.log.querySelectorAll('.ss-approve')) ssRenderApproval(o, row);
    const sig = JSON.stringify([o.id, s, mine, o.busy, o.msg, o.bad, o.confirm, o.done]);
    if (sig === ss.detailSig) return;
    ss.detailSig = sig;
    const focusAct = N.controls.contains(document.activeElement) ? document.activeElement.dataset.act : null;

    const h = el('h3', 'ss-h');
    h.append('Session on ', el('span', 'measured', (s && s.target) || 'an unknown target'));
    const head = el('div', 'job-detail-head');
    head.append(h, el('p', 'chip ' + st.tone, st.text));
    const dl = el('dl', 'job-dl');
    const add = (k, v, mono) => { if (v) dl.append(el('dt', null, k), el('dd', mono ? 'measured' : null, v)); };
    add('Session', o.id, true);
    add('Access', s && s.mode === 'isolated' ? 'Isolated copy' : s && s.mode === 'read-only' ? 'Read-only' : s && s.mode, false);
    add('Model', s && s.model, true);
    add('Started', s && fmtWhen(s.created), true);
    add('Control', mine ? 'Held by this tab' : 'Not held by this tab', false);
    N.head.replaceChildren(head, dl);
    if (s && s.error) N.head.appendChild(el('p', 'job-error', s.error));

    const box = [];
    if (!ended) {
      if (!mine) {
        const c = btn(o.busy === 'claim' ? 'Taking control' : 'Take control', 'btn--primary');
        c.dataset.act = 'claim';
        c.disabled = !!o.busy || ss.stopped;
        c.addEventListener('click', () => ssAct('claim'));
        box.push(c);
      } else {
        const r = btn(o.busy === 'release' ? 'Releasing' : 'Release control');
        r.dataset.act = 'release';
        r.disabled = !!o.busy;
        r.addEventListener('click', () => ssAct('release'));
        const i = btn(o.busy === 'interrupt' ? 'Interrupting' : 'Interrupt turn');
        i.dataset.act = 'interrupt';
        i.disabled = !!o.busy || status !== 'busy';
        i.addEventListener('click', () => ssAct('interrupt'));
        box.push(r, i);
        if (o.confirm === 'stop') {
          box.push(confirmRow('Stop this session? The harness process ends and the session cannot take more turns.', 'Stop session', 'btn--danger',
            () => { o.confirm = ''; ssAct('stop'); },
            () => { o.confirm = ''; ss.detailSig = ''; ssRenderDetail(); ss.nodes.controls.querySelector('[data-act="stop"]')?.focus(); }));
        } else {
          const x = btn(o.busy === 'stop' ? 'Stopping' : 'Stop session', 'btn--danger');
          x.dataset.act = 'stop';
          x.disabled = !!o.busy;
          x.addEventListener('click', () => { o.confirm = 'stop'; ss.detailSig = ''; ssRenderDetail(); ss.nodes.controls.querySelector('.op-confirm .btn')?.focus(); });
          box.push(x);
        }
      }
    }
    N.controls.replaceChildren(...box);
    if (o.msg) {
      const m = el('p', o.bad ? 'job-error' : 'job-note', o.msg);
      m.setAttribute('role', o.bad ? 'alert' : 'status');
      N.controls.appendChild(m);
    }
    // Sending needs control; with nobody holding it, Send claims first.
    N.sendBox.hidden = ended;
    N.sendBtn.disabled = o.busy === 'send' || working || ss.stopped;
    N.sendBtn.textContent = o.busy === 'send' ? 'Sending' : working ? 'Wait for the current turn' : mine ? 'Send' : 'Take control and send';

    // A completed isolated session offers its changes; paths are never shown.
    const canDiff = s && s.isolated && !working;
    if (canDiff) {
      if (!o.diff) { o.diff = diffPanel(ss.fetchFn, o.id, 'for this session'); }
      if (!N.diff.contains(o.diff.node)) N.diff.replaceChildren(el('h4', 'ss-sub', 'Changes in the isolated copy'), o.diff.node);
    } else {
      N.diff.replaceChildren();
      if (s && s.mode === 'isolated' && working) N.diff.appendChild(el('p', 'hint', 'Changes can be reviewed once the current turn finishes.'));
    }
    if (focusAct) N.controls.querySelector('[data-act="' + focusAct + '"]')?.focus({ preventScroll: true });
  }

  const ACT_TEXT = { claim: 'take control', release: 'release control', interrupt: 'interrupt the turn', stop: 'stop the session', send: 'send the prompt', approve: 'answer the approval' };

  // Returns true when the action was accepted.
  async function ssAct(action, extra) {
    const o = ss.obs;
    if (!o || o.busy || ss.stopped) return false;
    const N = ss.nodes;
    let text = '';
    if (action === 'send') {
      text = N.sendText.value;
      if (!text.trim()) { N.sendMsg.textContent = 'Enter a prompt to send.'; N.sendText.focus(); return false; }
      // Send needs control. Claim first when this tab does not hold it.
      if (!ss.ctl[o.id]) {
        const ok = await ssAct('claim');
        if (!ok) { N.sendMsg.textContent = 'The prompt was not sent: this tab could not take control.'; return false; }
      }
    }
    const args = { id: o.id };
    if (action !== 'claim') args.controller = ss.ctl[o.id] || '';
    if (action === 'send') {
      args.prompt = text;
      const sig = JSON.stringify([o.id, text]);
      if (sig !== o.keySig || !o.key) { o.key = Ops.key(); o.keySig = sig; }
      args.key = o.key;
    }
    if (extra) Object.assign(args, extra);
    o.busy = action;
    o.msg = '';
    if (action === 'send') N.sendMsg.textContent = '';
    ssRenderDetail();
    try {
      const data = await post(ss.fetchFn, 'session', action, args);
      if (ss.obs !== o) return true;
      if (action === 'claim') {
        if (!validToken(str(data.controller))) throw Object.assign(new Error('no controller'), { status: 200 });
        ss.ctl[o.id] = str(data.controller);
        ssSave();
      } else if (action === 'release') {
        delete ss.ctl[o.id];
        ssSave();
      }
      const s = cleanSession(data.session);
      if (s) o.session = s;
      if (action === 'approve') o.resolved.add(args.approval);
      if (action === 'send') {
        o.key = '';
        o.keySig = '';
        N.sendText.value = '';
        ss.drafts.delete(o.id);
        N.sendMsg.textContent = 'Sent.';
        if (o.session) o.session.status = 'busy';
        if (!o.attached) ssAttach();
      }
      o.msg = action === 'stop' ? 'Stop requested.' : action === 'interrupt' ? 'Interrupt requested.' : action === 'claim' ? 'This tab now holds control. Another client can take it once the gateway’s lease lapses.' : '';
      o.bad = false;
      if (action !== 'claim') ssLoadList();
      if (action === 'stop' || action === 'interrupt') ssGet();
      return true;
    } catch (err) {
      if (ss.obs !== o) return false;
      const k = kindOf(err);
      if (k === 'auth') { ssHalt(); return false; }
      if (action === 'send' && err && err.status) { o.key = ''; o.keySig = ''; }
      if (k === 'control') { delete ss.ctl[o.id]; ssSave(); }
      const msg = errorText(err, ACT_TEXT[action] || 'do that');
      if (action === 'send') N.sendMsg.textContent = msg;
      else { o.msg = msg; o.bad = true; }
      if (k === 'conflict' || k === 'control') ssGet();
      return false;
    } finally {
      if (ss.obs === o) o.busy = '';
      ss.detailSig = '';
      ssRenderDetail();
    }
  }

  // ----- runs on several targets: each child reports on its own -----

  function ssTrackGroup(g) {
    const have = ss.groups.get(g.id);
    if (have) { have.group = g; have.loaded = true; }
    else { const rec = newGroupRec(g); rec.loaded = true; ss.groups.set(g.id, rec); }
    while (ss.groups.size > MAX_GROUPS) ss.groups.delete(ss.groups.keys().next().value);
    ssSave();
  }

  // Events long-poll with a wait; results follow each batch so every child's
  // status, answer and usage stay current.
  async function ssGroupLoop(id) {
    const rec = ss.groups.get(id);
    if (!rec || rec.loop || ss.stopped) return;
    rec.loop = true;
    const viewing = () => ss.selected && ss.selected.kind === 'group' && ss.selected.id === id && ss.groups.get(id) === rec && !ss.stopped;
    try {
      while (viewing()) {
        if (document.visibilityState !== 'visible') return;
        const ac = new AbortController();
        rec.ac = ac;
        try {
          let full = false;
          if (!rec.done) {
            // Sequence numbers are gateway-wide, so one cursor covers every child.
            const ev = await post(ss.fetchFn, 'fanout', 'events', { id, after: rec.cursor, wait_ms: rec.loaded ? GROUP_WAIT_MS : 0, limit: 200 }, ac.signal);
            if (!viewing()) return;
            if (ev.gap === true) rec.gap = true;
            const batch = Array.isArray(ev.events) ? ev.events : [];
            full = batch.length >= 200;
            for (const raw of batch) {
              const e = cleanEvent(raw);
              if (!e || e.seq <= rec.cursor) continue;
              const key = e.turn || 'run';
              if (!rec.events.has(key)) rec.events.set(key, []);
              const list = rec.events.get(key);
              list.push(e);
              if (list.length > MAX_EVENTS) list.splice(0, list.length - MAX_EVENTS);
            }
            const next = seqOf(ev.next);
            if (next != null) rec.cursor = Math.max(rec.cursor, next);
            // A full page may hide more finished events; read on before stopping.
            if (ev.done === true && !full) rec.done = true;
          }
          const data = await post(ss.fetchFn, 'fanout', 'results', { id }, ac.signal);
          if (!viewing()) return;
          const g = cleanGroup(data.group);
          if (g) rec.group = g;
          rec.loaded = true;
          rec.fails = 0;
          rec.msg = '';
          if (!groupLive(rec.group) && !full) rec.done = true;
          ssRender();
          if (rec.done) return;
        } catch (err) {
          const k = kindOf(err);
          if (k === 'abort') return;
          if (k === 'auth') { ssHalt(); return; }
          if (k === 'missing') { rec.msg = 'This run is no longer in this workspace.'; rec.done = true; ssRender(); return; }
          rec.fails++;
          if (rec.fails >= MAX_FAILS) { rec.msg = errorText(err, 'read the run') + ' Select the run again to retry.'; ssRender(); return; }
          rec.msg = errorText(err, 'read the run') + ' Retrying.';
          ssRender();
          await sleep(Math.min(1000 * 2 ** rec.fails, 15000), ac.signal);
        }
      }
    } finally {
      rec.loop = false;
      rec.ac = null;
    }
  }

  function childEvents(rec, turnId) {
    const list = (rec.events.get(turnId) || []).slice().sort((a, b) => a.seq - b.seq);
    // Join consecutive output deltas into one entry per run of output.
    const out = [];
    for (const e of list) {
      const prev = out[out.length - 1];
      if (e.type === 'delta' && prev && prev.type === 'delta') prev.text += e.text;
      else out.push(Object.assign({}, e));
    }
    return out;
  }

  function ssRenderGroup() {
    const N = ss.nodes;
    const rec = ss.groups.get(ss.selected.id);
    if (!rec) { N.head.replaceChildren(el('p', 'empty', 'This run is not tracked in this tab.')); N.results.replaceChildren(); return; }
    const g = rec.group;
    const kids = g.children;
    const fin = kids.filter((c) => !turnLive(c.status)).length;
    const evCount = Array.from(rec.events.values()).reduce((a, l) => a + l.length, 0);
    const sig = JSON.stringify([g, rec.msg, rec.loaded, rec.gap, evCount]);
    if (sig === ss.detailSig) return;
    ss.detailSig = sig;
    const focusKey = N.results.contains(document.activeElement) ? document.activeElement.dataset.key : null;

    const st = runState(g.status);
    const h = el('h3', 'ss-h', 'Run on ' + (kids.length ? kids.length + ' targets' : 'several targets'));
    const head = el('div', 'job-detail-head');
    head.append(h, el('p', 'chip ' + (rec.loaded && g.status ? st.tone : 'chip--cool'), !rec.loaded ? 'Checking' : g.status ? st.text : 'Waiting for results'));
    const meta = el('dl', 'job-dl');
    meta.append(el('dt', null, 'Run'), el('dd', 'measured', g.id));
    const prog = el('div', 'ss-group-progress');
    if (kids.length) {
      const bar = el('progress');
      bar.max = kids.length;
      bar.value = fin;
      bar.id = 'ss-group-bar';
      const lab = el('label', 'ss-progress', fin + ' of ' + kids.length + ' targets finished');
      lab.htmlFor = 'ss-group-bar';
      prog.append(lab, bar);
    }
    N.head.replaceChildren(head, meta, prog);
    if (rec.msg) N.head.appendChild(el('p', 'job-error', rec.msg));
    if (rec.gap) N.head.appendChild(el('p', 'notice-inline', 'Some events expired before this tab read them.'));

    for (const d of N.results.querySelectorAll('details[data-key]')) { if (d.open) rec.open.add(d.dataset.key); else rec.open.delete(d.dataset.key); }
    const ul = el('ul', 'ss-result-list');
    ul.setAttribute('aria-label', 'Results by target');
    const current = new Set(kids.map((c) => c.id));
    kids.forEach((c, i) => {
      const cst = runState(c.status);
      const li = el('li', 'ss-result');
      const hid = 'ss-child-' + i;
      const top = el('div', 'ss-result-head');
      const name = el('h4', 'ss-result-target measured', c.target || 'unlabeled target');
      name.id = hid;
      li.setAttribute('aria-labelledby', hid);
      top.append(name, el('span', 'chip ' + cst.tone, cst.text));
      li.appendChild(top);
      const facts = el('dl', 'job-dl');
      const add = (k, v) => { if (v) facts.append(el('dt', null, k), el('dd', 'measured', v)); };
      add('Model', c.model);
      add('Elapsed', fmtElapsed(c.elapsed));
      add('Usage', c.usage ? usageText(c.usage) : turnLive(c.status) ? '' : 'Not reported by the harness');
      if (c.retryOf) add('Retry of', c.retryOf);
      if (facts.children.length) li.appendChild(facts);
      if (c.error) li.appendChild(el('p', 'job-error', c.error));
      if (c.final) {
        const d = el('details', 'ss-final');
        d.dataset.key = 'final:' + c.id;
        d.open = rec.open.has(d.dataset.key);
        const sum = el('summary', null, 'Answer from ' + (c.target || 'this target'));
        sum.dataset.key = 'final:' + c.id;
        d.append(sum, el('p', 'ss-event-text', c.final));
        li.appendChild(d);
      } else if (!turnLive(c.status) && !c.error) {
        li.appendChild(el('p', 'job-note', c.available ? 'The answer is stored but was not included here.' : 'No answer text was returned.'));
      }
      const evs = childEvents(rec, c.id);
      if (evs.length) {
        const d = el('details', 'ss-final');
        d.dataset.key = 'events:' + c.id;
        d.open = rec.open.has(d.dataset.key);
        const sum = el('summary', null, 'Activity from ' + (c.target || 'this target') + ', ' + evs.length + (evs.length === 1 ? ' entry' : ' entries'));
        sum.dataset.key = 'events:' + c.id;
        const ol = el('ol', 'ss-log');
        ol.setAttribute('aria-label', 'Events from ' + (c.target || 'this target') + ', oldest first');
        for (const e of evs) ol.appendChild(eventNode(e));
        d.append(sum, ol);
        li.appendChild(d);
      }
      const tools = el('div', 'ss-result-tools');
      if (c.changed && str(c.status) === 'completed') {
        let p = rec.diffs.get(c.id);
        if (!p) {
          p = diffPanel(ss.fetchFn, c.id, 'from ' + (c.target || 'this target'));
          const b = p.node.querySelector('button');
          if (b) b.dataset.key = 'diff:' + c.id; // focus survives the group's re-render
          rec.diffs.set(c.id, p);
        }
        li.appendChild(p.node);
      }
      if (validId(c.session)) {
        const open = btn('Open session');
        open.dataset.key = 'open:' + c.id;
        open.setAttribute('aria-label', 'Open the session on ' + (c.target || 'this target'));
        open.addEventListener('click', () => ssSelect({ kind: 'session', id: c.session }));
        tools.appendChild(open);
      }
      if (tools.children.length) li.appendChild(tools);
      ul.appendChild(li);
    });
    // Events from attempts a retry replaced stay visible, labeled as earlier attempts.
    for (const [turnId, list] of rec.events) {
      if (turnId === 'run' || current.has(turnId) || !list.length) continue;
      const tgt = list[0].target || 'a target';
      const li = el('li', 'ss-result ss-result--earlier');
      const hid = 'ss-earlier-' + turnId.replace(/[^A-Za-z0-9_-]/g, '');
      const name = el('h4', 'ss-result-target', 'Earlier attempt on ' + tgt);
      name.id = hid;
      li.setAttribute('aria-labelledby', hid);
      const ol = el('ol', 'ss-log');
      for (const e of childEvents(rec, turnId)) ol.appendChild(eventNode(e));
      li.append(name, ol);
      ul.appendChild(li);
    }
    N.results.replaceChildren(kids.length ? ul : el('p', 'empty', rec.loaded ? 'No targets are listed for this run.' : 'Results appear here for each target as it reports.'));
    if (focusKey) N.results.querySelector('[data-key="' + CSS.escape(focusKey) + '"]')?.focus({ preventScroll: true });
  }

  function ssRender() {
    if (!ss.nodes) return;
    ssRenderList();
    ssRenderDetail();
  }

  function ssOnVisible() {
    if (ss.stopped) return;
    ssLoadList();
    if (ss.obs && ss.obs.attached) { ss.obs.gen++; ssEventLoop(ss.obs, ss.obs.gen); }
    if (ss.selected && ss.selected.kind === 'group') ssGroupLoop(ss.selected.id);
  }

  function ssOnHidden() {
    clearTimeout(ss.listTimer);
    if (ss.obs && ss.obs.ac) ss.obs.ac.abort();
    for (const g of ss.groups.values()) if (g.ac) g.ac.abort();
  }

  function sessionsStart(fetchFn) {
    if (ss.started) return;
    const root = document.getElementById('sessions-root');
    if (!root) return;
    ss.started = true;
    ss.root = root;
    ss.fetchFn = fetchFn;
    ssRestore();
    ssBuild();
    const sel = ss.selected;
    ss.selected = null;
    if (sel) ssSelect(sel);
    document.addEventListener('visibilitychange', () => { if (document.visibilityState === 'visible') ssOnVisible(); else ssOnHidden(); });
    window.addEventListener('pagehide', ssOnHidden);
    window.addEventListener('pageshow', (e) => { if (e.persisted) ssOnVisible(); });
    ssRender();
    ssLoadList();
  }

  // ---------- harness readiness and onboarding ----------
  // Readiness comes from the gateway's inspection of each native CLI. Install
  // and sign-in run on this machine, ask first, and are then followed by
  // polling the operation. Operation messages are never shown: sign-in output
  // is where device codes and links appear.

  const OP_TERMINAL = new Set(['ready', 'installed', 'needs-action', 'expired', 'canceled', 'failed']);
  const OP_OK = new Set(['ready', 'installed']);
  const OP_WORDS = { queued: 'queued', installing: 'installing', 'awaiting-user': 'waiting for you to finish signing in', starting: 'starting', running: 'running', 'signing-in': 'signing in' };
  const OP_POLL_MS = 1500;
  const ACTION_TEXT = { install: 'Install', login: 'Sign in', doctor: 'Check again', ensure: 'Make ready' };
  const ACTION_ASK = {
    install: 'Install this harness CLI on this machine? It downloads and runs the vendor’s installer.',
    login: 'Start the harness’s own sign-in? Finish it in the browser or terminal window it opens.',
  };

  const hs = { started: false, fetchFn: null, root: null, nodes: null, list: [], loaded: false, loading: false, err: '', stopped: false, ops: new Map(), confirm: null, sig: '' };

  function cleanHarness(h) {
    if (!h || typeof h !== 'object' || !/^[a-z][a-z0-9-]{0,62}$/.test(str(h.target))) return null;
    return {
      target: str(h.target), kind: str(h.kind), installed: h.installed === true, version: str(h.version).slice(0, 40),
      auth: str(h.auth), model: str(h.model).slice(0, 128), modelState: str(h.model_state), ready: h.ready === true, next: str(h.next_action),
    };
  }

  function putHarness(h) {
    if (!h) return;
    const i = hs.list.findIndex((x) => x.target === h.target);
    if (i >= 0) hs.list[i] = h; else hs.list.push(h);
    ssSetHarnesses(hs.list.slice());
  }

  function authText(a) {
    if (a === 'signed-in') return { text: 'Signed in', tone: 'chip--ok' };
    if (a === 'signed-out') return { text: 'Signed out', tone: 'chip--warn' };
    if (a === 'not-required' || a === 'none') return { text: 'Not needed', tone: '' };
    return { text: 'Not checked', tone: '' };
  }

  function modelText(h) {
    const map = {
      available: ['available to this account', 'chip--ok'],
      unavailable: ['not available to this account', 'chip--bad'],
      'native-default': ['uses the harness default', ''],
      'check-on-start': ['checked when a session starts', ''],
      unknown: ['not checked yet', ''],
    };
    const s = h.modelState.toLowerCase();
    const [word, tone] = map[s] || (s ? [s.replace(/[_-]/g, ' '), ''] : map.unknown);
    return { model: h.model || 'harness default', word, tone };
  }

  function actionsFor(h) {
    const out = [];
    if (!h.installed || h.next === 'install') out.push('install');
    else if (h.auth === 'signed-out' || h.next === 'login') out.push('login');
    out.push('doctor');
    return out;
  }

  function nextStepText(h) {
    if (h.ready) return 'Ready for work';
    switch (h.next) {
      case 'install': return 'Install the CLI';
      case 'login': return 'Sign in with the harness';
      case 'upgrade': return 'Update the CLI to a version the router supports, then check again';
      case 'check-executable': return 'The CLI did not report a version; check the installation';
      case 'native-driver-unavailable': return 'This router build cannot drive this harness natively';
      case 'choose-entitled-model': return 'Choose a model this account can use in the harness profile';
      default: return h.installed ? 'Not ready; check again for details' : 'Install the CLI';
    }
  }

  function hsBuild() {
    const N = {};
    const bar = el('div', 'job-bar');
    N.status = el('p', 'job-status');
    N.status.setAttribute('role', 'status');
    N.refresh = btn('Refresh harnesses');
    N.refresh.addEventListener('click', () => { hs.stopped = false; hs.err = ''; hsLoad(); });
    bar.append(N.status, N.refresh);
    N.table = el('div', 'hs-wrap');
    hs.root.replaceChildren(bar, N.table);
    hs.nodes = N;
  }

  async function hsLoad() {
    if (hs.loading || hs.stopped) return;
    hs.loading = true;
    hsRender();
    try {
      const data = await post(hs.fetchFn, 'harness', 'list', {});
      hs.list = Array.isArray(data.harnesses) ? data.harnesses.map(cleanHarness).filter(Boolean) : [];
      hs.loaded = true;
      hs.err = '';
      ssSetHarnesses(hs.list.slice());
    } catch (err) {
      const k = kindOf(err);
      if (k === 'auth') { hs.stopped = true; hs.err = 'The dashboard session ended. Run harness-router ui for a fresh link.'; }
      else if (k === 'unsupported') { hs.stopped = true; hs.err = 'This gateway does not report harnesses yet. Update harness-router, then reload.'; }
      else hs.err = errorText(err, 'check the harnesses') + (hs.loaded ? ' The last result is kept.' : '');
    } finally {
      hs.loading = false;
      hsRender();
    }
  }

  // Harness requests carry no request key: the onboarding contract has none.
  async function hsRun(target, action) {
    hs.confirm = null;
    const op = { target, action, id: '', status: 'starting', msg: '', bad: false, done: false, timer: null, cancelling: false, fails: 0 };
    hs.ops.set(target, op);
    hsRender();
    try {
      const data = await post(hs.fetchFn, 'harness', action, { target });
      if (hs.ops.get(target) !== op) return;
      if (action === 'doctor') {
        // doctor answers with the harness itself.
        const h = cleanHarness(data);
        if (h) putHarness(h);
        op.status = 'ready';
        op.done = true;
        op.msg = h ? 'Checked just now.' : 'The check returned nothing usable.';
        op.bad = !h;
        hsRender();
        return;
      }
      const h = cleanHarness(data.harness);
      if (h) putHarness(h);
      if (validId(str(data.id)) && str(data.status)) {
        op.id = str(data.id);
        op.status = str(data.status).toLowerCase();
        if (OP_TERMINAL.has(op.status)) hsFinish(op);
        else { hsPoll(op); hsRender(); }
      } else {
        op.status = 'failed';
        hsFinish(op);
      }
    } catch (err) {
      if (hs.ops.get(target) !== op) return;
      op.status = 'failed';
      op.bad = true;
      op.done = true;
      const k = kindOf(err);
      // Onboarding failures never echo server text: it can carry codes or links.
      op.msg = k === 'auth' ? 'The dashboard session ended. Run harness-router ui for a fresh link.'
        : k === 'unsupported' ? 'This gateway does not accept that operation yet.'
          : k === 'conflict' ? 'Another operation is already running for this harness.'
            : 'Could not ' + (ACTION_TEXT[action] || action).toLowerCase() + (k === 'offline' ? ': the gateway did not answer.' : '. Check again for the current state.');
      if (k === 'auth') hs.stopped = true;
      hsRender();
    }
  }

  function hsPoll(op) {
    clearTimeout(op.timer);
    op.timer = setTimeout(async () => {
      if (hs.ops.get(op.target) !== op || hs.stopped) return;
      if (document.visibilityState !== 'visible') { hsPoll(op); return; }
      try {
        const o = await post(hs.fetchFn, 'harness', 'operation', { id: op.id });
        if (hs.ops.get(op.target) !== op) return;
        op.status = str(o.status).toLowerCase() || op.status;
        op.fails = 0;
        const h = cleanHarness(o.harness);
        if (h) putHarness(h);
        if (OP_TERMINAL.has(op.status)) { hsFinish(op); return; }
      } catch (err) {
        const k = kindOf(err);
        if (k === 'auth') { hs.stopped = true; op.msg = 'The dashboard session ended.'; op.bad = true; op.done = true; hsRender(); return; }
        op.fails++;
        if (k === 'missing' || op.fails >= MAX_FAILS) { op.msg = 'Lost track of this operation. Check again to see the harness state.'; op.bad = true; op.done = true; hsRender(); return; }
      }
      hsRender();
      hsPoll(op);
    }, OP_POLL_MS);
  }

  function hsFinish(op) {
    clearTimeout(op.timer);
    op.done = true;
    const ok = OP_OK.has(op.status);
    op.bad = !ok && op.status !== 'needs-action' && op.status !== 'canceled';
    op.msg = ok ? ({ install: 'Installed.', login: 'Signed in.', ensure: 'Ready.' }[op.action] || 'Finished.')
      : op.status === 'needs-action' ? 'Finished, but the harness needs another step. See Readiness.'
        : op.status === 'canceled' ? 'Canceled.'
          : op.status === 'expired' ? 'Timed out before it finished.'
            : (ACTION_TEXT[op.action] || 'The operation') + ' did not finish. Check again for the current state.';
    hsRender();
    hsLoad();
  }

  async function hsCancel(op) {
    if (!op.id || op.cancelling) return;
    op.cancelling = true;
    hsRender();
    try {
      const o = await post(hs.fetchFn, 'harness', 'cancel', { id: op.id });
      op.status = str(o.status).toLowerCase() || op.status;
      if (OP_TERMINAL.has(op.status)) hsFinish(op);
    } catch (err) {
      op.msg = kindOf(err) === 'missing' ? 'It already finished.' : 'Could not cancel. Check again for the current state.';
    }
    op.cancelling = false;
    hsRender();
  }

  function hsRender() {
    const N = hs.nodes;
    if (!N) return;
    const n = hs.list.length;
    const ready = hs.list.filter((h) => h.ready).length;
    N.status.textContent = hs.err || (hs.loading && !hs.loaded ? 'Checking harnesses' : hs.loaded ? ready + ' of ' + n + ' ready' + (hs.loading ? ', checking again' : '') : '');
    N.status.classList.toggle('job-status--bad', !!hs.err);
    N.refresh.disabled = hs.loading;
    const sig = JSON.stringify([hs.loaded, hs.list, hs.confirm, hs.stopped, Array.from(hs.ops.values(), (o) => [o.target, o.action, o.status, o.msg, o.cancelling, o.done])]);
    if (sig === hs.sig) return;
    hs.sig = sig;
    const focusKey = N.table.contains(document.activeElement) ? document.activeElement.dataset.key : null;
    if (!hs.loaded) { N.table.replaceChildren(); return; }
    if (!n) { N.table.replaceChildren(el('p', 'empty', 'The gateway reported no harness targets.')); return; }
    const table = el('table', 'hs-table');
    table.appendChild(el('caption', 'visually-hidden', 'Native harnesses, their sign-in, model access and readiness'));
    const thead = el('thead');
    const hr = el('tr');
    for (const t of ['Target', 'Installed', 'Sign-in', 'Model access', 'Readiness', 'Actions']) { const th = el('th', null, t); th.scope = 'col'; hr.appendChild(th); }
    thead.appendChild(hr);
    const tbody = el('tbody');
    for (const h of hs.list) {
      const tr = el('tr');
      const name = el('th');
      name.scope = 'row';
      name.append(el('span', 'measured', h.target));
      if (h.kind && h.kind !== h.target) name.append(el('span', 'hs-kind', h.kind));
      const inst = el('td', null, h.installed ? (h.version ? 'Version ' + h.version : 'Installed, version unknown') : 'Not installed');
      inst.classList.toggle('cell-dim', !h.installed);
      const au = authText(h.auth);
      const auth = el('td');
      auth.appendChild(el('span', 'chip ' + au.tone, h.installed ? au.text : 'Not checked'));
      const mt = modelText(h);
      const model = el('td');
      model.append(el('span', 'measured hs-model', mt.model), el('span', 'chip ' + mt.tone, mt.word));
      const rd = el('td');
      rd.append(el('span', 'chip ' + (h.ready ? 'chip--ok' : 'chip--warn'), h.ready ? 'Ready' : 'Not ready'), el('p', 'hs-next', nextStepText(h)));
      const act = el('td', 'hs-actions');
      const op = hs.ops.get(h.target);
      const running = op && !op.done;
      if (running) {
        const line = el('p', 'ss-progress');
        line.setAttribute('role', 'status');
        line.textContent = (ACTION_TEXT[op.action] || op.action) + ': ' + (OP_WORDS[op.status] || 'in progress') +
          (op.action === 'login' ? '. Finish signing in in the window the harness opened.' : '.');
        act.appendChild(line);
        if (op.id) {
          const c = btn(op.cancelling ? 'Canceling' : 'Cancel', 'btn--danger');
          c.dataset.key = h.target + ':cancel';
          c.setAttribute('aria-label', 'Cancel ' + (ACTION_TEXT[op.action] || op.action).toLowerCase() + ' for ' + h.target);
          c.disabled = op.cancelling;
          c.addEventListener('click', () => hsCancel(op));
          act.appendChild(c);
        }
      } else if (hs.confirm && hs.confirm.target === h.target) {
        const a = hs.confirm.action;
        act.appendChild(confirmRow(ACTION_ASK[a] || 'Run this operation?', ACTION_TEXT[a] || 'Run', 'btn--primary',
          () => hsRun(h.target, a),
          () => { hs.confirm = null; hsRender(); hs.nodes.table.querySelector('[data-key="' + CSS.escape(h.target + ':' + a) + '"]')?.focus(); }));
      } else {
        const wrap = el('div', 'hs-btns');
        for (const a of actionsFor(h)) {
          const b = btn(ACTION_TEXT[a], a === 'doctor' ? '' : 'btn--primary');
          b.dataset.key = h.target + ':' + a;
          b.setAttribute('aria-label', ACTION_TEXT[a] + ' ' + h.target);
          b.disabled = hs.stopped;
          b.addEventListener('click', () => {
            if (ACTION_ASK[a]) { hs.confirm = { target: h.target, action: a }; hsRender(); hs.nodes.table.querySelector('.op-confirm .btn')?.focus(); }
            else hsRun(h.target, a);
          });
          wrap.appendChild(b);
        }
        act.appendChild(wrap);
      }
      if (op && op.msg) {
        const m = el('p', op.bad ? 'job-error' : 'job-note', op.msg);
        m.setAttribute('role', op.bad ? 'alert' : 'status');
        act.appendChild(m);
      }
      tr.append(name, inst, auth, model, rd, act);
      tbody.appendChild(tr);
    }
    table.append(thead, tbody);
    const wrap = el('div', 'table-wrap');
    wrap.appendChild(table);
    N.table.replaceChildren(wrap);
    if (focusKey) N.table.querySelector('[data-key="' + CSS.escape(focusKey) + '"]')?.focus({ preventScroll: true });
  }

  function harnessStart(fetchFn) {
    if (hs.started) return;
    const root = document.getElementById('harnesses-root');
    if (!root) return;
    hs.started = true;
    hs.root = root;
    hs.fetchFn = fetchFn;
    hsBuild();
    hsRender();
    hsLoad();
    window.addEventListener('pagehide', () => { for (const op of hs.ops.values()) clearTimeout(op.timer); });
    window.addEventListener('pageshow', (e) => { if (e.persisted) for (const op of hs.ops.values()) if (op.id && !op.done) hsPoll(op); });
  }

  window.RouterSessions = Object.freeze({
    start(fetchFn) {
      if (typeof fetchFn !== 'function') return;
      sessionsStart(fetchFn);
      harnessStart(fetchFn);
    },
  });
})();
