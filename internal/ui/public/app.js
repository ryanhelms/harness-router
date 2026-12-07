'use strict';
(() => {
  const SVG_NS = 'http://www.w3.org/2000/svg';
  const TABLE_CAP = 200;
  const BUCKETS = 12;
  const TOKEN_METRICS = ['total', 'uncached', 'cached', 'output'];

  const state = {
    events: [],            // every matching historical event, newest first
    ids: new Set(),        // ids of events currently held
    pending: [],           // SSE arrivals buffered while a snapshot load is in flight
    pendingIds: new Set(),
    loading: false,
    loaded: false,         // at least one snapshot load succeeded for the current filters
    gen: 0,                // filter generation; stale responses and timers check it
    timeoutMs: 1500,
    dropped: 0,
    root: '',
    exact: false,
    filters: { since: '', until: '', harness: '', tier: '', stage: '', status: '' },
    tokenGroup: 'tier',    // tier | model
    tokenMetric: 'total',  // total | uncached | cached | output
    es: null,
    backoff: 1000,
    expanded: new Set(),   // expanded trace rows
    pathKeys: new Set(),   // known workspace paths, original separators preserved
    treeCollapsed: new Set(),
  };

  const $ = (id) => document.getElementById(id);

  // ---------- helpers ----------

  function fmtInt(n) {
    return Number(n || 0).toLocaleString('en-US');
  }

  function fmtTok(n) {
    if (n >= 1e6) return (n / 1e6).toFixed(n >= 1e7 ? 0 : 1) + 'M';
    if (n >= 1e3) return (n / 1e3).toFixed(n >= 1e4 ? 0 : 1) + 'k';
    return String(Math.round(n));
  }

  function fmtMs(n) {
    if (n == null || isNaN(n)) return 'not timed';
    if (n < 1000) return Math.round(n) + ' ms';
    return (n / 1000).toFixed(1) + ' s';
  }

  function fmtTime(ts) {
    const d = new Date(ts);
    if (isNaN(d)) return String(ts);
    return d.toLocaleTimeString('en-GB', { hour12: false });
  }

  // Compact label for a trace row: the last path segment of the repository
  // root (or, failing that, the working directory). Full paths stay in the
  // expanded detail.
  function workspaceLabel(e) {
    const p = (typeof e.repo_root === 'string' && e.repo_root) ||
      (typeof e.cwd === 'string' && e.cwd) || '';
    if (!p) return '';
    const segs = p.split(/[\\/]/).filter(Boolean);
    return segs.length ? segs[segs.length - 1] : p;
  }

  function cacheHitOf(e) {
    const input = e.input_tokens;
    if (typeof input !== 'number' || input <= 0) return 'unknown';
    const cache = Math.min(e.cache_read_tokens || 0, input);
    return ((cache / input) * 100).toFixed(1) + '%';
  }

  function percentile(values, q) {
    if (!values.length) return null;
    const s = values.slice().sort((a, b) => a - b);
    const idx = (s.length - 1) * q;
    const lo = Math.floor(idx);
    const hi = Math.ceil(idx);
    return s[lo] + (s[hi] - s[lo]) * (idx - lo);
  }

  function niceMax(v) {
    if (v <= 0) return 1;
    const mag = Math.pow(10, Math.floor(Math.log10(v)));
    for (const m of [1, 2, 2.5, 5, 10]) {
      if (v <= m * mag) return m * mag;
    }
    return 10 * mag;
  }

  // Loop-based extent: never Math.min/max(...hugeArray).
  function extent(nums) {
    let min = Infinity, max = -Infinity;
    for (const v of nums) {
      if (v < min) min = v;
      if (v > max) max = v;
    }
    return [min, max];
  }

  function svgEl(tag, attrs, text) {
    const el = document.createElementNS(SVG_NS, tag);
    for (const k in attrs) el.setAttribute(k, attrs[k]);
    if (text != null) el.textContent = text;
    return el;
  }

  function emptyNote(container, msg) {
    container.replaceChildren();
    const p = document.createElement('p');
    p.className = 'empty';
    p.textContent = msg;
    container.appendChild(p);
  }

  function waitingOr(msg) {
    return state.loaded ? msg : 'Waiting for the first load from the gateway.';
  }

  function buildQuery() {
    const p = new URLSearchParams();
    if (state.root) {
      p.set('root', state.root);
      if (state.exact) p.set('exact', '1');
    }
    for (const k of ['since', 'until', 'harness', 'tier', 'stage', 'status']) {
      if (state.filters[k]) p.set(k, state.filters[k]);
    }
    const s = p.toString();
    return s ? '?' + s : '';
  }

  // ---------- URL persistence (never the ticket: it lives in the hash and in memory only) ----------

  function writeURL() {
    const p = new URLSearchParams();
    if (state.root) {
      p.set('root', state.root);
      if (state.exact) p.set('exact', '1');
    }
    for (const k of ['since', 'until', 'harness', 'tier', 'stage', 'status']) {
      if (state.filters[k]) p.set(k, state.filters[k]);
    }
    if (state.tokenGroup !== 'tier') p.set('group', state.tokenGroup);
    if (state.tokenMetric !== 'total') p.set('metric', state.tokenMetric);
    const qs = p.toString();
    history.replaceState(null, '', location.pathname + (qs ? '?' + qs : ''));
  }

  function toLocalInput(iso) {
    if (!iso) return '';
    const d = new Date(iso);
    if (isNaN(d)) return '';
    const pad = (n) => String(n).padStart(2, '0');
    return d.getFullYear() + '-' + pad(d.getMonth() + 1) + '-' + pad(d.getDate()) +
      'T' + pad(d.getHours()) + ':' + pad(d.getMinutes()) + ':' + pad(d.getSeconds());
  }

  function readURL() {
    const p = new URLSearchParams(location.search);
    state.root = p.get('root') || '';
    state.exact = p.get('exact') === '1';
    for (const k of ['since', 'until', 'harness', 'tier', 'stage', 'status']) {
      state.filters[k] = p.get(k) || '';
    }
    if (p.get('group') === 'model') state.tokenGroup = 'model';
    const m = p.get('metric');
    if (m && TOKEN_METRICS.includes(m)) state.tokenMetric = m;

    $('f-exact').checked = state.exact;
    $('f-since').value = toLocalInput(state.filters.since);
    $('f-until').value = toLocalInput(state.filters.until);
    $('f-harness').value = state.filters.harness;
    $('f-tier').value = state.filters.tier;
    $('f-stage').value = state.filters.stage;
    $('f-status').value = state.filters.status;
    if (state.root) {
      $('clear-root').hidden = false;
      $('scope-note').textContent = state.root + (state.exact ? ' (exact)' : ' and below');
    }
    syncTokenButtons();
  }

  // ---------- auth ----------

  let pendingTicket = null;

  function showAuth() {
    $('auth').hidden = false;
    setConn('signed out');
    if (state.es) { state.es.close(); state.es = null; }
  }

  async function postTicket(ticket) {
    try {
      const r = await fetch('/_router/ui/exchange', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ ticket }),
      });
      if (r.status === 401) { showAuth(); return false; }
      if (!r.ok) {
        showError('Signing the session in failed (status ' + r.status + ').');
        return false;
      }
      pendingTicket = null;
      return true;
    } catch {
      showError('Could not reach the gateway to sign the session in.');
      return false;
    }
  }

  async function exchangeTicket() {
    const m = location.hash.match(/[#&]ticket=([^&]+)/);
    if (!m) return;
    // Remove the ticket from history before anything else runs; it never enters the query string.
    history.replaceState(null, '', location.pathname + location.search);
    pendingTicket = decodeURIComponent(m[1]);
    await postTicket(pendingTicket);
  }

  async function api(url) {
    const r = await fetch(url);
    if (r.status === 401) {
      showAuth();
      const err = new Error('unauthorized');
      err.unauthorized = true;
      throw err;
    }
    if (!r.ok) throw new Error('status ' + r.status);
    return r.json();
  }

  // ---------- error surface ----------

  function showError(msg) {
    const box = $('load-error');
    $('load-error-msg').textContent = msg;
    box.hidden = false;
  }

  function hideError() {
    $('load-error').hidden = true;
  }

  async function retryLoads() {
    hideError();
    if (pendingTicket) {
      const ok = await postTicket(pendingTicket);
      if (!ok) return;
    }
    loadPaths();
    loadMetrics();
    connectStream();
  }

  // ---------- workspace tree ----------
  // Every parent directory is its own selectable node: POSIX "/", Windows
  // drive roots ("C:\") and UNC share roots ("\\server\share") included.
  // node.full keeps the original separators so the backend query matches.

  function splitPath(p) {
    let m;
    if ((m = p.match(/^([A-Za-z]:)[\\/]/))) {
      return { rootName: m[1] + '\\', rootFull: m[1] + '\\', segs: p.slice(m[0].length).split(/[\\/]/).filter(Boolean), sep: '\\' };
    }
    if ((m = p.match(/^[\\/]{2}([^\\/]+)[\\/]([^\\/]+)/))) {
      const base = '\\\\' + m[1] + '\\' + m[2];
      return { rootName: base, rootFull: base, segs: p.slice(m[0].length).split(/[\\/]/).filter(Boolean), sep: '\\' };
    }
    if (p.startsWith('/')) {
      return { rootName: '/', rootFull: '/', segs: p.split('/').filter(Boolean), sep: '/' };
    }
    return null;
  }

  function joinPath(parent, seg, sep) {
    return parent.endsWith(sep) ? parent + seg : parent + sep + seg;
  }

  function buildForest() {
    const roots = new Map();
    for (const path of state.pathKeys) {
      const sp = splitPath(path);
      if (!sp) {
        if (!roots.has(path)) roots.set(path, { name: path, full: path, children: new Map() });
        continue;
      }
      let node = roots.get(sp.rootFull);
      if (!node) {
        node = { name: sp.rootName, full: sp.rootFull, children: new Map() };
        roots.set(sp.rootFull, node);
      }
      let acc = sp.rootFull;
      for (const seg of sp.segs) {
        acc = joinPath(acc, seg, sp.sep);
        if (!node.children.has(seg)) {
          node.children.set(seg, { name: seg, full: acc, children: new Map() });
        }
        node = node.children.get(seg);
      }
    }
    return roots;
  }

  function renderTree() {
    const tree = $('tree');
    tree.replaceChildren();
    const empty = $('tree-empty');
    if (!state.pathKeys.size) {
      empty.hidden = false;
      return;
    }
    empty.hidden = true;
    const roots = buildForest();
    const frag = document.createDocumentFragment();
    for (const node of roots.values()) frag.appendChild(treeItem(node, 1));
    tree.appendChild(frag);
    const first = tree.querySelector('[role="treeitem"]');
    if (first) first.tabIndex = 0;
    applySelection();
  }

  function treeItem(node, level) {
    const li = document.createElement('li');
    li.setAttribute('role', 'treeitem');
    li.setAttribute('aria-level', String(level));
    li.tabIndex = -1;
    li.dataset.path = node.full;
    const row = document.createElement('span');
    row.className = 'tree-row';
    const caret = document.createElement('span');
    caret.className = 'tree-caret';
    caret.setAttribute('aria-hidden', 'true');
    caret.textContent = node.children.size ? '▾' : '';
    const name = document.createElement('span');
    name.className = 'tree-name';
    name.textContent = node.name;
    row.append(caret, name);
    li.appendChild(row);
    if (node.children.size) {
      li.setAttribute('aria-expanded', String(!state.treeCollapsed.has(node.full)));
      const ul = document.createElement('ul');
      ul.setAttribute('role', 'group');
      for (const child of node.children.values()) ul.appendChild(treeItem(child, level + 1));
      li.appendChild(ul);
    }
    return li;
  }

  function setItemExpanded(li, open) {
    li.setAttribute('aria-expanded', String(open));
    if (open) state.treeCollapsed.delete(li.dataset.path);
    else state.treeCollapsed.add(li.dataset.path);
  }

  function applySelection() {
    const tree = $('tree');
    for (const el of tree.querySelectorAll('[aria-selected]')) el.removeAttribute('aria-selected');
    if (!state.root) return;
    let target = null;
    for (const li of tree.querySelectorAll('[role="treeitem"]')) {
      if (li.dataset.path === state.root) { target = li; break; }
    }
    if (!target) return;
    target.setAttribute('aria-selected', 'true');
    let p = target.parentElement;
    while (p && p.id !== 'tree') {
      if (p.tagName === 'LI' && p.getAttribute('aria-expanded') === 'false') setItemExpanded(p, true);
      p = p.parentElement;
    }
    target.scrollIntoView({ block: 'nearest' });
  }

  function notePaths(ev) {
    let changed = false;
    for (const p of [ev.repo_root, ev.cwd]) {
      if (p && typeof p === 'string' && !state.pathKeys.has(p)) {
        state.pathKeys.add(p);
        changed = true;
      }
    }
    if (changed) renderTree();
  }

  function visibleItems() {
    return Array.from($('tree').querySelectorAll('[role="treeitem"]')).filter((li) => {
      let p = li.parentElement;
      while (p && p.id !== 'tree') {
        if (p.tagName === 'LI' && p.getAttribute('aria-expanded') === 'false') return false;
        p = p.parentElement;
      }
      return true;
    });
  }

  function focusItem(li) {
    for (const el of $('tree').querySelectorAll('[role="treeitem"]')) el.tabIndex = -1;
    li.tabIndex = 0;
    li.focus();
  }

  function selectItem(li) {
    state.root = li.dataset.path;
    $('clear-root').hidden = false;
    $('scope-note').textContent = state.root + (state.exact ? ' (exact)' : ' and below');
    applySelection();
    refetch();
  }

  function clearRoot() {
    state.root = '';
    for (const el of $('tree').querySelectorAll('[aria-selected]')) el.removeAttribute('aria-selected');
    $('clear-root').hidden = true;
    $('scope-note').textContent = 'All workspaces';
    refetch();
  }

  function onTreeKey(e) {
    const li = e.target.closest('[role="treeitem"]');
    if (!li) return;
    const items = visibleItems();
    const i = items.indexOf(li);
    switch (e.key) {
      case 'ArrowDown':
        if (i < items.length - 1) focusItem(items[i + 1]);
        break;
      case 'ArrowUp':
        if (i > 0) focusItem(items[i - 1]);
        break;
      case 'ArrowRight':
        if (li.getAttribute('aria-expanded') === 'false') setItemExpanded(li, true);
        else if (li.hasAttribute('aria-expanded') && i < items.length - 1) focusItem(items[i + 1]);
        break;
      case 'ArrowLeft':
        if (li.getAttribute('aria-expanded') === 'true') setItemExpanded(li, false);
        else {
          const parent = li.parentElement.closest('[role="treeitem"]');
          if (parent) focusItem(parent);
        }
        break;
      case 'Home':
        if (items.length) focusItem(items[0]);
        break;
      case 'End':
        if (items.length) focusItem(items[items.length - 1]);
        break;
      case 'Enter':
      case ' ':
        selectItem(li);
        break;
      default:
        return;
    }
    e.preventDefault();
  }

  // ---------- data loading ----------

  async function loadPaths() {
    try {
      const data = await api('/api/paths');
      const paths = Array.isArray(data.paths) ? data.paths : [];
      for (const p of paths) {
        if (p.repo_root) state.pathKeys.add(p.repo_root);
        if (p.cwd) state.pathKeys.add(p.cwd);
      }
      renderTree();
    } catch (err) {
      if (err && err.unauthorized) return;
      showError('Could not load the workspace list (' + err.message + ').');
    }
  }

  // One full snapshot per filter change or reconnect, never per incoming event.
  async function loadMetrics() {
    const gen = state.gen;
    state.loading = true;
    state.pending = [];
    state.pendingIds = new Set();
    try {
      const data = await api('/api/metrics' + buildQuery());
      if (gen !== state.gen) return; // a newer filter generation superseded this response
      hideError();
      const snapshot = Array.isArray(data.events) ? data.events : [];
      const ids = new Set();
      const merged = [];
      // Stream arrivals buffered during the load are newest; keep them in front.
      for (let i = state.pending.length - 1; i >= 0; i--) {
        const e = state.pending[i];
        if (!ids.has(e.id)) { ids.add(e.id); merged.push(e); }
      }
      for (const e of snapshot) {
        if (!e || typeof e !== 'object') continue;
        if (e.id) {
          if (ids.has(e.id)) continue;
          ids.add(e.id);
        }
        merged.push(e);
      }
      state.events = merged;
      state.ids = ids;
      state.loaded = true;
      if (typeof data.decision_timeout_ms === 'number') state.timeoutMs = data.decision_timeout_ms;
      state.dropped = data.dropped || 0;
      let pathsChanged = false;
      for (const e of merged) {
        for (const p of [e.repo_root, e.cwd]) {
          if (p && typeof p === 'string' && !state.pathKeys.has(p)) {
            state.pathKeys.add(p);
            pathsChanged = true;
          }
        }
      }
      if (pathsChanged) renderTree();
      renderAll();
    } catch (err) {
      if (gen !== state.gen) return;
      if (!(err && err.unauthorized)) {
        showError('Could not load events (' + err.message + '). The last view is kept below.');
      }
    } finally {
      if (gen === state.gen) {
        state.loading = false;
        state.pending = [];
        state.pendingIds = new Set();
      }
    }
  }

  function refetch() {
    state.gen++;
    state.loaded = false;
    state.backoff = 1000;
    writeURL();
    loadMetrics();
    connectStream();
  }

  // ---------- live stream ----------

  function setConn(text, bad) {
    const el = $('conn');
    el.textContent = text;
    el.parentElement.classList.toggle('chip--bad', !!bad);
    el.parentElement.classList.toggle('chip--cool', !bad);
  }

  function connectStream() {
    const gen = state.gen;
    if (state.es) { state.es.close(); state.es = null; }
    setConn('connecting');
    const es = new EventSource('/api/events/stream' + buildQuery());
    state.es = es;
    es.onopen = () => {
      state.backoff = 1000;
      setConn('live');
    };
    es.onmessage = (msg) => {
      let ev;
      try { ev = JSON.parse(msg.data); } catch { return; }
      if (!ev || typeof ev !== 'object' || !ev.id) return;
      if (state.loading) {
        // A snapshot is in flight: hold the arrival so neither side is lost.
        if (!state.pendingIds.has(ev.id) && !state.ids.has(ev.id)) {
          state.pendingIds.add(ev.id);
          state.pending.push(ev);
        }
        return;
      }
      if (state.ids.has(ev.id)) return; // already present from the snapshot
      state.ids.add(ev.id);
      state.events.unshift(ev);
      notePaths(ev);
      scheduleRender(ev.id);
    };
    es.onerror = () => {
      es.close();
      if (state.es !== es) return;
      state.es = null;
      setConn('reconnecting', true);
      const delay = state.backoff;
      state.backoff = Math.min(state.backoff * 2, 15000);
      setTimeout(() => {
        if (gen !== state.gen) return; // filters changed meanwhile; a newer stream owns reconnects
        if (!$('auth').hidden) return;
        loadMetrics(); // one gap-filling snapshot per reconnect
        connectStream();
      }, delay);
    };
  }

  let renderTimer = null;
  let freshIds = new Set();
  function scheduleRender(newId) {
    if (newId) freshIds.add(newId);
    if (renderTimer) return;
    renderTimer = setTimeout(() => {
      renderTimer = null;
      renderAll();
      freshIds = new Set();
    }, 350);
  }

  // ---------- readings ----------

  function setStat(id, value) {
    const el = $(id);
    el.classList.remove('is-pending');
    el.textContent = value;
  }

  function renderReadings() {
    if (!state.loaded && !state.events.length) return; // keep the pending markers until data exists
    let input = 0, cache = 0, failovers = 0, fallbacks = 0, privacy = 0;
    for (const e of state.events) {
      input += e.input_tokens || 0;
      cache += e.cache_read_tokens || 0;
      failovers += e.failovers || 0;
      if (e.decision_fallback) fallbacks++;
      if (e.privacy_blocked) privacy++;
    }
    const cacheEl = $('kpi-cache');
    if (input > 0) {
      cacheEl.classList.remove('is-pending');
      cacheEl.textContent = ((Math.min(cache, input) / input) * 100).toFixed(1);
      $('kpi-cache-unit').hidden = false;
      $('kpi-cache-note').textContent = fmtTok(cache) + ' cache reads over ' + fmtTok(input) + ' input tokens';
    } else {
      cacheEl.classList.add('is-pending');
      cacheEl.textContent = 'no reads yet';
      $('kpi-cache-unit').hidden = true;
      $('kpi-cache-note').textContent = 'cache reads over input tokens in this window';
    }
    setStat('kpi-events', fmtInt(state.events.length));
    setStat('kpi-failovers', fmtInt(failovers));
    setStat('kpi-fallbacks', fmtInt(fallbacks));
    setStat('kpi-privacy', fmtInt(privacy));
    const dropped = $('dropped');
    if (state.dropped > 0) {
      dropped.hidden = false;
      dropped.textContent = fmtInt(state.dropped) + ' events dropped by the gateway before recording';
    } else {
      dropped.hidden = true;
    }
  }

  // ---------- charts ----------

  const SERIES = ['bar-s1', 'bar-s2', 'bar-s3', 'bar-s4', 'bar-s5', 'bar-s6'];
  const METRIC_LABEL = {
    total: 'total tokens',
    uncached: 'uncached input tokens',
    cached: 'cache read tokens',
    output: 'output tokens',
  };

  function metricOf(e) {
    const input = e.input_tokens || 0;
    const cache = Math.min(e.cache_read_tokens || 0, input);
    switch (state.tokenMetric) {
      case 'uncached': return input - cache;
      case 'cached': return cache;
      case 'output': return e.output_tokens || 0;
      default: return input + (e.output_tokens || 0);
    }
  }

  function groupOf(e) {
    if (state.tokenGroup === 'model') return e.model || 'unlabeled';
    return e.tier || 'unlabeled';
  }

  function timeBuckets() {
    const evs = [];
    const times = [];
    for (const e of state.events) {
      const t = new Date(e.timestamp).getTime();
      if (!isNaN(t)) { evs.push(e); times.push(t); }
    }
    if (!evs.length) return null;
    const [min, max] = extent(times);
    const span = Math.max(max - min, 1);
    const at = (i) => Math.min(BUCKETS - 1, Math.floor(((times[i] - min) / span) * BUCKETS));
    return { evs, min, max, at };
  }

  function renderTokensChart() {
    const box = $('chart-tokens');
    const legend = $('tokens-legend');
    const tb = timeBuckets();
    if (!tb) {
      legend.replaceChildren();
      emptyNote(box, waitingOr('No timestamped token data in this window.'));
      return;
    }
    // Rank groups by total of the chosen metric; the top five keep their names.
    const totals = new Map();
    for (const e of tb.evs) {
      const g = groupOf(e);
      totals.set(g, (totals.get(g) || 0) + metricOf(e));
    }
    const ranked = Array.from(totals.entries()).sort((a, b) => b[1] - a[1]);
    const names = ranked.slice(0, 5).map(([g]) => g);
    const hasOther = ranked.length > names.length;
    if (hasOther) names.push('other');
    const gi = new Map(names.map((g, i) => [g, i]));
    const sums = Array.from({ length: BUCKETS }, () => new Array(names.length).fill(0));
    tb.evs.forEach((e, idx) => {
      const g = gi.has(groupOf(e)) ? gi.get(groupOf(e)) : names.length - 1;
      sums[tb.at(idx)][g] += metricOf(e);
    });
    let peak = 0;
    for (const s of sums) {
      let t = 0;
      for (const v of s) t += v;
      if (t > peak) peak = t;
    }
    const totalMax = niceMax(peak);
    const W = 640, H = 220, padL = 44, padR = 8, padT = 8, padB = 24;
    const plotW = W - padL - padR, plotH = H - padT - padB;
    const svg = svgEl('svg', {
      viewBox: `0 0 ${W} ${H}`, role: 'img',
      'aria-label': 'Stacked ' + METRIC_LABEL[state.tokenMetric] + ' over time, one stack segment per ' + state.tokenGroup,
    });
    for (let g = 0; g <= 3; g++) {
      const y = padT + plotH - (plotH * g) / 3;
      svg.appendChild(svgEl('line', { x1: padL, x2: W - padR, y1: y, y2: y, class: 'gridline' }));
      svg.appendChild(svgEl('text', { x: padL - 6, y: y + 4, 'text-anchor': 'end', class: 'svg-value' }, fmtTok((totalMax * g) / 3)));
    }
    const bw = (plotW / BUCKETS) * 0.68;
    sums.forEach((s, b) => {
      const x = padL + (plotW / BUCKETS) * (b + 0.16);
      let y = padT + plotH;
      s.forEach((v, i) => {
        if (v <= 0) return;
        const h = (v / totalMax) * plotH;
        y -= h;
        svg.appendChild(svgEl('rect', { x: x.toFixed(1), y: y.toFixed(1), width: bw.toFixed(1), height: h.toFixed(1), class: SERIES[i % SERIES.length] }));
      });
    });
    svg.appendChild(svgEl('text', { x: padL, y: H - 6, class: 'svg-value' }, fmtTime(tb.min)));
    svg.appendChild(svgEl('text', { x: W - padR, y: H - 6, 'text-anchor': 'end', class: 'svg-value' }, fmtTime(tb.max)));
    box.replaceChildren(svg);

    const lfrag = document.createDocumentFragment();
    names.forEach((g, i) => {
      const li = document.createElement('li');
      const sw = document.createElement('span');
      sw.className = 'swatch swatch--s' + ((i % SERIES.length) + 1);
      const nm = document.createElement('span');
      nm.textContent = g;
      li.append(sw, nm);
      lfrag.appendChild(li);
    });
    legend.replaceChildren(lfrag);
  }

  function renderReliabilityChart() {
    const box = $('chart-reliability');
    const tb = timeBuckets();
    if (!tb) {
      emptyNote(box, waitingOr('No timestamped events in this window.'));
      return;
    }
    const buckets = Array.from({ length: BUCKETS }, () => ({ input: 0, cache: 0, failovers: 0, fallbacks: 0, privacy: 0 }));
    tb.evs.forEach((e, idx) => {
      const b = buckets[tb.at(idx)];
      b.input += e.input_tokens || 0;
      b.cache += Math.min(e.cache_read_tokens || 0, e.input_tokens || 0);
      b.failovers += e.failovers || 0;
      if (e.decision_fallback) b.fallbacks++;
      if (e.privacy_blocked) b.privacy++;
    });
    let peak = 0;
    for (const b of buckets) {
      const t = b.failovers + b.fallbacks + b.privacy;
      if (t > peak) peak = t;
    }
    const countMax = niceMax(peak);
    const W = 640, H = 220, padL = 40, padR = 44, padT = 8, padB = 24;
    const plotW = W - padL - padR, plotH = H - padT - padB;
    const svg = svgEl('svg', {
      viewBox: `0 0 ${W} ${H}`, role: 'img',
      'aria-label': 'Reliability over time: stacked bars count failovers, classifier fallbacks and privacy blocks per interval against the left axis in events; the line is cache hit percent of input tokens against the right axis from zero to one hundred',
    });
    for (let g = 0; g <= 2; g++) {
      const y = padT + plotH - (plotH * g) / 2;
      svg.appendChild(svgEl('line', { x1: padL, x2: W - padR, y1: y, y2: y, class: 'gridline' }));
      svg.appendChild(svgEl('text', { x: padL - 6, y: y + 4, 'text-anchor': 'end', class: 'svg-value' }, fmtInt((countMax * g) / 2)));
      svg.appendChild(svgEl('text', { x: W - padR + 6, y: y + 4, class: 'svg-value svg-ok' }, (50 * g) + '%'));
    }
    const slot = plotW / BUCKETS;
    const bw = slot * 0.56;
    buckets.forEach((b, i) => {
      const x = padL + slot * (i + 0.22);
      let y = padT + plotH;
      const parts = [[b.failovers, 'bar-bad'], [b.fallbacks, 'bar-amber'], [b.privacy, 'bar-cool']];
      for (const [v, cls] of parts) {
        if (v <= 0) continue;
        const h = (v / countMax) * plotH;
        y -= h;
        svg.appendChild(svgEl('rect', { x: x.toFixed(1), y: y.toFixed(1), width: bw.toFixed(1), height: h.toFixed(1), class: cls }));
      }
    });
    // Cache-hit line: only intervals that saw input tokens get a point.
    let d = '';
    let pen = false;
    buckets.forEach((b, i) => {
      if (b.input <= 0) { pen = false; return; }
      const pct = (b.cache / b.input) * 100;
      const x = padL + slot * (i + 0.5);
      const y = padT + plotH - (pct / 100) * plotH;
      d += (pen ? ' L ' : ' M ') + x.toFixed(1) + ' ' + y.toFixed(1);
      pen = true;
      svg.appendChild(svgEl('circle', { cx: x.toFixed(1), cy: y.toFixed(1), r: 3, class: 'dot-ok' }));
    });
    if (d) svg.appendChild(svgEl('path', { d: d.trim(), class: 'line-ok' }));
    svg.appendChild(svgEl('text', { x: padL, y: H - 6, class: 'svg-value' }, fmtTime(tb.min)));
    svg.appendChild(svgEl('text', { x: W - padR, y: H - 6, 'text-anchor': 'end', class: 'svg-value' }, fmtTime(tb.max)));
    box.replaceChildren(svg);
  }

  function renderDistribution(boxId, keyFn, label, fixedOrder) {
    const box = $(boxId);
    if (!state.events.length) {
      emptyNote(box, waitingOr('Nothing to distribute yet.'));
      return;
    }
    const counts = new Map();
    for (const e of state.events) {
      const k = keyFn(e) || 'unlabeled';
      counts.set(k, (counts.get(k) || 0) + 1);
    }
    let entries = Array.from(counts.entries());
    if (fixedOrder) {
      entries.sort((a, b) => {
        const ia = fixedOrder.indexOf(a[0]), ib = fixedOrder.indexOf(b[0]);
        return (ia < 0 ? 99 : ia) - (ib < 0 ? 99 : ib);
      });
    } else {
      entries.sort((a, b) => b[1] - a[1]);
    }
    entries = entries.slice(0, 6);
    const total = entries.reduce((a, [, c]) => a + c, 0);
    const W = 640, H = 28;
    const svg = svgEl('svg', { viewBox: `0 0 ${W} ${H}`, role: 'img', 'aria-label': 'Share of events by ' + label });
    let x = 0;
    entries.forEach(([, c], i) => {
      const w = (c / total) * W;
      svg.appendChild(svgEl('rect', { x: x.toFixed(1), y: 2, width: Math.max(w - 1, 1).toFixed(1), height: 24, class: SERIES[i] }));
      x += w;
    });
    const legend = document.createElement('ul');
    legend.className = 'dist-legend';
    entries.forEach(([name, c], i) => {
      const li = document.createElement('li');
      const sw = document.createElement('span');
      sw.className = 'swatch swatch--s' + (i + 1);
      const nm = document.createElement('span');
      nm.textContent = name;
      const val = document.createElement('span');
      val.className = 'measured';
      val.textContent = fmtInt(c) + ' (' + ((c / total) * 100).toFixed(0) + '%)';
      li.append(sw, nm, val);
      legend.appendChild(li);
    });
    box.replaceChildren(svg, legend);
  }

  function hBarChart(box, rows, opts) {
    const vals = rows.map((r) => r.value).filter((v) => v != null);
    if (!vals.length) {
      emptyNote(box, waitingOr(opts.emptyMsg));
      return;
    }
    const maxV = Math.max(...vals, opts.refValue || 0) * 1.08;
    const rowH = 28, W = 640, padL = 118, padR = 70, padB = opts.refValue ? 18 : 4;
    const H = rows.length * rowH + 6 + padB;
    const plotW = W - padL - padR;
    const svg = svgEl('svg', { viewBox: `0 0 ${W} ${H}`, role: 'img', 'aria-label': opts.ariaLabel });
    rows.forEach((r, i) => {
      const y = 4 + i * rowH;
      svg.appendChild(svgEl('text', { x: padL - 8, y: y + 14, 'text-anchor': 'end', class: 'svg-label' }, r.label));
      if (r.value == null) {
        svg.appendChild(svgEl('text', { x: padL, y: y + 14, class: 'svg-value' }, 'no readings'));
        return;
      }
      const w = Math.max((r.value / maxV) * plotW, 1);
      svg.appendChild(svgEl('rect', { x: padL, y: y + 2, width: w.toFixed(1), height: 16, rx: 2, class: 'bar-cool' }));
      svg.appendChild(svgEl('text', { x: (padL + w + 6).toFixed(1), y: y + 15, class: 'svg-value' }, fmtMs(r.value)));
    });
    if (opts.refValue) {
      const x = padL + (opts.refValue / maxV) * plotW;
      svg.appendChild(svgEl('line', { x1: x.toFixed(1), x2: x.toFixed(1), y1: 2, y2: H - padB - 2, class: 'refline' }));
      svg.appendChild(svgEl('text', { x: x.toFixed(1), y: H - 4, 'text-anchor': 'middle', class: 'svg-value svg-ref' }, opts.refLabel));
    }
    box.replaceChildren(svg);
  }

  function renderLatency() {
    const nums = (field) => {
      const out = [];
      for (const e of state.events) {
        const v = e[field];
        if (typeof v === 'number' && v >= 0) out.push(v);
      }
      return out;
    };
    const dec = nums('decision_ms');
    hBarChart($('chart-decision'), [
      { label: 'Decision P50', value: percentile(dec, 0.5) },
      { label: 'Decision P95', value: percentile(dec, 0.95) },
    ], {
      refValue: state.timeoutMs,
      refLabel: 'timeout ' + fmtMs(state.timeoutMs),
      ariaLabel: 'Decision latency percentiles against the decision timeout',
      emptyMsg: 'No decisions timed yet.',
    });
    const ttft = nums('ttft_ms');
    const dur = nums('duration_ms');
    hBarChart($('chart-upstream'), [
      { label: 'TTFT P50', value: percentile(ttft, 0.5) },
      { label: 'TTFT P95', value: percentile(ttft, 0.95) },
      { label: 'Duration P50', value: percentile(dur, 0.5) },
      { label: 'Duration P95', value: percentile(dur, 0.95) },
    ], {
      ariaLabel: 'Upstream time to first token and duration percentiles',
      emptyMsg: 'No upstream timings yet.',
    });
  }

  // ---------- trace table ----------

  function statusChip(status) {
    const span = document.createElement('span');
    if (status == null) {
      span.className = 'chip measured';
      span.textContent = 'none';
    } else {
      span.className = 'chip measured ' + (status >= 200 && status < 300 ? 'chip--ok' : 'chip--bad');
      span.textContent = String(status);
    }
    return span;
  }

  function detailCell(e) {
    const td = document.createElement('td');
    td.colSpan = 9;
    const dl = document.createElement('dl');
    dl.className = 'detail-grid';
    const pairs = [
      ['Event id', e.id, true],
      ['Working directory', e.cwd, true],
      ['Repository root', e.repo_root, true],
      ['Protocol', e.protocol, true],
      ['Cache hit', cacheHitOf(e), true],
      ['Reason', e.reason, false],
      ['Confidence', e.confidence != null ? e.confidence.toFixed(2) : 'not scored', true],
      ['Decision backend', e.decision_backend, false],
      ['Decision time', fmtMs(e.decision_ms), true],
      ['Time to first token', fmtMs(e.ttft_ms), true],
      ['Input tokens', fmtInt(e.input_tokens), true],
      ['Cache read tokens', fmtInt(e.cache_read_tokens), true],
      ['Output tokens', fmtInt(e.output_tokens), true],
    ];
    for (const [k, v, mono] of pairs) {
      const dt = document.createElement('dt');
      dt.textContent = k;
      const dd = document.createElement('dd');
      if (mono) dd.className = 'measured';
      dd.textContent = v == null || v === '' ? 'not recorded' : String(v);
      dl.append(dt, dd);
    }
    td.appendChild(dl);
    if (Array.isArray(e.attempts) && e.attempts.length) {
      const wrap = document.createElement('div');
      wrap.className = 'detail-attempts';
      const label = document.createElement('p');
      label.className = 'detail-attempts-label';
      label.textContent = 'Upstream attempts that failed before this response';
      wrap.appendChild(label);
      const ol = document.createElement('ol');
      for (const a of e.attempts) {
        if (!a || typeof a !== 'object') continue;
        const li = document.createElement('li');
        const backend = document.createElement('span');
        backend.className = 'measured';
        backend.textContent = a.backend == null || a.backend === '' ? 'unlabeled backend' : String(a.backend);
        li.appendChild(backend);
        li.appendChild(statusChip(typeof a.status === 'number' ? a.status : null));
        const reason = document.createElement('span');
        reason.textContent = a.reason == null || a.reason === '' ? 'no reason recorded' : String(a.reason);
        li.appendChild(reason);
        ol.appendChild(li);
      }
      if (ol.children.length) {
        wrap.appendChild(ol);
        td.appendChild(wrap);
      }
    }
    const flags = document.createElement('div');
    flags.className = 'detail-flags';
    const addFlag = (text, cls) => {
      const c = document.createElement('span');
      c.className = 'chip ' + cls;
      c.textContent = text;
      flags.appendChild(c);
    };
    if (e.decision_fallback) addFlag('classifier fallback', 'chip--amber');
    if (e.privacy_blocked) addFlag('privacy blocked', 'chip--bad');
    if ((e.failovers || 0) > 0) addFlag(fmtInt(e.failovers) + ' failover' + (e.failovers > 1 ? 's' : ''), 'chip--bad');
    if (flags.children.length) td.appendChild(flags);
    return td;
  }

  function renderTable() {
    const body = $('trace-body');
    const empty = $('traces-empty');
    const rows = state.events.slice(0, TABLE_CAP);
    if (rows.length) {
      empty.hidden = true;
    } else {
      empty.hidden = false;
      empty.textContent = state.loaded
        ? 'No events in this window. Send a request through the gateway, or widen the filters.'
        : 'Waiting for the first load from the gateway.';
    }
    const frag = document.createDocumentFragment();
    for (const e of rows) {
      const tr = document.createElement('tr');
      if (freshIds.has(e.id)) tr.className = 'trace-row--new';
      const expanded = state.expanded.has(e.id);

      const tdExpand = document.createElement('td');
      const btn = document.createElement('button');
      btn.type = 'button';
      btn.className = 'expand-btn';
      btn.textContent = expanded ? '−' : '+';
      btn.setAttribute('aria-expanded', String(expanded));
      btn.setAttribute('aria-label', (expanded ? 'Hide' : 'Show') + ' details for event at ' + fmtTime(e.timestamp));
      btn.addEventListener('click', () => {
        if (state.expanded.has(e.id)) state.expanded.delete(e.id);
        else state.expanded.add(e.id);
        renderTable();
      });
      tdExpand.appendChild(btn);

      const tdHarness = document.createElement('td');
      const hname = document.createElement('span');
      hname.textContent = e.harness || 'unlabeled';
      tdHarness.appendChild(hname);
      const ws = workspaceLabel(e);
      if (ws) {
        const sub = document.createElement('span');
        sub.className = 'cell-sub measured';
        sub.textContent = ws;
        tdHarness.appendChild(sub);
      }

      const cells = [
        ['', e.tier || 'unlabeled'],
        ['', e.stage || 'unlabeled'],
        ['', e.backend || 'unlabeled'],
      ];
      tr.appendChild(tdExpand);
      const tdTime = document.createElement('td');
      tdTime.className = 'measured';
      tdTime.textContent = fmtTime(e.timestamp);
      tr.appendChild(tdTime);
      tr.appendChild(tdHarness);
      for (const [cls, text] of cells) {
        const td = document.createElement('td');
        if (cls) td.className = cls;
        td.textContent = text;
        tr.appendChild(td);
      }
      const tdStatus = document.createElement('td');
      tdStatus.appendChild(statusChip(e.status));
      tr.appendChild(tdStatus);
      const tdTok = document.createElement('td');
      tdTok.className = 'measured num';
      tdTok.textContent = fmtTok((e.input_tokens || 0) + (e.output_tokens || 0));
      tr.appendChild(tdTok);
      const tdDur = document.createElement('td');
      tdDur.className = 'measured num';
      tdDur.textContent = fmtMs(e.duration_ms);
      tr.appendChild(tdDur);
      frag.appendChild(tr);

      if (expanded) {
        const dtr = document.createElement('tr');
        dtr.className = 'detail-row';
        dtr.appendChild(detailCell(e));
        frag.appendChild(dtr);
      }
    }
    body.replaceChildren(frag);
  }

  function renderAll() {
    renderReadings();
    renderTokensChart();
    renderReliabilityChart();
    renderDistribution('chart-tier', (e) => e.tier, 'tier');
    renderDistribution('chart-stage', (e) => e.stage, 'stage', ['A', 'B', 'sticky']);
    renderLatency();
    renderTable();
  }

  // ---------- filters and chrome ----------

  function toRFC3339(local) {
    if (!local) return '';
    const d = new Date(local);
    return isNaN(d) ? '' : d.toISOString();
  }

  function syncTokenButtons() {
    $('tokens-g-tier').setAttribute('aria-pressed', String(state.tokenGroup === 'tier'));
    $('tokens-g-model').setAttribute('aria-pressed', String(state.tokenGroup === 'model'));
    for (const m of TOKEN_METRICS) {
      $('tokens-m-' + m).setAttribute('aria-pressed', String(state.tokenMetric === m));
    }
  }

  function setTokenGroup(group) {
    state.tokenGroup = group;
    syncTokenButtons();
    writeURL();
    renderTokensChart();
  }

  function setTokenMetric(metric) {
    state.tokenMetric = metric;
    syncTokenButtons();
    writeURL();
    renderTokensChart();
  }

  function bindUI() {
    $('filters').addEventListener('submit', (e) => {
      e.preventDefault();
      state.filters = {
        since: toRFC3339($('f-since').value),
        until: toRFC3339($('f-until').value),
        harness: $('f-harness').value.trim(),
        tier: $('f-tier').value.trim(),
        stage: $('f-stage').value,
        status: $('f-status').value.trim(),
      };
      refetch();
    });
    $('f-clear').addEventListener('click', () => {
      $('filters').reset();
      state.filters = { since: '', until: '', harness: '', tier: '', stage: '', status: '' };
      refetch();
    });
    $('f-exact').addEventListener('change', (e) => {
      state.exact = e.target.checked;
      if (state.root) {
        $('scope-note').textContent = state.root + (state.exact ? ' (exact)' : ' and below');
        refetch();
      }
    });
    $('clear-root').addEventListener('click', clearRoot);
    $('load-retry').addEventListener('click', retryLoads);

    const tree = $('tree');
    tree.addEventListener('keydown', onTreeKey);
    tree.addEventListener('click', (e) => {
      const li = e.target.closest('[role="treeitem"]');
      if (!li) return;
      if (e.target.closest('.tree-caret') && li.hasAttribute('aria-expanded')) {
        setItemExpanded(li, li.getAttribute('aria-expanded') === 'false');
      } else {
        focusItem(li);
        selectItem(li);
      }
      e.stopPropagation();
    });

    const toggle = $('sidebar-toggle');
    const setSidebar = (open) => {
      document.body.classList.toggle('sidebar-open', open);
      toggle.setAttribute('aria-expanded', String(open));
    };
    setSidebar(window.innerWidth > 900);
    toggle.addEventListener('click', () => {
      setSidebar(!document.body.classList.contains('sidebar-open'));
    });

    $('tokens-g-tier').addEventListener('click', () => setTokenGroup('tier'));
    $('tokens-g-model').addEventListener('click', () => setTokenGroup('model'));
    for (const m of TOKEN_METRICS) {
      $('tokens-m-' + m).addEventListener('click', () => setTokenMetric(m));
    }
  }

  // ---------- boot ----------

  async function boot() {
    readURL();
    bindUI();
    renderAll(); // paint the waiting states before the first byte arrives
    await exchangeTicket();
    if (!$('auth').hidden) return;
    loadPaths();
    loadMetrics();
    connectStream();
  }

  boot();
})();
