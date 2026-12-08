'use strict';
// Image jobs: a workspace list for the console shells (index.html,
// routing.html) and a read-only receipt view for job.html. Every node is built
// with createElement/textContent; no metadata is ever parsed as HTML or used
// as a URL. Only same-origin /api/jobs paths with an encoded job id are fetched.
// Sessions, runs on several targets and harness onboarding live in
// operations.js, which reaches the gateway through window.RouterOps below.
(() => {
  const ACTIVE = new Set(['queued', 'pending', 'submitted', 'accepted', 'running', 'in_progress', 'processing', 'started']);
  const SUCCEEDED = new Set(['succeeded', 'success', 'completed', 'complete', 'done']);
  const FAILED = new Set(['failed', 'error', 'errored']);
  const POLL_MS = 3000;
  const IDLE_POLL_MS = 15000;    // no active jobs: still notice new harness submissions
  const DEEP_POLL_MS = 2000;
  const DEEP_TRIES = 8;          // a freshly submitted job gets ~16s to appear
  const MAX_FAILS = 5;           // consecutive poll failures before polling stops
  const RECEIPT_ROUNDS = 400;    // ~20 minutes of receipt polling, then a manual check
  const MAX_PREVIEW = 64 * 1024 * 1024;
  const MAX_PROMPT = 64 * 1024;
  const PNG_SIG = [0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a];
  const RECEIPT_KEY = 'harness-router-receipt:';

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
    return typeof id === 'string' && id.length > 0 && id.length <= 200 && !/[\u0000-\u001f\u007f]/.test(id);
  }

  function jobPath(id, suffix) {
    return '/api/jobs/' + encodeURIComponent(id) + (suffix || '');
  }

  function statusOf(j) { return str(j && j.status).toLowerCase(); }
  function isActive(j) { return ACTIVE.has(statusOf(j)); }
  function isSucceeded(j) { return SUCCEEDED.has(statusOf(j)); }

  // Honest outcome text: the status the gateway reported, never a percentage.
  function outcome(j) {
    const s = statusOf(j);
    if (s === 'queued' || s === 'pending' || s === 'submitted' || s === 'accepted') return { text: 'Queued, not started yet', tone: 'chip--cool' };
    if (ACTIVE.has(s)) return { text: 'Running, no progress reported', tone: 'chip--cool' };
    if (SUCCEEDED.has(s)) return { text: 'Succeeded', tone: 'chip--ok' };
    if (FAILED.has(s)) return { text: 'Failed', tone: 'chip--bad' };
    if (s === 'cancelling' || s === 'canceling') return { text: 'Canceling', tone: 'chip--warn' };
    if (s === 'cancelled' || s === 'canceled') return { text: 'Canceled', tone: 'chip--warn' };
    if (s === 'expired') return { text: 'Expired', tone: 'chip--warn' };
    if (!s) return { text: 'No status reported', tone: '' };
    return { text: 'Status ' + str(j.status), tone: '' };
  }

  function fmtWhen(v) {
    const s = str(v);
    if (!s) return '';
    const d = new Date(s);
    if (isNaN(d)) return s;
    return d.toLocaleString('en-GB', { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false });
  }

  // media.Job.size is the side of a square image in pixels, never a byte
  // count. The gateway only accepts 1024 or 2048; anything else is not shown.
  const SIDES = new Set([1024, 2048]);
  function fmtDimensions(v) {
    if (typeof v !== 'number' || !SIDES.has(v)) return '';
    return v + ' × ' + v + ' px';
  }

  // A workspace-relative output path, or null. Absolute paths, drive letters,
  // schemes, parent segments and control characters are never shown.
  function safeRelPath(v) {
    const p = str(v);
    if (!p || p.length > 1024) return null;
    if (/[\u0000-\u001f\u007f]/.test(p)) return null;
    if (/^[\\/~]/.test(p) || /^[A-Za-z]:/.test(p) || p.includes(':')) return null;
    if (p.split(/[\\/]/).some((seg) => seg === '..')) return null;
    return p;
  }

  function parseHash() {
    const raw = location.hash.startsWith('#') ? location.hash.slice(1) : location.hash;
    const out = new Map();
    for (const part of raw.split('&')) {
      const i = part.indexOf('=');
      if (i <= 0) continue;
      const k = part.slice(0, i);
      let v = part.slice(i + 1);
      try { v = decodeURIComponent(v); } catch { /* keep raw */ }
      if (!out.has(k)) out.set(k, v);
    }
    return out;
  }

  function writeHashJob(id) {
    const raw = location.hash.startsWith('#') ? location.hash.slice(1) : '';
    const kept = raw.split('&').filter((p) => p && !p.startsWith('job='));
    if (id) kept.push('job=' + encodeURIComponent(id));
    history.replaceState(history.state, '', location.pathname + location.search + (kept.length ? '#' + kept.join('&') : ''));
  }

  function httpError(r) {
    const e = new Error('status ' + r.status);
    e.status = r.status;
    if (r.status === 401) e.unauthorized = true;
    return e;
  }

  async function readJSON(fetchFn, url) {
    const r = await fetchFn(url);
    if (!r.ok) throw httpError(r);
    return r.json();
  }

  // A same-origin JSON POST through the tab's authenticated fetch. The error
  // carries the parsed body so callers can read the gateway's short message.
  async function postJSON(fetchFn, url, body, signal) {
    const r = await fetchFn(url, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body || {}),
      cache: 'no-store',
      signal,
    });
    let data = null;
    try { data = await r.json(); } catch { /* empty or not JSON */ }
    if (!r.ok) {
      const e = httpError(r);
      e.data = data && typeof data === 'object' ? data : null;
      throw e;
    }
    return data && typeof data === 'object' ? data : {};
  }

  // ---------- operations (shared with operations.js and app.js) ----------
  // Every operation goes through one authenticated POST. The body never
  // carries a cwd: the gateway binds the request to the session's workspace.

  const OPS_PATH = '/api/operations';

  // A client request key for one user submission. An automatic resend of the
  // same body reuses it; a changed body gets a new one.
  function requestKey() {
    const c = window.crypto;
    if (c && typeof c.randomUUID === 'function') return c.randomUUID();
    const b = new Uint8Array(16);
    c.getRandomValues(b);
    b[6] = (b[6] & 0x0f) | 0x40;
    b[8] = (b[8] & 0x3f) | 0x80;
    const h = Array.from(b, (x) => x.toString(16).padStart(2, '0')).join('');
    return h.slice(0, 8) + '-' + h.slice(8, 12) + '-' + h.slice(12, 16) + '-' + h.slice(16, 20) + '-' + h.slice(20);
  }

  function opsPost(fetchFn, command, action, args, signal) {
    return postJSON(fetchFn, OPS_PATH, { command, action, arguments: args || {} }, signal);
  }

  // Server text is shown only when it is short, plain prose. Anything that
  // looks like a link, a code or a token is withheld.
  function safeServerText(data) {
    const s = data && typeof data.error === 'string' ? data.error.trim() : '';
    if (!s || s.length > 160) return '';
    if (/[\u0000-\u001f\u007f]/.test(s) || /https?:|www\.|[A-Za-z0-9_-]{20,}|\b[A-Z0-9]{4}-[A-Z0-9]{4}\b/.test(s)) return '';
    return s;
  }

  // A pair of buttons that asks before a consequential action.
  function confirmRow(question, yesText, onYes, onNo) {
    const wrap = el('div', 'op-confirm');
    wrap.setAttribute('role', 'group');
    wrap.setAttribute('aria-label', question);
    const q = el('p', 'op-confirm-q', question);
    const no = btn('Keep as is');
    const yes = btn(yesText, 'btn--danger');
    no.addEventListener('click', onNo);
    yes.addEventListener('click', onYes);
    wrap.append(q, no, yes);
    return wrap;
  }

  // ---------- preview (shared) ----------
  // One preview at a time. A sequence number guards every await, so a late
  // response for a previously selected job is discarded and its URL revoked.

  function makePreview(fetchFn) {
    const p = { jobId: null, url: null, seq: 0, phase: 'idle', msg: '', onChange: null };

    p.reset = (jobId) => {
      p.seq++;
      if (p.url) URL.revokeObjectURL(p.url);
      p.url = null;
      p.jobId = jobId;
      p.phase = 'idle';
      p.msg = '';
    };

    p.load = async () => {
      const id = p.jobId;
      if (!id) return;
      const seq = ++p.seq;
      if (p.url) { URL.revokeObjectURL(p.url); p.url = null; }
      p.phase = 'loading';
      p.onChange && p.onChange();
      let url = null;
      try {
        const r = await fetchFn(jobPath(id, '/preview'));
        if (!r.ok) throw httpError(r);
        const ct = (r.headers.get('Content-Type') || '').toLowerCase();
        if (!ct.startsWith('image/png')) throw new Error('the gateway did not return a PNG');
        const buf = await r.arrayBuffer();
        if (buf.byteLength > MAX_PREVIEW) throw new Error('the image is larger than the preview limit');
        const head = new Uint8Array(buf, 0, Math.min(8, buf.byteLength));
        if (head.length < 8 || PNG_SIG.some((b, i) => head[i] !== b)) throw new Error('the file is not a valid PNG');
        url = URL.createObjectURL(new Blob([buf], { type: 'image/png' }));
        if (seq !== p.seq || id !== p.jobId) { URL.revokeObjectURL(url); return; }
        p.url = url;
        p.phase = 'shown';
      } catch (err) {
        if (url) URL.revokeObjectURL(url);
        if (seq !== p.seq || id !== p.jobId) return;
        p.phase = 'error';
        p.msg = err && err.status === 404 ? 'No image is stored for this job.'
          : err && (err.status === 401 || err.status === 403) ? 'Access to this image was refused (status ' + err.status + ').'
            : 'Could not load the image: ' + (err && err.message ? err.message : 'request failed') + '.';
        if (err && err.unauthorized && p.onUnauthorized) p.onUnauthorized();
      }
      p.onChange && p.onChange();
    };

    p.hide = () => { p.reset(p.jobId); p.onChange && p.onChange(); };
    return p;
  }

  function renderPreview(box, job, preview) {
    box.replaceChildren();
    if (preview.phase === 'shown' && preview.url) {
      const fig = el('figure', 'job-figure');
      const img = el('img', 'job-img');
      img.alt = 'Generated image for job ' + str(job.id);
      img.decoding = 'async';
      img.src = preview.url; // a blob: URL this script created, never metadata
      const hide = btn('Hide image');
      hide.addEventListener('click', () => preview.hide());
      fig.append(img, hide);
      box.appendChild(fig);
      return;
    }
    const show = btn(preview.phase === 'loading' ? 'Loading image' : preview.phase === 'error' ? 'Try the image again' : 'Show image', 'btn--primary');
    show.disabled = preview.phase === 'loading';
    if (preview.phase === 'loading') show.setAttribute('aria-busy', 'true');
    show.addEventListener('click', () => preview.load());
    box.appendChild(show);
    if (preview.phase === 'error') box.appendChild(el('p', 'job-error', preview.msg));
  }

  // ---------- job detail (shared) ----------

  function detailSig(j) {
    return JSON.stringify([j.id, j.status, j.work_type, j.model, j.harness, j.reason, j.artifact, j.size, j.created_at, j.updated_at, j.error]);
  }

  function copyPath(text, note) {
    const done = (msg) => {
      note.textContent = msg;
      clearTimeout(note._t);
      note._t = setTimeout(() => { note.textContent = ''; }, 3000);
    };
    if (navigator.clipboard && navigator.clipboard.writeText) {
      navigator.clipboard.writeText(text).then(() => done('Path copied'), () => done('Copy failed; select the path and copy it'));
    } else {
      done('Copy is unavailable here; select the path and copy it');
    }
  }

  // Builds the info block. Only fields the gateway supplied are listed.
  function renderInfo(box, j, headingTag) {
    box.replaceChildren();
    const head = el('div', 'job-detail-head');
    const h = el(headingTag || 'h3', 'job-detail-title', 'Job ');
    h.tabIndex = -1;
    h.appendChild(el('span', 'measured', str(j.id) || 'without an id'));
    const o = outcome(j);
    head.append(h, el('p', 'chip ' + o.tone, o.text));
    box.appendChild(head);

    const dl = el('dl', 'job-dl');
    const add = (k, v, mono) => {
      if (!v) return;
      dl.append(el('dt', null, k), el('dd', mono ? 'measured' : null, v));
    };
    add('Work type', str(j.work_type), true);
    add('Routing decision', str(j.reason), false);
    add('Generation model', str(j.model), true);
    add('Harness', str(j.harness), true);
    add('Submitted', fmtWhen(j.created_at), true);
    add('Last update', fmtWhen(j.updated_at), true);
    add('Dimensions', fmtDimensions(j.size), true);
    if (dl.children.length) box.appendChild(dl);

    const err = str(j.error);
    if (err) {
      const e = el('div', 'job-error-box');
      e.append(el('p', 'job-error-label', 'Error reported by the job'), el('p', 'job-error', err));
      box.appendChild(e);
    } else if (FAILED.has(statusOf(j))) {
      box.appendChild(el('p', 'job-error', 'The job failed without reporting an error message.'));
    }
    return h;
  }

  function renderOutput(box, j, preview) {
    box.replaceChildren();
    if (!isSucceeded(j)) {
      box.hidden = true;
      return null;
    }
    box.hidden = false;
    const rel = safeRelPath(j.artifact);
    if (rel) {
      const row = el('div', 'job-path');
      row.appendChild(el('p', 'job-path-label', 'Output in the workspace'));
      const code = el('code', 'job-path-text measured', rel);
      const tools = el('div', 'job-path-tools');
      const copy = btn('Copy path');
      const note = el('span', 'job-copy-note');
      note.setAttribute('role', 'status');
      copy.addEventListener('click', () => copyPath(rel, note));
      tools.append(copy, note);
      row.append(code, tools);
      box.appendChild(row);
    } else if (str(j.artifact)) {
      box.appendChild(el('p', 'job-note', 'The output path is withheld because it is not relative to the workspace.'));
    } else {
      box.appendChild(el('p', 'job-note', 'No output path was reported.'));
    }
    const pv = el('div', 'job-preview');
    box.appendChild(pv);
    renderPreview(pv, j, preview);
    return pv;
  }

  // ---------- workspace list mode ----------

  const ws = {
    started: false,
    fetchFn: null,
    root: null,
    jobs: [],
    loaded: false,
    loading: false,
    fails: 0,
    stopped: false,     // polling halted after failures or sign-out; Refresh resumes
    errMsg: '',
    selected: null,
    deep: null,         // { id, tries, focused }
    timer: null,
    lastLoad: 0,        // time of the last finished list request, for resume on return
    listSig: '',
    infoSig: '',
    preview: null,
    nodes: null,
    // Server cursor paging. null until the gateway answers a paged request;
    // false when it refuses query parameters, so the list loads whole.
    paging: null,
    first: [],          // page one, refreshed by every poll
    older: [],          // pages loaded with Load more, kept across polls
    firstNext: '',      // cursor after page one
    olderNext: null,    // cursor after the last older page; '' at the end
    loadingMore: false,
    moreErr: '',
    // Cancel and retry for the selected job. The retry prompt lives in this
    // object only: never in storage, never in the address bar.
    act: null,
    actSig: '',
  };

  const PAGE = 50;

  function cursorOf(data) {
    const c = data && (typeof data.next === 'string' ? data.next : typeof data.next_after === 'string' ? data.next_after : '');
    return c && c.length <= 1024 && !/[\u0000-\u001f\u007f]/.test(c) ? c : '';
  }

  function cleanJobs(data) {
    return data && Array.isArray(data.jobs) ? data.jobs.filter((j) => j && typeof j === 'object' && validId(str(j.id))) : [];
  }

  // Page one wins for any job it lists; older pages fill in behind it.
  function wsMerge() {
    const seen = new Set(ws.first.map((j) => str(j.id)));
    const rest = ws.older.filter((j) => !seen.has(str(j.id)));
    ws.jobs = ws.first.concat(rest);
  }

  function wsMoreCursor() {
    if (!ws.paging) return '';
    return ws.olderNext === null ? ws.firstNext : ws.olderNext;
  }

  function wsBuild() {
    const root = ws.root;
    const bar = el('div', 'job-bar');
    const status = el('p', 'job-status');
    status.setAttribute('role', 'status');
    const refresh = btn('Refresh jobs');
    refresh.addEventListener('click', () => { ws.stopped = false; ws.fails = 0; wsLoad(); });
    bar.append(status, refresh);
    const list = el('div', 'job-list-wrap');
    const more = el('div', 'job-more');
    const moreBtn = btn('Load older jobs');
    const moreNote = el('p', 'job-note');
    moreNote.setAttribute('role', 'status');
    moreBtn.addEventListener('click', wsLoadMore);
    more.append(moreBtn, moreNote);
    more.hidden = true;
    const detail = el('div', 'job-detail');
    detail.setAttribute('aria-live', 'off');
    detail.hidden = true;
    const info = el('div', 'job-info');
    const actions = el('div', 'job-actions');
    const output = el('div', 'job-output');
    detail.append(info, actions, output);
    root.replaceChildren(bar, list, more, detail);
    ws.nodes = { status, refresh, list, more, moreBtn, moreNote, detail, info, actions, output, pv: null, heading: null };
  }

  function wsRenderMore() {
    const N = ws.nodes;
    const cursor = wsMoreCursor();
    N.more.hidden = !ws.loaded || (!cursor && !ws.moreErr);
    N.moreBtn.hidden = !cursor;
    N.moreBtn.disabled = ws.loadingMore;
    N.moreBtn.textContent = ws.loadingMore ? 'Loading older jobs' : 'Load older jobs';
    if (ws.loadingMore) N.moreBtn.setAttribute('aria-busy', 'true'); else N.moreBtn.removeAttribute('aria-busy');
    N.moreNote.textContent = ws.moreErr;
    N.moreNote.classList.toggle('job-error', !!ws.moreErr);
  }

  async function wsLoadMore() {
    const cursor = wsMoreCursor();
    if (!cursor || ws.loadingMore) return;
    ws.loadingMore = true;
    ws.moreErr = '';
    wsRenderMore();
    try {
      const data = await readJSON(ws.fetchFn, '/api/jobs?limit=' + PAGE + '&after=' + encodeURIComponent(cursor));
      const have = new Set(ws.older.map((j) => str(j.id)));
      for (const j of cleanJobs(data)) if (!have.has(str(j.id))) ws.older.push(j);
      ws.olderNext = cursorOf(data);
      wsMerge();
    } catch (err) {
      if (err && err.unauthorized) { ws.stopped = true; ws.errMsg = 'The session ended; open a fresh signed link to see jobs.'; }
      else ws.moreErr = 'Could not load older jobs (' + (err && err.message ? err.message : 'request failed') + '). The jobs above are kept.';
    } finally {
      ws.loadingMore = false;
      wsRender();
    }
  }

  // ----- cancel and retry -----
  // Both use the workspace job routes: POST /api/jobs/{id}/cancel with {} and
  // POST /api/jobs/{id}/retry with {idempotency_key, prompt}. The gateway keeps
  // no prompt, so a retry always asks for the original one. A changed prompt is
  // a new request and gets a new key; an unanswered request keeps its key so an
  // identical resend cannot queue a second job.

  const RETRYABLE = new Set(['failed', 'error', 'errored', 'cancelled', 'canceled', 'expired']);

  function wsActReset(id) {
    ws.act = { id, phase: 'idle', confirm: false, prompt: '', key: '', keyFor: null, msg: '', bad: false, invalid: false };
    ws.actSig = '';
  }

  function jobErrorText(err, what) {
    if (!err) return 'Could not ' + what + '.';
    if (err.unauthorized) return 'The dashboard session ended. Run harness-router ui for a fresh link, then try again.';
    const said = safeServerText(err.data);
    switch (err.status) {
      case 403: return 'Could not ' + what + ': only this workspace’s dashboard can change its jobs.';
      case 404: return 'Could not ' + what + ': the job is no longer in this workspace.';
      case 409: return what === 'retry the job'
        ? 'The retry was refused. The prompt must match the job’s original prompt exactly, and the job must have failed, been canceled or expired.'
        : 'Could not ' + what + ': the job already finished or changed state. Refresh to see it.';
      case 429: return 'Could not ' + what + ': the image queue is full. Try again shortly.';
      case 400: return 'Could not ' + what + (said ? ': ' + said.replace(/\.$/, '') : ': the request was invalid') + '.';
      case 503: return 'Could not ' + what + ': image jobs are unavailable on this gateway right now.';
      default: return err.status ? 'Could not ' + what + ' (status ' + err.status + ').' : 'Could not ' + what + ': the gateway did not answer.';
    }
  }

  function wsRenderActions() {
    const N = ws.nodes;
    const j = wsSelectedJob();
    if (!j) { N.actions.replaceChildren(); N.actions.hidden = true; ws.actSig = ''; return; }
    if (!ws.act || ws.act.id !== ws.selected) wsActReset(ws.selected);
    const a = ws.act;
    const canCancel = isActive(j);
    const canRetry = RETRYABLE.has(statusOf(j));
    const sig = JSON.stringify([ws.selected, canCancel, canRetry, a.phase, a.confirm, a.msg, a.bad, a.invalid]);
    if (sig === ws.actSig) return;
    ws.actSig = sig;
    const hadFocus = N.actions.contains(document.activeElement) ? document.activeElement.dataset.act || '' : '';
    N.actions.hidden = !canCancel && !canRetry && !a.msg;
    const box = [];
    const busy = a.phase === 'sending';
    if (canCancel) {
      if (a.confirm) {
        box.push(confirmRow('Cancel this job? Work already done for it is discarded.', 'Cancel job',
          () => wsCancelJob(), () => { a.confirm = false; wsRenderActions(); ws.nodes.actions.querySelector('[data-act="cancel"]')?.focus(); }));
      } else {
        const b = btn(busy ? 'Canceling' : 'Cancel job', 'btn--danger');
        b.dataset.act = 'cancel';
        b.disabled = busy;
        b.addEventListener('click', () => { a.confirm = true; a.msg = ''; wsRenderActions(); ws.nodes.actions.querySelector('.op-confirm .btn')?.focus(); });
        box.push(b);
      }
    }
    if (canRetry) {
      const form = el('form', 'job-retry');
      form.noValidate = true;
      const f = el('div', 'field');
      const id = 'job-retry-prompt';
      const lab = el('label', null, 'Original prompt');
      lab.htmlFor = id;
      const ta = el('textarea', 'in-mono');
      ta.id = id;
      ta.rows = 3;
      ta.maxLength = MAX_PROMPT;
      ta.spellcheck = false;
      ta.required = true;
      ta.value = a.prompt;
      ta.dataset.act = 'prompt';
      ta.setAttribute('aria-describedby', id + '-hint' + (a.invalid ? ' ' + id + '-err' : ''));
      if (a.invalid) ta.setAttribute('aria-invalid', 'true');
      ta.addEventListener('input', () => {
        a.prompt = ta.value;
        if (a.invalid && ta.value.trim()) { a.invalid = false; a.msg = ''; ta.removeAttribute('aria-invalid'); }
      });
      const hint = el('p', 'hint', 'The gateway does not keep prompts. Enter the prompt exactly as it was first submitted; a different prompt is refused.');
      hint.id = id + '-hint';
      f.append(lab, ta, hint);
      if (a.invalid) {
        const e = el('p', 'job-error', 'Enter the original prompt to retry.');
        e.id = id + '-err';
        f.appendChild(e);
      }
      const r = btn(busy ? 'Retrying' : 'Retry job', 'btn--primary');
      r.type = 'submit';
      r.dataset.act = 'retry';
      r.disabled = busy;
      form.append(f, r);
      form.addEventListener('submit', (e) => { e.preventDefault(); wsRetryJob(); });
      box.push(form);
    }
    if (a.msg && !a.invalid) {
      const p = el('p', a.bad ? 'job-error' : 'job-note', a.msg);
      p.setAttribute('role', a.bad ? 'alert' : 'status');
      box.push(p);
    }
    N.actions.replaceChildren(...box);
    if (hadFocus) N.actions.querySelector('[data-act="' + hadFocus + '"]')?.focus({ preventScroll: true });
  }

  async function wsCancelJob() {
    const a = ws.act;
    const id = ws.selected;
    if (!id || !a || a.phase === 'sending') return;
    a.confirm = false;
    a.phase = 'sending';
    a.msg = '';
    wsRenderActions();
    try {
      await postJSON(ws.fetchFn, jobPath(id, '/cancel'), {});
      if (ws.act !== a) return;
      a.msg = 'Cancel requested. The status updates on the next refresh.';
      a.bad = false;
    } catch (err) {
      if (ws.act !== a) return;
      a.msg = jobErrorText(err, 'cancel the job');
      a.bad = true;
      if (err && err.unauthorized) { ws.stopped = true; ws.errMsg = 'The session ended; open a fresh signed link to see jobs.'; }
    } finally {
      if (ws.act === a) a.phase = 'idle';
      wsRenderActions();
      if (!ws.loading) wsLoad();
    }
  }

  async function wsRetryJob() {
    const a = ws.act;
    const id = ws.selected;
    if (!id || !a || a.phase === 'sending') return;
    const prompt = a.prompt;
    if (!prompt.trim()) {
      a.invalid = true;
      a.msg = 'Enter the original prompt to retry.';
      a.bad = true;
      wsRenderActions();
      ws.nodes.actions.querySelector('textarea')?.focus();
      return;
    }
    a.phase = 'sending';
    a.msg = '';
    a.invalid = false;
    if (a.key && a.keyFor !== prompt) a.key = ''; // a changed prompt is a new request
    if (!a.key) { a.key = requestKey(); a.keyFor = prompt; }
    wsRenderActions();
    try {
      const data = await postJSON(ws.fetchFn, jobPath(id, '/retry'), { idempotency_key: a.key, prompt });
      if (ws.act !== a) return;
      a.key = '';
      a.keyFor = null;
      a.prompt = '';
      const next = validId(str(data.id)) ? str(data.id) : data.job && validId(str(data.job.id)) ? str(data.job.id) : '';
      a.msg = next && next !== id ? 'Retried as a new job. It is selected below once it appears.' : 'Retry queued. The status updates on the next refresh.';
      a.bad = false;
      if (next && next !== id) {
        ws.deep = { id: next, tries: 0, found: false, focused: false };
        wsSelect(next, false);
      }
    } catch (err) {
      if (ws.act !== a) return;
      // No answer may mean the retry happened: keep the key for an identical resend.
      if (err && err.status) { a.key = ''; a.keyFor = null; }
      a.msg = jobErrorText(err, 'retry the job');
      a.bad = true;
      if (err && err.unauthorized) { ws.stopped = true; ws.errMsg = 'The session ended; open a fresh signed link to see jobs.'; }
    } finally {
      if (ws.act === a) a.phase = 'idle';
      wsRenderActions();
      if (!ws.loading) wsLoad();
    }
  }

  function wsStatusText() {
    if (ws.loading && !ws.loaded) return 'Loading jobs';
    if (ws.errMsg) return ws.errMsg;
    if (!ws.loaded) return '';
    const active = ws.jobs.filter(isActive).length;
    const n = ws.jobs.length;
    return n + (n === 1 ? ' job' : ' jobs') + (wsMoreCursor() ? ' shown, older jobs below' : '') + (active ? ', ' + active + ' in progress' : '') +
      (ws.stopped ? '' : ', refreshing while this tab is visible');
  }

  function wsRender() {
    const N = ws.nodes;
    N.status.textContent = wsStatusText();
    N.status.classList.toggle('job-status--bad', !!ws.errMsg);
    N.refresh.disabled = ws.loading;
    N.refresh.textContent = ws.loading ? 'Refreshing' : 'Refresh jobs';
    if (ws.loading) N.refresh.setAttribute('aria-busy', 'true'); else N.refresh.removeAttribute('aria-busy');
    wsRenderList();
    wsRenderMore();
    wsRenderDetail();
    wsRenderActions();
  }

  function wsRenderList() {
    const N = ws.nodes;
    const sig = JSON.stringify([ws.loaded, ws.selected, ws.jobs.map((j) => [j.id, j.status, j.work_type, j.updated_at, j.created_at])]);
    if (sig === ws.listSig) return;
    ws.listSig = sig;
    const active = document.activeElement;
    const focusId = active && N.list.contains(active) ? active.dataset.jobId : null;
    if (!ws.loaded) {
      N.list.replaceChildren();
      return;
    }
    if (!ws.jobs.length) {
      N.list.replaceChildren(el('p', 'empty', 'No image jobs in this workspace yet. Jobs appear here once a harness submits one.'));
      return;
    }
    const ul = el('ul', 'job-list');
    for (const j of ws.jobs) {
      const id = str(j.id);
      if (!id) continue;
      const li = el('li', 'job-item');
      const b = el('button', 'job-row');
      b.type = 'button';
      b.dataset.jobId = id;
      b.setAttribute('aria-pressed', String(ws.selected === id));
      const o = outcome(j);
      const name = el('span', 'job-row-name', str(j.work_type) || 'Image job');
      const when = el('span', 'job-row-when measured', fmtWhen(j.updated_at || j.created_at));
      const chip = el('span', 'chip ' + o.tone, o.text);
      b.append(name, chip, when);
      li.appendChild(b);
      ul.appendChild(li);
    }
    N.list.replaceChildren(ul);
    if (focusId) {
      for (const b of ul.querySelectorAll('.job-row')) {
        if (b.dataset.jobId === focusId) { b.focus({ preventScroll: true }); break; }
      }
    }
  }

  function wsSelectedJob() {
    return ws.selected ? ws.jobs.find((j) => str(j.id) === ws.selected) || null : null;
  }

  function wsRenderDetail() {
    const N = ws.nodes;
    if (!ws.selected) {
      N.detail.hidden = true;
      ws.infoSig = '';
      return;
    }
    const j = wsSelectedJob();
    N.detail.hidden = false;
    if (!j) {
      const deepWait = ws.deep && ws.deep.id === ws.selected && ws.deep.tries < DEEP_TRIES && !ws.stopped;
      const sig = 'missing:' + ws.selected + ':' + (deepWait ? 'wait' : ws.loaded ? 'gone' : 'load');
      if (sig === ws.infoSig) return;
      ws.infoSig = sig;
      N.output.replaceChildren();
      N.output.hidden = true;
      N.info.replaceChildren(el('p', 'empty', deepWait
        ? 'Looking for the linked job; a newly submitted job can take a few seconds to appear.'
        : ws.loaded ? 'The linked job is not listed in this workspace. It may belong to another workspace or have been removed.'
          : 'Loading the linked job.'));
      return;
    }
    const sig = detailSig(j);
    if (sig === ws.infoSig) return; // unchanged: keep text selection and the open preview
    ws.infoSig = sig;
    N.heading = renderInfo(N.info, j, 'h3');
    N.pv = renderOutput(N.output, j, ws.preview);
  }

  function wsSelect(id, fromHash) {
    if (id === ws.selected) return;
    const keep = ws.act && ws.act.msg && !ws.act.bad ? ws.act.msg : '';
    ws.selected = id;
    ws.preview.reset(id);
    ws.infoSig = '';
    wsActReset(id);
    if (keep) ws.act.msg = keep;
    if (!fromHash) writeHashJob(id);
    wsRender();
  }

  // The delay before the next list request, or 0 when none is due.
  function wsDelay() {
    if (ws.stopped) return 0;
    if (ws.deep && !ws.deep.found && ws.deep.tries < DEEP_TRIES) return DEEP_POLL_MS;
    if (ws.fails > 0) return POLL_MS * ws.fails;
    if (ws.jobs.some((j) => isActive(j) || statusOf(j) === 'cancelling')) return POLL_MS;
    return ws.loaded ? IDLE_POLL_MS : 0;
  }

  function wsCancel() {
    clearTimeout(ws.timer);
    ws.timer = null;
  }

  // A timer set while visible re-checks visibility when it fires, so a tab
  // hidden in between never sends a request from it.
  function wsTick() {
    ws.timer = null;
    if (ws.stopped || document.visibilityState !== 'visible') return;
    wsLoad();
  }

  function wsSchedule(wait) {
    wsCancel();
    if (document.visibilityState !== 'visible') return;
    const d = wait != null ? wait : wsDelay();
    if (d > 0) ws.timer = setTimeout(wsTick, d);
  }

  // Back on screen: load now if the next request is already overdue,
  // otherwise wait out only the remainder.
  function wsResume() {
    if (ws.loading || ws.stopped || document.visibilityState !== 'visible') return;
    const d = wsDelay();
    if (!d) return;
    const left = d - (Date.now() - ws.lastLoad);
    if (left <= 0) wsLoad(); else wsSchedule(left);
  }

  function wsFocusDeep() {
    const d = ws.deep;
    if (!d || d.focused || !d.found) return;
    d.focused = true;
    ws.root.closest('section')?.scrollIntoView({ block: 'start' });
    ws.nodes.heading?.focus({ preventScroll: true });
  }

  async function wsLoad() {
    if (ws.loading) return;
    wsCancel();
    ws.loading = true;
    wsRender();
    try {
      let data;
      if (ws.paging === false) {
        data = await readJSON(ws.fetchFn, '/api/jobs');
      } else {
        try {
          data = await readJSON(ws.fetchFn, '/api/jobs?limit=' + PAGE);
          ws.paging = true;
        } catch (err) {
          // A gateway without paging refuses any query with 400: load whole.
          if (!(err && err.status === 400) || ws.paging === true) throw err;
          ws.paging = false;
          data = await readJSON(ws.fetchFn, '/api/jobs');
        }
      }
      const list = cleanJobs(data);
      // With older pages loaded, a job pushed off page one by a newer job
      // moves to the front of the older pages instead of vanishing.
      if (ws.older.length || ws.olderNext !== null) {
        const now = new Set(list.map((j) => str(j.id)));
        const have = new Set(ws.older.map((j) => str(j.id)));
        const slipped = ws.first.filter((j) => !now.has(str(j.id)) && !have.has(str(j.id)));
        if (slipped.length) ws.older = slipped.concat(ws.older);
      }
      ws.first = list;
      ws.firstNext = ws.paging ? cursorOf(data) : '';
      if (!ws.firstNext) { ws.older = []; ws.olderNext = null; }
      wsMerge();
      ws.loaded = true;
      ws.fails = 0;
      ws.errMsg = '';
      if (ws.deep && !ws.deep.found) {
        ws.deep.tries++;
        if (list.some((j) => str(j.id) === ws.deep.id)) ws.deep.found = true;
      }
      const sel = wsSelectedJob();
      if (ws.selected && !sel && ws.preview.jobId === ws.selected) ws.preview.reset(ws.selected);
      else if (sel && !isSucceeded(sel) && ws.preview.url) ws.preview.reset(ws.selected);
    } catch (err) {
      if (err && err.unauthorized) {
        ws.stopped = true;
        ws.errMsg = 'The session ended; open a fresh signed link to see jobs.';
      } else if (err && err.status === 404) {
        ws.stopped = true;
        ws.loaded = true;
        ws.jobs = [];
        ws.errMsg = 'This gateway does not serve image jobs, or no workspace is bound.';
      } else if (err && (err.status === 409 || err.status === 410)) {
        ws.stopped = true;
        ws.errMsg = 'The workspace is no longer available to this gateway. Restart the gateway in the workspace, then refresh.';
      } else {
        ws.fails++;
        if (ws.fails >= MAX_FAILS) ws.stopped = true;
        ws.errMsg = 'Could not load jobs (' + (err && err.message ? err.message : 'request failed') + ').' +
          (ws.stopped ? ' Automatic refresh stopped; use Refresh jobs to try again.' : ' Retrying.') +
          (ws.loaded ? ' The last list is kept.' : '');
      }
    } finally {
      ws.loading = false;
      ws.lastLoad = Date.now();
      wsRender();
      wsFocusDeep();
      wsSchedule();
    }
  }

  function wsReadHash() {
    const id = parseHash().get('job');
    if (!id || !validId(id)) return;
    ws.deep = { id, tries: 0, found: ws.jobs.some((j) => str(j.id) === id), focused: false };
    wsSelect(id, true);
    if (ws.deep.found) wsFocusDeep();
    else if (ws.loaded && !ws.loading) wsLoad();
  }

  function start(fetchFn) {
    if (ws.started || typeof fetchFn !== 'function') return;
    const root = document.getElementById('workspace-jobs-list');
    if (!root) return;
    ws.started = true;
    ws.root = root;
    ws.fetchFn = fetchFn;
    ws.preview = makePreview(fetchFn);
    ws.preview.onChange = () => { if (ws.nodes.pv) { const j = wsSelectedJob(); if (j) renderPreview(ws.nodes.pv, j, ws.preview); } };
    ws.preview.onUnauthorized = () => { ws.stopped = true; ws.errMsg = 'The session ended; open a fresh signed link to see jobs.'; wsRender(); };
    wsBuild();
    root.addEventListener('click', (e) => {
      const b = e.target.closest('.job-row');
      if (b && root.contains(b)) wsSelect(b.dataset.jobId, false);
    });
    window.addEventListener('hashchange', wsReadHash);
    document.addEventListener('visibilitychange', () => {
      if (document.visibilityState === 'visible') wsResume();
      else wsCancel();
    });
    window.addEventListener('pagehide', () => { wsCancel(); ws.preview.reset(null); });
    // Restored from the back/forward cache: timers were cancelled on pagehide.
    window.addEventListener('pageshow', (e) => { if (e.persisted) wsResume(); });
    wsReadHash();
    wsRender();
    wsLoad();
  }

  window.RouterJobs = Object.freeze({ start });
  window.RouterOps = Object.freeze({
    post: (fetchFn, command, action, args, signal) => opsPost(fetchFn, command, action, args, signal),
    key: requestKey,
  });

  // ---------- receipt mode (job.html only) ----------
  // The receipt is removed from the address bar before any request. It is
  // kept, for reloads only, in sessionStorage under a key bound to its job id,
  // and is sent only as a header on that job's own two endpoints. The receipt
  // view is read-only: it offers no cancel or retry.

  const receiptRoot = document.getElementById('job-receipt-body');
  if (!receiptRoot) return;

  const rc = { seq: 0, timer: null, preview: null, infoSig: '', nodes: null };

  function receiptScrub() {
    const h = parseHash();
    const id = h.get('job') || '';
    const supplied = h.has('receipt');
    let receipt = h.get('receipt') || '';
    history.replaceState(null, '', location.pathname + (validId(id) ? '#job=' + encodeURIComponent(id) : ''));
    if (!validId(id)) return { id: '', receipt: '' };
    // The backend token is base64url (no padding) and capped at 16384.
    const okReceipt = (r) => typeof r === 'string' && r.length > 0 && r.length <= 16384 && /^[A-Za-z0-9_-]+$/.test(r);
    if (supplied) {
      // An explicit receipt always replaces the cached one; an invalid or
      // empty one clears it rather than falling back to an older receipt.
      if (!okReceipt(receipt)) receipt = '';
      try {
        if (receipt) sessionStorage.setItem(RECEIPT_KEY + id, receipt);
        else sessionStorage.removeItem(RECEIPT_KEY + id);
      } catch { /* memory only */ }
    } else {
      // Reload of an already scrubbed URL: reuse this tab's receipt for the id.
      receipt = '';
      try { receipt = sessionStorage.getItem(RECEIPT_KEY + id) || ''; } catch { /* none */ }
      if (!okReceipt(receipt)) receipt = '';
    }
    return { id, receipt };
  }

  function receiptScreen(title, body) {
    clearTimeout(rc.timer);
    if (rc.preview) rc.preview.reset(null);
    const box = el('div', 'job-screen');
    box.setAttribute('role', 'alert');
    box.append(el('h2', null, title), el('p', null, body));
    receiptRoot.replaceChildren(box);
    rc.nodes = null;
  }

  function receiptInit() {
    const { id, receipt } = receiptScrub(); // no request happens before this line
    const seq = ++rc.seq;
    clearTimeout(rc.timer);
    rc.infoSig = '';
    if (rc.preview) rc.preview.reset(null);
    if (!id) { receiptScreen('No job in this link', 'This link does not name a job. Open the link from the job notice again.'); return; }
    if (!receipt) { receiptScreen('Receipt missing', 'This link has no receipt for the job, so it cannot be shown. Open the link from the job notice again.'); return; }

    const fetchFn = (url) => fetch(url, { headers: { 'X-Harness-Router-Receipt': receipt }, credentials: 'same-origin', cache: 'no-store' });
    rc.preview = makePreview(fetchFn);
    rc.preview.reset(id);
    rc.preview.onChange = () => { if (rc.nodes && rc.nodes.pv && rc.job) renderPreview(rc.nodes.pv, rc.job, rc.preview); };

    const status = el('p', 'job-status', 'Loading the job');
    status.setAttribute('role', 'status');
    const info = el('div', 'job-info');
    const output = el('div', 'job-output');
    output.hidden = true;
    receiptRoot.replaceChildren(status, info, output);
    rc.nodes = { status, info, output, pv: null };

    let rounds = 0, fails = 0;
    const tick = async () => {
      if (seq !== rc.seq) return;
      rounds++;
      let job;
      try {
        const data = await readJSON(fetchFn, jobPath(id));
        if (seq !== rc.seq) return;
        job = data && typeof data.job === 'object' && data.job ? data.job : data;
        if (!job || typeof job !== 'object') throw new Error('unexpected response');
        fails = 0;
      } catch (err) {
        if (seq !== rc.seq) return;
        const s = err && err.status;
        if (s === 401 || s === 403) { try { sessionStorage.removeItem(RECEIPT_KEY + id); } catch { /* none */ } }
        if (s === 401) return receiptScreen('Receipt not accepted', 'The receipt in this link is invalid or has expired. Ask the harness for a new job link.');
        if (s === 403) return receiptScreen('Receipt expired', 'This receipt has expired or does not cover this job. Ask the harness for a new job link.');
        if (s === 404) return receiptScreen('Job not found', 'No job with this ID exists on this gateway. It may have been removed.');
        fails++;
        status.textContent = 'Could not load the job (' + (err && err.message ? err.message : 'request failed') + ').' +
          (fails >= MAX_FAILS ? ' Reload the page to try again.' : ' Retrying.');
        status.classList.add('job-status--bad');
        if (fails < MAX_FAILS) rc.timer = setTimeout(tick, POLL_MS * fails);
        return;
      }
      if (job.id == null) job.id = id;
      rc.job = job;
      status.classList.remove('job-status--bad');
      const active = isActive(job);
      status.textContent = active
        ? (rounds < RECEIPT_ROUNDS ? 'Checking for updates every few seconds while this tab is visible' : 'Still in progress. Reload the page to check again.')
        : 'Last checked ' + fmtWhen(new Date().toISOString());
      const sig = detailSig(job);
      if (sig !== rc.infoSig) {
        rc.infoSig = sig;
        renderInfo(info, job, 'h2');
        if (!isSucceeded(job)) rc.preview.reset(id);
        rc.nodes.pv = renderOutput(output, job, rc.preview);
      }
      if (active && rounds < RECEIPT_ROUNDS) {
        const again = () => { if (seq === rc.seq) rc.timer = setTimeout(tick, POLL_MS); };
        if (document.visibilityState === 'visible') again();
        else document.addEventListener('visibilitychange', function once() {
          if (document.visibilityState !== 'visible') return;
          document.removeEventListener('visibilitychange', once);
          again();
        });
      }
    };
    tick();
  }

  window.addEventListener('hashchange', () => { if (parseHash().has('receipt') || parseHash().get('job') !== (rc.job && str(rc.job.id))) { rc.job = null; receiptInit(); } });
  window.addEventListener('pagehide', () => { if (rc.preview) rc.preview.reset(null); });
  receiptInit();
})();
