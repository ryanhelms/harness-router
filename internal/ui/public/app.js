'use strict';
(() => {
  // Every reading, chart, breakdown and filter option on this page comes from
  // the gateway's aggregate for the whole window: GET /api/metrics ->
  // summary.dashboard. The events and next fields of that response page the
  // trace table only; nothing global is ever computed from a trace page.
  const SVG_NS = 'http://www.w3.org/2000/svg';
  const BUCKETS = 24;
  const PAGE_LIMIT = 50;
  const TOKEN_METRICS = ['total', 'uncached', 'cached', 'output'];
  const RANGES = { '15m': 15 * 60e3, '1h': 3600e3, '6h': 6 * 3600e3, '24h': 24 * 3600e3 };
  // How often a rolling window re-anchors to now while the tab is visible.
  const REFRESH_MS = { '15m': 10000, '1h': 15000, '6h': 30000, '24h': 60000, all: 60000 };
  const LIVE_DEBOUNCE_MS = 1500;
  const TICK_MS = 5000;
  const DEFAULT_RANGE = '1h';
  const VIEW_KEY = 'harness-router-view';
  const VIEW_RE = /^[a-f0-9]{32}$/;
  const FILTER_KEYS = ['harness', 'tier', 'stage', 'status'];

  const state = {
    view: null,            // this tab's view key; every authenticated request carries it
    workspaceName: '',     // last path component of the bound workspace, never the full path
    range: DEFAULT_RANGE,  // 15m | 1h | 6h | 24h | all | custom
    filters: { since: '', until: '', harness: '', tier: '', stage: '', status: '' },
    tokenGroup: 'tier',    // tier | model
    tokenMetric: 'total',  // total | uncached | cached | output
    gen: 0,                // filter generation; stale responses check it
    loading: false,
    loadingGen: -1,
    dirty: false,          // a refresh was asked for while one was in flight
    refreshTimer: null,
    dash: null,            // the normalized summary.dashboard for the current filters
    failed: false,         // the latest refresh failed
    failMsg: '',
    lastAt: 0,             // when the current dashboard arrived
    timeoutMs: null,
    page: { index: 0, cursors: [], events: [], next: '' },
    expanded: new Set(),   // open trace rows, by event id
    kept: new Map(),       // id -> { event, page } so an open trace survives a refresh
    fresh: new Set(),
    es: null,
    backoff: 1000,
    allTime: null,         // stats get, unfiltered: workspace totals and filter options
  };

  const $ = (id) => document.getElementById(id);

  // ---------- helpers ----------

  function num(v) {
    return typeof v === 'number' && isFinite(v) ? v : 0;
  }

  function numOrNull(v) {
    return typeof v === 'number' && isFinite(v) ? v : null;
  }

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

  function fmtPct(part, whole) {
    return ((part / whole) * 100).toFixed(1) + '%';
  }

  function fmtTime(ts) {
    const d = new Date(ts);
    if (isNaN(d)) return String(ts);
    return d.toLocaleTimeString('en-GB', { hour12: false });
  }

  function fmtStamp(ts) {
    const d = new Date(ts);
    if (isNaN(d)) return String(ts);
    return d.toLocaleString('en-GB', { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit', hour12: false });
  }

  // Interval width, e.g. "2m 30s" for a 1h window cut into 24 buckets.
  function fmtSpan(ms) {
    const s = Math.round(ms / 1000);
    if (s < 60) return s + 's';
    const m = Math.floor(s / 60), rs = s % 60;
    if (m < 60) return rs ? m + 'm ' + rs + 's' : m + 'm';
    const h = Math.floor(m / 60), rm = m % 60;
    if (h < 48) return rm ? h + 'h ' + rm + 'm' : h + 'h';
    const dd = Math.floor(h / 24), rh = h % 24;
    return rh ? dd + 'd ' + rh + 'h' : dd + 'd';
  }

  function tzText() {
    const off = -new Date().getTimezoneOffset();
    const a = Math.abs(off);
    const pad = (n) => String(n).padStart(2, '0');
    return 'UTC' + (off < 0 ? '−' : '+') + pad(Math.floor(a / 60)) + ':' + pad(a % 60);
  }

  function windowLabel() {
    switch (state.range) {
      case '15m': return 'last 15 minutes';
      case '1h': return 'last hour';
      case '6h': return 'last 6 hours';
      case '24h': return 'last 24 hours';
      case 'all': return 'all recorded events';
      default: return 'custom range';
    }
  }

  // Per-event helpers for the trace table and its detail rows only.
  function isHandoff(e) { return e.destination === 'provider'; }
  function isBlock(e) { return e.destination === 'block'; }

  function tokensReported(e) {
    return (e.input_tokens || 0) + (e.cache_read_tokens || 0) + (e.output_tokens || 0) > 0;
  }

  function cacheHitOf(e) {
    const input = e.input_tokens;
    if (typeof input !== 'number' || input <= 0) return 'no input reported';
    const cache = Math.min(e.cache_read_tokens || 0, input);
    return fmtPct(cache, input);
  }

  // The gateway-observed HTTP status, or null when none exists. A handoff's
  // status 0 is a marker, and 0 is not an HTTP code on any event.
  function observedStatus(e) {
    if (isHandoff(e)) return null;
    const s = e.status;
    return typeof s === 'number' && s >= 100 && s <= 599 ? s : null;
  }

  function upstreamSample(e, field) {
    if (isHandoff(e) || !e.backend) return null;
    const v = e[field];
    return typeof v === 'number' && isFinite(v) && v > 0 ? v : null;
  }

  function niceMax(v) {
    if (v <= 0) return 1;
    const mag = Math.pow(10, Math.floor(Math.log10(v)));
    for (const m of [1, 2, 2.5, 5, 10]) {
      if (v <= m * mag) return m * mag;
    }
    return 10 * mag;
  }

  function svgEl(tag, attrs, text) {
    const el = document.createElementNS(SVG_NS, tag);
    for (const k in attrs) el.setAttribute(k, attrs[k]);
    if (text != null) el.textContent = text;
    return el;
  }

  function emptyNote(container, msg, unknown) {
    container.replaceChildren();
    const p = document.createElement('p');
    p.className = 'empty' + (unknown ? ' empty--unknown' : '');
    p.textContent = msg;
    container.appendChild(p);
  }

  // The text for a panel with nothing to draw: unknown until the gateway has
  // answered for these filters, then the panel's own empty message.
  function noData(container, msg) {
    if (!state.dash) {
      emptyNote(container, state.failed ? 'Unknown: the gateway has not answered for this window. ' + state.failMsg : 'Waiting for the first load from the gateway.', true);
      return;
    }
    emptyNote(container, msg);
  }

  // ---------- dashboard contract ----------
  // Validates and normalizes summary.dashboard. A response without exactly 24
  // buckets is rejected rather than drawn wrong.

  const TOTAL_KEYS = ['total', 'with_status', 'ok', 'client_errors', 'server_errors', 'no_status', 'handoffs', 'reported',
    'input', 'cached', 'output', 'failovers', 'fallbacks', 'privacy'];

  function totalsOf(o) {
    const out = {};
    for (const k of TOTAL_KEYS) out[k] = num(o && o[k]);
    return out;
  }

  function quantOf(q) {
    return { samples: num(q && q.samples), p50: numOrNull(q && q.p50_ms), p95: numOrNull(q && q.p95_ms) };
  }

  function seriesOf(list) {
    return Array.isArray(list) ? list.filter((s) => s && typeof s.name === 'string').map((s) => ({ name: s.name, count: num(s.count) })) : [];
  }

  function breakdownOf(b) {
    const rows = b && Array.isArray(b.rows) ? b.rows.filter((r) => r && typeof r.name === 'string')
      .map((r) => ({ name: r.name, total: num(r.total), errors: num(r.errors), handoffs: num(r.handoffs) })) : [];
    return { totalGroups: Math.max(num(b && b.total_groups), rows.length), rows };
  }

  function tokenSeriesOf(ts) {
    const out = {};
    for (const g of ['tier', 'model']) {
      out[g] = {};
      for (const m of TOKEN_METRICS) {
        const list = ts && ts[g] && Array.isArray(ts[g][m]) ? ts[g][m] : [];
        out[g][m] = list.filter((s) => s && typeof s.name === 'string' && Array.isArray(s.values) && s.values.length === BUCKETS)
          .map((s) => ({ name: s.name, other: s.other === true, values: s.values.map(num) }));
      }
    }
    return out;
  }

  function normalizeDashboard(d) {
    if (!d || typeof d !== 'object' || !Array.isArray(d.buckets) || d.buckets.length !== BUCKETS) {
      throw new Error('the gateway returned no usable dashboard summary');
    }
    const g = d.groups || {};
    const lat = d.latency || {};
    return {
      start: num(d.start_ms),
      end: num(d.end_ms),
      totals: totalsOf(d.totals),
      latency: { decision: quantOf(lat.decision), ttft: quantOf(lat.ttft), duration: quantOf(lat.duration) },
      buckets: d.buckets.map((b) => Object.assign(totalsOf(b), { ttftP95: numOrNull(b && b.ttft_p95_ms), durationP95: numOrNull(b && b.duration_p95_ms) })),
      groups: {
        harness: breakdownOf(g.harness),
        backend: breakdownOf(g.backend),
        status: seriesOf(g.status),
        tier: seriesOf(g.tier),
        stage: seriesOf(g.stage),
      },
      tokens: tokenSeriesOf(d.token_series),
    };
  }

  // ---------- time window ----------
  // Relative ranges send both bounds, re-anchored to now on every request.
  // All recorded events sends neither. Custom sends what the operator chose.

  function effectiveWindow() {
    if (state.range === 'custom') return { since: state.filters.since, until: state.filters.until };
    if (state.range === 'all') return { since: '', until: '' };
    const now = Date.now();
    return { since: new Date(now - RANGES[state.range]).toISOString(), until: new Date(now).toISOString() };
  }

  function filterParams(p) {
    for (const k of FILTER_KEYS) if (state.filters[k]) p.set(k, state.filters[k]);
    return p;
  }

  function metricsQuery(after) {
    const p = new URLSearchParams();
    const w = effectiveWindow();
    if (w.since) p.set('since', w.since);
    if (w.until) p.set('until', w.until);
    filterParams(p);
    p.set('limit', String(PAGE_LIMIT));
    if (after) p.set('after', after);
    return '?' + p.toString();
  }

  // The live stream matches each new event against its filter, so a rolling
  // window never sends an until: a bound fixed at connect time would silence
  // every later event. A custom range keeps its own bounds.
  function streamQuery() {
    const p = new URLSearchParams();
    if (state.range === 'custom') {
      if (state.filters.since) p.set('since', state.filters.since);
      if (state.filters.until) p.set('until', state.filters.until);
    }
    filterParams(p);
    return p;
  }

  // ---------- URL persistence ----------
  // Only time and filter state is written back. The view key and the ticket
  // never enter the address bar; legacy root/exact/mode values are dropped.

  function writeURL() {
    const p = new URLSearchParams();
    if (state.range === 'custom') {
      if (state.filters.since) p.set('since', state.filters.since);
      if (state.filters.until) p.set('until', state.filters.until);
    } else if (state.range !== DEFAULT_RANGE) {
      p.set('range', state.range);
    }
    filterParams(p);
    if (state.tokenGroup !== 'tier') p.set('group', state.tokenGroup);
    if (state.tokenMetric !== 'total') p.set('metric', state.tokenMetric);
    const qs = p.toString();
    history.replaceState(null, '', location.pathname + (qs ? '?' + qs : '') + location.hash);
  }

  function toLocalInput(iso) {
    if (!iso) return '';
    const d = new Date(iso);
    if (isNaN(d)) return '';
    const pad = (n) => String(n).padStart(2, '0');
    return d.getFullYear() + '-' + pad(d.getMonth() + 1) + '-' + pad(d.getDate()) +
      'T' + pad(d.getHours()) + ':' + pad(d.getMinutes()) + ':' + pad(d.getSeconds());
  }

  function toRFC3339(local) {
    if (!local) return '';
    const d = new Date(local);
    return isNaN(d) ? '' : d.toISOString();
  }

  function validStatus(v) {
    const n = Number(v);
    return /^\d{3}$/.test(v) && n >= 100 && n <= 599;
  }

  function readURL() {
    const p = new URLSearchParams(location.search);
    for (const k of ['since', 'until', ...FILTER_KEYS]) state.filters[k] = p.get(k) || '';
    for (const k of ['since', 'until']) if (state.filters[k] && isNaN(Date.parse(state.filters[k]))) state.filters[k] = '';
    if (state.filters.status && !validStatus(state.filters.status)) state.filters.status = '';
    const r = p.get('range');
    if (r && (RANGES[r] || r === 'all')) state.range = r;
    // Explicit since/until win and read as a custom range.
    if (state.filters.since || state.filters.until) state.range = 'custom';
    if (p.get('group') === 'model') state.tokenGroup = 'model';
    const m = p.get('metric');
    if (m && TOKEN_METRICS.includes(m)) state.tokenMetric = m;

    $('f-since').value = toLocalInput(state.filters.since);
    $('f-until').value = toLocalInput(state.filters.until);
    for (const k of FILTER_KEYS) $('f-' + k).value = state.filters[k];
    syncRangeButtons();
    syncTokenButtons();
    renderPills();
  }

  // ---------- auth ----------
  // Each tab holds one view key in sessionStorage, sent as the
  // X-Harness-Router-View header (SSE carries it as a view query parameter,
  // since EventSource cannot set headers). It never enters the address bar,
  // localStorage, script-written cookies or any cross-tab channel.

  function readStoredView() {
    try {
      const v = sessionStorage.getItem(VIEW_KEY);
      return typeof v === 'string' && VIEW_RE.test(v) ? v : null;
    } catch { return null; }
  }

  function clearView() {
    state.view = null;
    try { sessionStorage.removeItem(VIEW_KEY); } catch { /* storage unavailable */ }
  }

  function showAuth() {
    $('auth').hidden = false;
    setConn('signed out', true);
    if (state.es) { state.es.close(); state.es = null; }
  }

  // Pull a ticket out of the fragment and scrub it from history before any
  // network call. Plain anchors are kept and never clear an authorized session.
  function extractTicket() {
    const raw = location.hash.startsWith('#') ? location.hash.slice(1) : location.hash;
    if (!raw) return null;
    let ticket = null;
    const kept = [];
    for (const part of raw.split('&')) {
      if (part.startsWith('ticket=')) {
        if (ticket === null) {
          try { ticket = decodeURIComponent(part.slice('ticket='.length)); }
          catch { ticket = part.slice('ticket='.length); }
        }
      } else if (part) {
        kept.push(part);
      }
    }
    if (ticket === null) return null;
    history.replaceState(null, '', location.pathname + location.search + (kept.length ? '#' + kept.join('&') : ''));
    return ticket;
  }

  async function exchangeTicket(ticket) {
    try {
      const r = await fetch('/_router/ui/exchange', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ ticket }),
      });
      if (!r.ok) return false;
      const data = await r.json();
      if (!data || data.ok !== true || typeof data.view !== 'string' || !VIEW_RE.test(data.view)) return false;
      state.view = data.view;
      try { sessionStorage.setItem(VIEW_KEY, data.view); } catch { /* this tab still works from memory */ }
      return true;
    } catch {
      return false;
    }
  }

  async function api(url) {
    if (!state.view) {
      showAuth();
      const err = new Error('unauthorized');
      err.unauthorized = true;
      throw err;
    }
    const r = await fetch(url, { headers: { 'X-Harness-Router-View': state.view }, cache: 'no-store' });
    if (r.status === 401) {
      clearView();
      showAuth();
      const err = new Error('unauthorized');
      err.unauthorized = true;
      throw err;
    }
    if (!r.ok) {
      const err = new Error('status ' + r.status);
      err.status = r.status;
      throw err;
    }
    return r.json();
  }

  // Same-origin fetch carrying this tab's view key, shared with jobs.js and
  // operations.js. A 401 signs the tab out exactly as api() does.
  async function authedFetch(url, opts) {
    if (!state.view) {
      showAuth();
      return new Response(null, { status: 401 });
    }
    const o = opts || {};
    const headers = new Headers(o.headers || {});
    headers.set('X-Harness-Router-View', state.view);
    const r = await fetch(url, { ...o, headers, credentials: 'same-origin' });
    if (r.status === 401) { clearView(); showAuth(); }
    return r;
  }

  function startModules() {
    for (const name of ['RouterJobs', 'RouterSessions']) {
      const m = window[name];
      if (m && typeof m.start === 'function') {
        try { m.start(authedFetch); } catch { /* each module reports its own failures */ }
      }
    }
    startAllTime();
    startPanels();
  }

  // ---------- plugin panels ----------
  // GET /api/plugins lists the panels of enabled plugins. Each gets a section
  // before Sessions, its module script from /plugins/<id>/ and its custom
  // element. With no panels the page is left exactly as it is. Titles come
  // from plugins, so they go in as text only.

  const PANEL_ELEMENT_RE = /^[a-z][a-z0-9]{0,31}-[a-z0-9-]{1,62}$/;
  const PANEL_ID_RE = /^[a-z][a-z0-9-]{0,62}$/;
  const PANEL_ASSET_RE = /^[a-z0-9][a-z0-9._-]{0,127}$/;
  let panelsStarted = false;

  async function startPanels() {
    if (panelsStarted) return;
    panelsStarted = true;
    let list = [];
    try {
      const r = await authedFetch('/api/plugins', { cache: 'no-store' });
      if (!r.ok) return;
      const data = await r.json();
      list = data && Array.isArray(data.panels) ? data.panels : [];
    } catch {
      return; // panels are optional; the rest of the dashboard carries on
    }
    for (const p of list) {
      try { addPanel(p); } catch { /* one broken panel leaves the others */ }
    }
  }

  function addPanel(p) {
    if (!p || typeof p !== 'object') return;
    const { plugin, id, title, element } = p;
    if (typeof plugin !== 'string' || !PANEL_ID_RE.test(plugin) || typeof id !== 'string' || !PANEL_ID_RE.test(id)) return;
    if (typeof element !== 'string' || !PANEL_ELEMENT_RE.test(element) || typeof title !== 'string' || !title) return;
    const prefix = '/plugins/' + plugin + '/';
    const asset = typeof p.module === 'string' && p.module.startsWith(prefix) ? p.module.slice(prefix.length) : '';
    if (!PANEL_ASSET_RE.test(asset)) return;

    const sectionId = 'plugin-' + plugin + '-' + id;
    if ($(sectionId)) return;
    const section = document.createElement('section');
    section.id = sectionId;
    section.className = 'block';
    const heading = document.createElement('h2');
    heading.id = 'h-' + sectionId;
    heading.textContent = title;
    section.setAttribute('aria-labelledby', heading.id);
    const node = document.createElement(element);
    section.append(heading, node);
    const before = $('sessions');
    if (before && before.parentNode) before.parentNode.insertBefore(section, before);
    else ($('main') || document.body).append(section);

    const nav = document.querySelector('.section-nav');
    const sessionsLink = nav && nav.querySelector('a[href="#h-sessions"]');
    if (nav) {
      const link = document.createElement('a');
      link.href = '#' + heading.id;
      link.textContent = title;
      nav.insertBefore(link, sessionsLink);
    }

    const script = document.createElement('script');
    script.type = 'module';
    script.src = '/plugins/' + encodeURIComponent(plugin) + '/' + encodeURIComponent(asset);
    document.head.append(script);
    // The element gets the tab's authenticated fetch once its class is defined,
    // so a property set before the upgrade cannot shadow the class.
    customElements.whenDefined(element).then(() => {
      if (typeof node.start === 'function') {
        try { node.start(authedFetch); } catch { /* the panel reports its own failures */ }
      }
    });
  }

  // ---------- all-time workspace totals (stats get) ----------
  // One unfiltered aggregate for the bound workspace. It fills the sidebar
  // summary and the harness and tier suggestions, so filter options never
  // come from a trace page or narrow to the current filter.

  const ALLTIME_MS = 60000;
  const allTime = { started: false, timer: null, off: false, loading: false };

  function renderAllTime() {
    const box = $('ws-summary');
    const s = state.allTime;
    const d = s && s.dashboard && typeof s.dashboard === 'object' ? s.dashboard : null;
    const rows = [];
    if (d && d.totals) {
      const t = totalsOf(d.totals);
      rows.push(['Recorded events', fmtInt(t.total)]);
      if (t.total) {
        rows.push(['Handed to provider', fmtInt(t.handoffs)]);
        rows.push(['Failed responses', fmtInt(t.client_errors + t.server_errors)]);
        if (num(d.start_ms)) rows.push(['First recorded', fmtStamp(num(d.start_ms))]);
        if (num(d.end_ms)) rows.push(['Latest recorded', fmtStamp(num(d.end_ms))]);
      }
    }
    const frag = document.createDocumentFragment();
    for (const [k, v] of rows) {
      const dt = document.createElement('dt');
      dt.textContent = k;
      const dd = document.createElement('dd');
      dd.className = 'measured';
      dd.textContent = v;
      frag.append(dt, dd);
    }
    box.replaceChildren(frag);
    box.hidden = !rows.length;
    $('ws-summary-note').hidden = !rows.length;
    renderOptions();
  }

  async function loadAllTime() {
    if (allTime.off || allTime.loading || !window.RouterOps || !state.view) return;
    allTime.loading = true;
    try {
      state.allTime = await window.RouterOps.post(authedFetch, 'stats', 'get', {});
      renderAllTime();
    } catch (err) {
      // An older gateway has no stats action, or the tab signed out: stop
      // asking and show nothing. Other failures retry on the next round.
      const said = err && err.data && typeof err.data.error === 'string' ? err.data.error.toLowerCase() : '';
      const unknown = err && err.status === 400 && /unknown|unsupported/.test(said);
      if (err && (unknown || err.status === 401 || err.status === 404 || err.status === 405 || err.status === 501)) {
        allTime.off = true;
        $('ws-summary').hidden = true;
        $('ws-summary-note').hidden = true;
      }
    } finally {
      allTime.loading = false;
      clearTimeout(allTime.timer);
      if (!allTime.off && document.visibilityState === 'visible') allTime.timer = setTimeout(loadAllTime, ALLTIME_MS);
    }
  }

  function startAllTime() {
    if (allTime.started) return;
    allTime.started = true;
    document.addEventListener('visibilitychange', () => {
      clearTimeout(allTime.timer);
      if (document.visibilityState === 'visible') loadAllTime();
    });
    loadAllTime();
  }

  // Harness and tier suggestions: the all-time aggregate plus the current
  // window's groups. Status codes come from the current window.
  function renderOptions() {
    const harness = new Set();
    const tier = new Set();
    const status = new Set();
    const s = state.allTime;
    if (s && Array.isArray(s.harnesses)) for (const h of seriesOf(s.harnesses)) if (h.name) harness.add(h.name);
    if (s && s.dashboard && s.dashboard.groups) {
      for (const t of seriesOf(s.dashboard.groups.tier)) if (t.name && t.name !== 'unlabeled') tier.add(t.name);
      for (const c of seriesOf(s.dashboard.groups.status)) if (validStatus(c.name)) status.add(c.name);
    }
    if (state.dash) {
      for (const r of state.dash.groups.harness.rows) if (r.name !== 'unlabeled') harness.add(r.name);
      for (const t of state.dash.groups.tier) if (t.name !== 'unlabeled') tier.add(t.name);
      for (const c of state.dash.groups.status) if (validStatus(c.name)) status.add(c.name);
    }
    const fill = (id, values) => {
      const list = $(id);
      const sorted = Array.from(values).sort();
      if (list._sig === sorted.join('\n')) return;
      list._sig = sorted.join('\n');
      list.replaceChildren(...sorted.map((v) => { const o = document.createElement('option'); o.value = v; return o; }));
    };
    fill('opt-harness', harness);
    fill('opt-tier', tier);
    fill('opt-status', status);
  }

  // ---------- error surface ----------

  function showError(msg) {
    $('load-error-msg').textContent = msg;
    $('load-error').hidden = false;
  }

  function hideError() {
    $('load-error').hidden = true;
  }

  function retryLoads() {
    hideError();
    loadPaths();
    if (state.es) refresh();
    else connectStream(); // its onopen takes the snapshot
  }

  // ---------- workspace ----------

  function renderWorkspace() {
    const el = $('workspace-name');
    el.textContent = state.workspaceName || 'not reported yet';
    el.classList.toggle('is-pending', !state.workspaceName);
  }

  async function loadPaths() {
    try {
      const data = await api('/api/paths');
      const ws = typeof data.workspace === 'string' ? data.workspace : '';
      const segs = ws.split(/[\\/]/).filter(Boolean);
      state.workspaceName = segs.length ? segs[segs.length - 1] : '';
      renderWorkspace();
      startModules(); // the view key was just accepted; idempotent on later calls
      if (state.dash) renderTable(); // expanded details carry the workspace name
    } catch (err) {
      if (err && err.unauthorized) return;
      showError('Could not load the workspace name (' + err.message + ').');
    }
  }

  // ---------- loading ----------
  // One request returns the window's dashboard and the current trace page.
  // Refreshes coalesce: a request asked for while one is in flight runs once
  // that one returns, with a window re-anchored to the new now.

  function pageCursor() {
    return state.page.index > 0 ? state.page.cursors[state.page.index - 1] || '' : '';
  }

  function scheduleRefresh(delay) {
    if (state.refreshTimer) return;
    state.refreshTimer = setTimeout(() => {
      state.refreshTimer = null;
      refresh();
    }, delay);
  }

  async function refresh() {
    if (!state.view) return;
    if (state.loading && state.loadingGen === state.gen) { state.dirty = true; return; }
    const gen = state.gen;
    const index = state.page.index;
    const after = pageCursor();
    state.loading = true;
    state.loadingGen = gen;
    state.dirty = false;
    setBusy(true);
    try {
      const data = await api('/api/metrics' + metricsQuery(after));
      if (gen !== state.gen || index !== state.page.index) return;
      const dash = normalizeDashboard(data && data.summary && data.summary.dashboard);
      state.dash = dash;
      state.failed = false;
      state.failMsg = '';
      state.lastAt = Date.now();
      if (typeof data.decision_timeout_ms === 'number' && data.decision_timeout_ms > 0) state.timeoutMs = data.decision_timeout_ms;
      const events = Array.isArray(data.events) ? data.events.filter((e) => e && typeof e === 'object') : [];
      state.page.events = events;
      state.page.next = typeof data.next === 'string' && data.next.length <= 256 ? data.next : '';
      state.page.turning = false;
      for (const e of events) if (e.id && state.kept.has(e.id)) state.kept.set(e.id, { event: e, page: index });
      hideError();
      renderAll();
    } catch (err) {
      if (gen !== state.gen || index !== state.page.index) return;
      if (err && err.unauthorized) return;
      if (err && err.status === 400 && index > 0) {
        // The cursor no longer reads (for example, the filters moved on): go back to the newest page.
        state.page = { index: 0, cursors: [], events: [], next: '' };
        state.dirty = true;
        return;
      }
      state.failed = true;
      state.page.turning = false;
      state.failMsg = err && err.message ? '(' + err.message + ')' : '';
      showError('Could not refresh the dashboard ' + state.failMsg + '.' + (state.dash ? ' The last readings are kept and marked as stale.' : ''));
      renderAll();
    } finally {
      if (gen === state.gen) {
        state.loading = false;
        setBusy(false);
        renderPager();
        if (state.dirty) { state.dirty = false; scheduleRefresh(200); }
      }
    }
  }

  function setBusy(busy) {
    $('overview').setAttribute('aria-busy', String(busy && !state.dash));
    $('trace-table').setAttribute('aria-busy', String(busy));
  }

  // Filters or the window changed: every reading starts over.
  function refetch() {
    state.gen++;
    state.dash = null;
    state.failed = false;
    state.backoff = 1000;
    state.page = { index: 0, cursors: [], events: [], next: '' };
    state.expanded.clear();
    state.kept.clear();
    clearTimeout(state.refreshTimer);
    state.refreshTimer = null;
    writeURL();
    renderPills();
    renderAll();
    // The snapshot follows the stream's onopen, so no event falls between the two.
    connectStream();
  }

  // A rolling window re-anchors to now on a timer while the tab is visible.
  function tick() {
    if (document.visibilityState !== 'visible' || !state.view || !$('auth').hidden) return;
    const every = REFRESH_MS[state.range];
    if (!every) return;
    if (Date.now() - state.lastAt >= every) refresh();
    else renderStale();
  }

  // ---------- live stream ----------

  function setConn(text, bad) {
    const el = $('conn');
    el.textContent = text;
    el.parentElement.classList.toggle('chip--bad', !!bad);
    el.parentElement.classList.toggle('chip--cool', !bad);
  }

  function connectStream() {
    if (!state.view) { showAuth(); return; }
    const gen = state.gen;
    if (state.es) { state.es.close(); state.es = null; }
    setConn('connecting');
    // EventSource cannot set headers, so the view key rides in the query of
    // this request only; it is never written to the address bar.
    const p = streamQuery();
    p.set('view', state.view);
    const es = new EventSource('/api/events/stream?' + p.toString());
    state.es = es;
    let opened = false;
    es.onopen = () => {
      if (state.es !== es || gen !== state.gen || opened) return;
      opened = true;
      state.backoff = 1000;
      setConn('live');
      refresh();
    };
    es.onmessage = (msg) => {
      if (state.es !== es || gen !== state.gen) return; // an old stream's late arrival
      let ev;
      try { ev = JSON.parse(msg.data); } catch { return; }
      if (!ev || typeof ev !== 'object' || !ev.id) return;
      // On the newest page the trace appears at once; the aggregate follows
      // from the gateway shortly after.
      if (state.page.index === 0 && state.dash && !state.page.events.some((e) => e.id === ev.id)) {
        state.page.events.unshift(ev);
        state.fresh.add(ev.id);
        renderTable();
      }
      scheduleRefresh(LIVE_DEBOUNCE_MS);
    };
    es.onerror = () => {
      es.close();
      if (state.es !== es || gen !== state.gen) return;
      state.es = null;
      setConn('reconnecting', true);
      // History must stay reachable while reconnects back off.
      if (!opened && !state.dash && !state.loading) refresh();
      const delay = state.backoff;
      state.backoff = Math.min(state.backoff * 2, 15000);
      setTimeout(() => {
        if (gen !== state.gen) return;
        if (!$('auth').hidden || !state.view) return;
        connectStream();
      }, delay);
    };
  }

  // ---------- readings ----------

  function setStat(id, value) {
    const el = $(id);
    el.classList.remove('is-pending');
    el.textContent = value;
  }

  function setPend(id, text) {
    const el = $(id);
    el.classList.add('is-pending');
    el.textContent = text;
  }

  const KPIS = ['kpi-req', 'kpi-err', 'kpi-ttft', 'kpi-dur', 'kpi-cache', 'kpi-fail'];

  function renderReadings() {
    const d = state.dash;
    if (!d) {
      const word = state.failed ? 'unknown' : 'awaiting data';
      for (const id of KPIS) {
        setPend(id, word);
        $(id + '-note').textContent = state.failed ? 'the gateway has not answered for this window' : '';
      }
      for (const id of ['leg-fo', 'leg-fb', 'leg-pb']) $(id).textContent = $(id).dataset.label;
      return;
    }
    const t = d.totals;
    const errors = t.client_errors + t.server_errors;

    setStat('kpi-req', fmtInt(t.total));
    // A handoff is a routing decision, not a gateway-observed success or failure.
    const reqParts = [windowLabel()];
    if (t.with_status > 0 || t.handoffs === 0) reqParts.push(fmtInt(t.ok) + ' succeeded');
    if (t.handoffs > 0) reqParts.push(fmtInt(t.handoffs) + ' handed to provider');
    $('kpi-req-note').textContent = reqParts.join(', ');

    if (t.with_status > 0) {
      setStat('kpi-err', fmtPct(errors, t.with_status));
      const parts = [fmtInt(errors) + ' of ' + fmtInt(t.with_status) + ' observed responses failed'];
      if (t.server_errors) parts.push(fmtInt(t.server_errors) + ' server errors');
      if (t.handoffs) parts.push(fmtInt(t.handoffs) + ' provider handoffs not counted');
      $('kpi-err-note').textContent = parts.join('; ');
    } else if (t.handoffs > 0) {
      setPend('kpi-err', 'unobserved');
      $('kpi-err-note').textContent = 'native provider handoffs carry no gateway-observed status';
    } else {
      setPend('kpi-err', 'no responses');
      $('kpi-err-note').textContent = t.total ? 'no status codes in this window' : 'no events in this window';
    }

    const q = (id, quant, none) => {
      if (quant.p95 != null) {
        setStat(id, fmtMs(quant.p95));
        $(id + '-note').textContent = 'p50 ' + fmtMs(quant.p50) + ' from ' + fmtInt(quant.samples) + ' routed samples';
      } else {
        setPend(id, 'no samples');
        $(id + '-note').textContent = none;
      }
    };
    q('kpi-ttft', d.latency.ttft, t.handoffs > 0 ? 'provider handoffs and unrouted requests carry none' : 'unrouted requests carry none');
    q('kpi-dur', d.latency.duration, t.handoffs > 0 ? 'provider handoffs are not timed by the gateway' : 'no timed responses in this window');

    if (t.input > 0) {
      setStat('kpi-cache', fmtPct(Math.min(t.cached, t.input), t.input));
      $('kpi-cache-note').textContent = fmtTok(t.cached) + ' cache reads of ' + fmtTok(t.input) + ' input; ' + fmtInt(t.reported) + ' events reported tokens';
    } else {
      setPend('kpi-cache', 'no input reported');
      $('kpi-cache-note').textContent = t.handoffs > 0 && t.handoffs === t.total
        ? 'native provider handoffs report no token usage'
        : fmtInt(t.reported) + ' of ' + fmtInt(t.total) + ' events reported tokens';
    }

    setStat('kpi-fail', fmtInt(t.failovers));
    $('kpi-fail-note').textContent = 'retries to another backend';

    $('leg-fo').textContent = 'Failovers (' + fmtInt(t.failovers) + ')';
    $('leg-fb').textContent = 'Classifier fallbacks (' + fmtInt(t.fallbacks) + ')';
    $('leg-pb').textContent = 'Privacy blocks (' + fmtInt(t.privacy) + ')';
  }

  // The age of the readings, and a stale marker when a refresh failed.
  function renderStale() {
    const el = $('as-of');
    const live = $('stale-live');
    const stale = !!state.dash && state.failed;
    // Only entering or leaving the stale state is announced, never each refresh.
    const said = stale ? 'The readings are stale: the latest refresh failed.' : live.textContent ? 'The readings are current again.' : '';
    if (live.textContent !== said && (stale || live.textContent)) live.textContent = said;
    if (!state.dash) { el.textContent = ''; el.classList.remove('as-of--stale'); return; }
    el.textContent = (stale ? 'Stale: last updated ' : 'Updated ') + fmtTime(state.lastAt) + (stale ? '. The latest refresh failed.' : '');
    el.classList.toggle('as-of--stale', stale);
  }

  // ---------- charts ----------

  const SERIES = ['bar-s1', 'bar-s2', 'bar-s3', 'bar-s4', 'bar-s5', 'bar-s6'];
  const METRIC_LABEL = { total: 'total tokens', uncached: 'uncached input tokens', cached: 'cache read tokens', output: 'output tokens' };

  // The charted span is the gateway's: start_ms to end_ms in 24 equal intervals.
  function axisOf(d) {
    const min = d.start, max = Math.max(d.end, d.start + 1);
    return { min, max, span: max - min };
  }

  function timeAxis(svg, tb, W, H, padL, padR) {
    const multiDay = tb.span >= 24 * 3600e3 || new Date(tb.min).toDateString() !== new Date(tb.max).toDateString();
    const lab = (ts) => (multiDay ? fmtStamp(ts) : fmtTime(ts));
    svg.appendChild(svgEl('text', { x: padL, y: H - 6, class: 'svg-value' }, lab(tb.min)));
    svg.appendChild(svgEl('text', { x: (padL + (W - padL - padR) / 2).toFixed(1), y: H - 6, 'text-anchor': 'middle', class: 'svg-value' }, lab(tb.min + tb.span / 2)));
    svg.appendChild(svgEl('text', { x: W - padR, y: H - 6, 'text-anchor': 'end', class: 'svg-value' }, lab(tb.max)));
  }

  function intervalNote(tb) {
    return BUCKETS + ' intervals of ' + fmtSpan(tb.span / BUCKETS);
  }

  // Grid divisions for a count axis: every tick lands on a whole number.
  function countDivs(maxV) {
    if (Number.isInteger(maxV)) {
      for (const d of [5, 4, 3, 2, 1]) if (maxV % d === 0) return d;
    }
    return 4;
  }

  function stackBars(svg, stacks, classes, maxV, geom, widthShare) {
    const slot = geom.plotW / BUCKETS;
    const bw = slot * widthShare;
    stacks.forEach((s, b) => {
      const x = geom.padL + slot * (b + (1 - widthShare) / 2);
      let y = geom.padT + geom.plotH;
      s.forEach((v, i) => {
        if (v <= 0) return;
        const h = (v / maxV) * geom.plotH;
        y -= h;
        svg.appendChild(svgEl('rect', { x: x.toFixed(1), y: y.toFixed(1), width: bw.toFixed(1), height: h.toFixed(1), class: classes[i] }));
      });
    });
  }

  function legendItem(sw, text) {
    const li = document.createElement('li');
    const s = document.createElement('span');
    s.className = 'swatch ' + sw;
    const nm = document.createElement('span');
    nm.textContent = text;
    li.append(s, nm);
    return li;
  }

  const OUTCOMES = [
    { key: 'ok', label: '2xx', cls: 'bar-ok', sw: 'swatch--ok', always: true },
    { key: 'client_errors', label: '4xx', cls: 'bar-warn', sw: 'swatch--warn' },
    { key: 'server_errors', label: '5xx', cls: 'bar-bad', sw: 'swatch--bad', always: true },
    { key: 'no_status', label: 'No status', cls: 'bar-none', sw: 'swatch--none' },
    { key: 'handoffs', label: 'Handed to provider', cls: 'bar-handoff', sw: 'swatch--handoff' },
  ];

  function renderRequestsChart() {
    const box = $('chart-requests');
    const legend = $('requests-legend');
    const note = $('requests-note');
    const d = state.dash;
    if (!d || !d.totals.total) {
      legend.replaceChildren();
      note.textContent = '';
      noData(box, 'No events in this window.');
      return;
    }
    const tb = axisOf(d);
    note.textContent = intervalNote(tb);
    const stacks = d.buckets.map((b) => OUTCOMES.map((o) => b[o.key]));
    let peak = 0;
    for (const s of stacks) peak = Math.max(peak, s.reduce((a, v) => a + v, 0));
    const maxV = niceMax(peak);
    const W = 720, H = 236, padL = 42, padR = 8, padT = 8, padB = 22;
    const geom = { padL, padT, plotW: W - padL - padR, plotH: H - padT - padB };
    const t = d.totals;
    const svg = svgEl('svg', {
      viewBox: `0 0 ${W} ${H}`, role: 'img',
      'aria-label': 'Requests per interval, stacked by outcome: ' + fmtInt(t.ok) + ' with status 2xx, ' + fmtInt(t.client_errors) + ' with 4xx, ' +
        fmtInt(t.server_errors) + ' with 5xx, ' + fmtInt(t.no_status) + ' with no status, ' + fmtInt(t.handoffs) + ' handed to the native provider unobserved',
    });
    const divs = countDivs(maxV);
    for (let g = 0; g <= divs; g++) {
      const y = padT + geom.plotH - (geom.plotH * g) / divs;
      svg.appendChild(svgEl('line', { x1: padL, x2: W - padR, y1: y, y2: y, class: 'gridline' }));
      svg.appendChild(svgEl('text', { x: padL - 6, y: y + 4, 'text-anchor': 'end', class: 'svg-value' }, fmtInt((maxV * g) / divs)));
    }
    stackBars(svg, stacks, OUTCOMES.map((o) => o.cls), maxV, geom, 0.68);
    timeAxis(svg, tb, W, H, padL, padR);
    box.replaceChildren(svg);
    legend.replaceChildren(...OUTCOMES.filter((o) => o.always || t[o.key] > 0).map((o) => legendItem(o.sw, o.label + ' (' + fmtInt(t[o.key]) + ')')));
  }

  function renderLatencyChart() {
    const box = $('chart-latency');
    const legend = $('latency-legend');
    const note = $('latency-note');
    const d = state.dash;
    const nT = d ? d.latency.ttft.samples : 0, nD = d ? d.latency.duration.samples : 0;
    if (!d || (!nT && !nD)) {
      legend.replaceChildren();
      note.textContent = '';
      noData(box, d && d.totals.total ? 'No upstream latency reported in this window; unrouted failures and native provider handoffs carry none.' : 'No events in this window.');
      return;
    }
    const tb = axisOf(d);
    note.textContent = intervalNote(tb);
    const pT = d.buckets.map((b) => b.ttftP95);
    const pD = d.buckets.map((b) => b.durationP95);
    let peak = 0;
    for (const v of pT.concat(pD)) if (v != null && v > peak) peak = v;
    const maxV = niceMax(peak);
    const W = 480, H = 236, padL = 54, padR = 8, padT = 8, padB = 22;
    const plotW = W - padL - padR, plotH = H - padT - padB;
    const svg = svgEl('svg', {
      viewBox: `0 0 ${W} ${H}`, role: 'img',
      'aria-label': 'Upstream latency p95 per interval: time to first token from ' + fmtInt(nT) + ' samples, p95 ' + fmtMs(d.latency.ttft.p95) +
        ', and full duration from ' + fmtInt(nD) + ' samples, p95 ' + fmtMs(d.latency.duration.p95) + '; intervals without samples are left as gaps',
    });
    for (let g = 0; g <= 4; g++) {
      const y = padT + plotH - (plotH * g) / 4;
      svg.appendChild(svgEl('line', { x1: padL, x2: W - padR, y1: y, y2: y, class: 'gridline' }));
      svg.appendChild(svgEl('text', { x: padL - 6, y: y + 4, 'text-anchor': 'end', class: 'svg-value' }, fmtMs((maxV * g) / 4)));
    }
    const slot = plotW / BUCKETS;
    const drawSeries = (vals, lineCls, dotCls) => {
      let path = '';
      let pen = false;
      vals.forEach((v, i) => {
        if (v == null) { pen = false; return; }
        const x = padL + slot * (i + 0.5);
        const y = padT + plotH - (v / maxV) * plotH;
        path += (pen ? ' L ' : ' M ') + x.toFixed(1) + ' ' + y.toFixed(1);
        pen = true;
        svg.appendChild(svgEl('circle', { cx: x.toFixed(1), cy: y.toFixed(1), r: 2.5, class: dotCls }));
      });
      if (path) svg.appendChild(svgEl('path', { d: path.trim(), class: lineCls }));
    };
    drawSeries(pD, 'line-lat2', 'dot-lat2');
    drawSeries(pT, 'line-lat', 'dot-lat');
    timeAxis(svg, tb, W, H, padL, padR);
    box.replaceChildren(svg);
    legend.replaceChildren(legendItem('swatch--lat', 'TTFT p95 (' + fmtInt(nT) + ' samples)'), legendItem('swatch--lat2', 'Duration p95 (' + fmtInt(nD) + ' samples)'));
  }

  // ---------- breakdowns ----------

  function applyQuickFilter(kind, value) {
    state.filters[kind] = state.filters[kind] === value ? '' : value;
    const input = $('f-' + kind);
    if (input) input.value = state.filters[kind];
    refetch();
  }

  function renderGroupBreakdown(boxId, bd, filterKind) {
    const box = $(boxId);
    const d = state.dash;
    if (!d || !d.totals.total || !bd.rows.length) {
      noData(box, 'No events in this window.');
      return;
    }
    const maxT = Math.max(1, ...bd.rows.map((r) => r.total));
    const wrap = document.createElement('div');
    wrap.className = 'bk-rows';
    for (const r of bd.rows) {
      const canFilter = !!filterKind && r.name !== 'unlabeled' && r.name !== 'unrouted';
      const row = document.createElement(canFilter ? 'button' : 'div');
      row.className = 'bk-row' + (canFilter ? ' bk-row--btn' : '');
      const ok = Math.max(0, r.total - r.errors - r.handoffs);
      const label = r.name + ': ' + fmtInt(r.total) + ' requests, ' + fmtInt(r.errors) + ' failed' + (r.handoffs ? ', ' + fmtInt(r.handoffs) + ' handed to the native provider' : '');
      if (canFilter) {
        row.type = 'button';
        row.dataset.filter = filterKind + ':' + r.name;
        row.setAttribute('aria-pressed', String(state.filters[filterKind] === r.name));
        row.setAttribute('aria-label', (state.filters[filterKind] === r.name ? 'Remove the filter for ' : 'Filter the window to ') + filterKind + ' ' + label);
        row.addEventListener('click', () => applyQuickFilter(filterKind, r.name));
      }
      const nm = document.createElement('span');
      nm.className = 'bk-name';
      nm.textContent = r.name;
      const bar = document.createElement('span');
      bar.className = 'bk-bar';
      bar.setAttribute('aria-hidden', 'true');
      for (const [v, cls] of [[ok, 'bk-seg--ok'], [r.handoffs, 'bk-seg--handoff'], [r.errors, 'bk-seg--bad']]) {
        const seg = document.createElement('span');
        seg.className = 'bk-seg ' + cls;
        seg.style.width = ((v / maxT) * 100).toFixed(1) + '%';
        bar.appendChild(seg);
      }
      const val = document.createElement('span');
      val.className = 'bk-val measured';
      const parts = [fmtInt(r.total)];
      if (r.errors) parts.push(fmtInt(r.errors) + ' failed');
      if (r.handoffs) parts.push(fmtInt(r.handoffs) + ' handed off');
      val.textContent = parts.join(', ');
      row.append(nm, bar, val);
      wrap.appendChild(row);
    }
    box.replaceChildren(wrap);
    const more = bd.totalGroups - bd.rows.length;
    if (more > 0) {
      const p = document.createElement('p');
      p.className = 'bk-more';
      p.textContent = fmtInt(more) + ' more not shown';
      box.appendChild(p);
    }
  }

  function renderStatusBreakdown() {
    const box = $('bk-status');
    const d = state.dash;
    if (!d || !d.groups.status.length) {
      noData(box, 'No events in this window.');
      return;
    }
    const wrap = document.createElement('div');
    wrap.className = 'status-chips';
    for (const { name, count } of d.groups.status) {
      if (name === 'handoff' || name === 'none' || !validStatus(name)) {
        // A handoff's status 0 is a marker, not a code: it never becomes a filter.
        const s = document.createElement('span');
        s.className = 'chip measured' + (name === 'handoff' ? ' chip--handoff' : '');
        s.textContent = (name === 'handoff' ? 'Handed to provider' : name === 'none' ? 'No status' : name) + ' (' + fmtInt(count) + ')';
        wrap.appendChild(s);
        continue;
      }
      const n = Number(name);
      const tone = n >= 500 ? ' chip--bad' : n >= 400 ? ' chip--warn' : n >= 200 && n < 300 ? ' chip--ok' : '';
      const b = document.createElement('button');
      b.type = 'button';
      b.className = 'chip chip--btn' + tone;
      b.dataset.filter = 'status:' + name;
      b.setAttribute('aria-pressed', String(state.filters.status === name));
      b.setAttribute('aria-label', (state.filters.status === name ? 'Remove the filter for status ' : 'Filter the window to status ') + name + ', ' + fmtInt(count) + ' events');
      b.textContent = name + ' (' + fmtInt(count) + ')';
      b.addEventListener('click', () => applyQuickFilter('status', name));
      wrap.appendChild(b);
    }
    box.replaceChildren(wrap);
  }

  // ---------- token and mix charts ----------

  function renderTokensChart() {
    const box = $('chart-tokens');
    const legend = $('tokens-legend');
    const d = state.dash;
    const series = d ? d.tokens[state.tokenGroup][state.tokenMetric] : [];
    if (!d || !d.totals.reported || !series.length) {
      legend.replaceChildren();
      noData(box, d && d.totals.total
        ? 'No token usage reported for the ' + fmtInt(d.totals.total) + ' events in this window. Unrouted and failed requests and native provider handoffs report none.'
        : 'No events in this window.');
      return;
    }
    const tb = axisOf(d);
    const stacks = Array.from({ length: BUCKETS }, (_, b) => series.map((s) => s.values[b]));
    let peak = 0;
    for (const s of stacks) peak = Math.max(peak, s.reduce((a, v) => a + v, 0));
    if (peak <= 0) {
      legend.replaceChildren();
      emptyNote(box, 'Every reported value for ' + METRIC_LABEL[state.tokenMetric] + ' is zero in this window.');
      return;
    }
    const maxV = niceMax(peak);
    const W = 720, H = 220, padL = 44, padR = 8, padT = 8, padB = 22;
    const geom = { padL, padT, plotW: W - padL - padR, plotH: H - padT - padB };
    const totals = series.map((s) => s.values.reduce((a, v) => a + v, 0));
    const svg = svgEl('svg', {
      viewBox: `0 0 ${W} ${H}`, role: 'img',
      'aria-label': 'Stacked ' + METRIC_LABEL[state.tokenMetric] + ' per interval by ' + state.tokenGroup + ': ' +
        series.map((s, i) => (s.other ? 'all others' : s.name) + ' ' + fmtTok(totals[i])).join(', '),
    });
    for (let g = 0; g <= 3; g++) {
      const y = padT + geom.plotH - (geom.plotH * g) / 3;
      svg.appendChild(svgEl('line', { x1: padL, x2: W - padR, y1: y, y2: y, class: 'gridline' }));
      svg.appendChild(svgEl('text', { x: padL - 6, y: y + 4, 'text-anchor': 'end', class: 'svg-value' }, fmtTok((maxV * g) / 3)));
    }
    stackBars(svg, stacks, series.map((_, i) => SERIES[i % SERIES.length]), maxV, geom, 0.68);
    timeAxis(svg, tb, W, H, padL, padR);
    box.replaceChildren(svg);
    legend.replaceChildren(...series.map((s, i) => legendItem('swatch--s' + ((i % SERIES.length) + 1), (s.other ? 'All others' : s.name) + ' (' + fmtTok(totals[i]) + ')')));
  }

  function renderReliabilityChart() {
    const box = $('chart-reliability');
    const d = state.dash;
    if (!d || !d.totals.total) {
      noData(box, 'No events in this window.');
      return;
    }
    const tb = axisOf(d);
    const stacks = d.buckets.map((b) => [b.failovers, b.fallbacks, b.privacy]);
    let peak = 0;
    for (const s of stacks) peak = Math.max(peak, s[0] + s[1] + s[2]);
    const countMax = niceMax(peak);
    const W = 720, H = 220, padL = 40, padR = 44, padT = 8, padB = 22;
    const geom = { padL, padT, plotW: W - padL - padR, plotH: H - padT - padB };
    const t = d.totals;
    const svg = svgEl('svg', {
      viewBox: `0 0 ${W} ${H}`, role: 'img',
      'aria-label': 'Reliability over time: ' + fmtInt(t.failovers) + ' failovers, ' + fmtInt(t.fallbacks) + ' classifier fallbacks and ' + fmtInt(t.privacy) +
        ' privacy blocks stacked per interval against the left axis; the line is cache hit percent of input tokens against the right axis' +
        (t.input > 0 ? ', ' + fmtPct(t.cached, t.input) + ' across the window' : ', with no input tokens reported'),
    });
    const rdivs = countDivs(countMax) === 4 ? 2 : countDivs(countMax);
    for (let g = 0; g <= rdivs; g++) {
      const y = padT + geom.plotH - (geom.plotH * g) / rdivs;
      svg.appendChild(svgEl('line', { x1: padL, x2: W - padR, y1: y, y2: y, class: 'gridline' }));
      svg.appendChild(svgEl('text', { x: padL - 6, y: y + 4, 'text-anchor': 'end', class: 'svg-value' }, fmtInt((countMax * g) / rdivs)));
      svg.appendChild(svgEl('text', { x: W - padR + 6, y: y + 4, class: 'svg-value svg-cache' }, Math.round((100 * g) / rdivs) + '%'));
    }
    stackBars(svg, stacks, ['bar-bad', 'bar-warn', 'bar-cool'], countMax, geom, 0.56);
    // Cache-hit line: only intervals that saw input tokens get a point.
    const slot = geom.plotW / BUCKETS;
    let path = '';
    let pen = false;
    d.buckets.forEach((b, i) => {
      if (b.input <= 0) { pen = false; return; }
      const pct = (Math.min(b.cached, b.input) / b.input) * 100;
      const x = padL + slot * (i + 0.5);
      const y = padT + geom.plotH - (pct / 100) * geom.plotH;
      path += (pen ? ' L ' : ' M ') + x.toFixed(1) + ' ' + y.toFixed(1);
      pen = true;
      svg.appendChild(svgEl('circle', { cx: x.toFixed(1), cy: y.toFixed(1), r: 2.5, class: 'dot-cache' }));
    });
    if (path) svg.appendChild(svgEl('path', { d: path.trim(), class: 'line-cache' }));
    timeAxis(svg, tb, W, H, padL, padR);
    box.replaceChildren(svg);
  }

  // Share of the window's events per tier or stage. The gateway sends at most
  // six groups; any remainder is named, never folded into a shown group.
  function renderDistribution(boxId, list, label) {
    const box = $(boxId);
    const d = state.dash;
    if (!d || !d.totals.total || !list.length) {
      noData(box, 'No events in this window.');
      return;
    }
    const total = d.totals.total;
    const shown = list.reduce((a, s) => a + s.count, 0);
    const W = 640, H = 28;
    const svg = svgEl('svg', {
      viewBox: `0 0 ${W} ${H}`, role: 'img',
      'aria-label': 'Share of ' + fmtInt(total) + ' events by ' + label + ': ' + list.map((s) => s.name + ' ' + fmtPct(s.count, total)).join(', '),
    });
    let x = 0;
    list.forEach((s, i) => {
      const w = (s.count / total) * W;
      svg.appendChild(svgEl('rect', { x: x.toFixed(1), y: 2, width: Math.max(w - 1, 1).toFixed(1), height: 24, class: SERIES[i % SERIES.length] }));
      x += w;
    });
    const legend = document.createElement('ul');
    legend.className = 'dist-legend';
    list.forEach((s, i) => {
      const li = document.createElement('li');
      const sw = document.createElement('span');
      sw.className = 'swatch swatch--s' + ((i % SERIES.length) + 1);
      const nm = document.createElement('span');
      nm.textContent = s.name;
      const val = document.createElement('span');
      val.className = 'measured';
      val.textContent = fmtInt(s.count) + ' (' + ((s.count / total) * 100).toFixed(0) + '%)';
      li.append(sw, nm, val);
      legend.appendChild(li);
    });
    box.replaceChildren(svg, legend);
    if (total > shown) {
      const p = document.createElement('p');
      p.className = 'bk-more';
      p.textContent = fmtInt(total - shown) + ' events in other ' + label + 's not shown';
      box.appendChild(p);
    }
  }

  function hBarChart(box, rows, opts) {
    const vals = rows.map((r) => r.value).filter((v) => v != null);
    if (!state.dash || !vals.length) {
      noData(box, opts.emptyMsg);
      return;
    }
    const maxV = Math.max(...vals, opts.refValue || 0) * 1.08 || 1;
    const rowH = 28, W = 640, padL = 118, padR = 70, padB = opts.refValue ? 18 : 4;
    const H = rows.length * rowH + 6 + padB;
    const plotW = W - padL - padR;
    const svg = svgEl('svg', {
      viewBox: `0 0 ${W} ${H}`, role: 'img',
      'aria-label': opts.ariaLabel + ': ' + rows.map((r) => r.label + ' ' + (r.value == null ? 'no samples' : fmtMs(r.value))).join(', '),
    });
    rows.forEach((r, i) => {
      const y = 4 + i * rowH;
      svg.appendChild(svgEl('text', { x: padL - 8, y: y + 14, 'text-anchor': 'end', class: 'svg-label' }, r.label));
      if (r.value == null) {
        svg.appendChild(svgEl('text', { x: padL, y: y + 14, class: 'svg-value' }, 'no samples'));
        return;
      }
      const w = Math.max((r.value / maxV) * plotW, 1);
      svg.appendChild(svgEl('rect', { x: padL, y: y + 2, width: w.toFixed(1), height: 16, rx: 2, class: opts.barClass || 'bar-lat' }));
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
    const d = state.dash;
    const dec = d ? d.latency.decision : { samples: 0, p50: null, p95: null };
    $('decision-note').textContent = d ? fmtInt(dec.samples) + ' timed decisions; every decision counts, provider handoffs included' : '';
    hBarChart($('chart-decision'), [
      { label: 'Decision p50', value: dec.p50 },
      { label: 'Decision p95', value: dec.p95 },
    ], {
      refValue: state.timeoutMs,
      refLabel: state.timeoutMs ? 'timeout ' + fmtMs(state.timeoutMs) : '',
      barClass: 'bar-cool',
      ariaLabel: 'Decision latency percentiles' + (state.timeoutMs ? ' against the ' + fmtMs(state.timeoutMs) + ' decision timeout' : ''),
      emptyMsg: d && d.totals.total ? 'No decisions were timed in this window.' : 'No events in this window.',
    });
    const ttft = d ? d.latency.ttft : { p50: null, p95: null };
    const dur = d ? d.latency.duration : { p50: null, p95: null };
    hBarChart($('chart-upstream'), [
      { label: 'TTFT p50', value: ttft.p50 },
      { label: 'TTFT p95', value: ttft.p95 },
      { label: 'Duration p50', value: dur.p50 },
      { label: 'Duration p95', value: dur.p95 },
    ], {
      barClass: 'bar-lat',
      ariaLabel: 'Upstream time to first token and duration percentiles, gateway-observed routed requests only',
      emptyMsg: d && d.totals.total ? 'No upstream timings in this window; unrouted failures and provider handoffs carry none.' : 'No events in this window.',
    });
  }

  // ---------- trace table ----------

  function statusChip(status) {
    const span = document.createElement('span');
    if (status == null) {
      span.className = 'chip measured';
      span.textContent = 'none';
    } else {
      const tone = status >= 500 ? ' chip--bad' : status >= 400 ? ' chip--warn' : status >= 200 && status < 300 ? ' chip--ok' : '';
      span.className = 'chip measured' + tone;
      span.textContent = String(status);
    }
    return span;
  }

  function detailCell(e) {
    const td = document.createElement('td');
    td.colSpan = 9;
    const dl = document.createElement('dl');
    dl.className = 'detail-grid';
    const reported = tokensReported(e);
    const tok = (v) => (isHandoff(e) ? 'not observed' : reported ? fmtInt(v) : 'not reported');
    const ttft = upstreamSample(e, 'ttft_ms');
    // Full local paths from the event never render; the bound workspace
    // display name stands in for them.
    const pairs = [
      ['Event id', e.id, true],
      ['Recorded', e.timestamp ? fmtStamp(e.timestamp) + ', ' + fmtTime(e.timestamp) : '', true],
      ['Workspace', state.workspaceName || 'not reported yet', true],
      ['Protocol', e.protocol, true],
    ];
    if (typeof e.destination === 'string' && e.destination) {
      pairs.push(['Destination',
        isHandoff(e)
          ? "handed to the harness's native provider; the gateway observed only the routing decision, not the downstream result"
          : isBlock(e) ? 'blocked by gateway policy; no upstream request was made'
            : e.destination === 'local' ? 'local inference, observed by the gateway'
              : e.destination, false]);
    }
    pairs.push(['Cache hit', isHandoff(e) ? 'not observed' : cacheHitOf(e), true]);
    if (typeof e.work_type === 'string' && e.work_type) pairs.push(['Work type', e.work_type, true]);
    if (typeof e.selected_model === 'string' && e.selected_model && e.selected_model !== e.backend) pairs.push(['Selected model', e.selected_model, true]);
    const jobId = e.extensions?.images?.job_id ?? e.job_id;
    if (typeof jobId === 'string' && jobId) pairs.push(['Job id', jobId, true]);
    if (e.matched_rule) pairs.push(['Matched rule', e.matched_rule, true]);
    if (!(e.matched_rule && e.reason === 'Matched work rule ' + e.matched_rule)) pairs.push(['Reason', e.reason, false]);
    pairs.push(
      ['Confidence', typeof e.confidence === 'number' ? e.confidence.toFixed(2) : 'not scored', true],
      ['Decision backend', e.decision_backend, false],
      ['Decision time', typeof e.decision_ms === 'number' && e.decision_ms >= 0 ? fmtMs(e.decision_ms) : 'not timed', true],
      ['Time to first token',
        ttft != null ? fmtMs(ttft)
          : isHandoff(e) ? 'not observed; the native provider handled this request'
            : e.backend ? 'not reported by the backend'
              : 'none; no backend handled this request', true],
      ['Total request time at the gateway',
        isHandoff(e) ? 'not observed'
          : typeof e.duration_ms === 'number' && e.duration_ms > 0 ? fmtMs(e.duration_ms) : 'not timed', true],
      ['Input tokens', tok(e.input_tokens), true],
      ['Cache read tokens', tok(e.cache_read_tokens), true],
      ['Output tokens', tok(e.output_tokens), true],
    );
    // A managed native session's receipt: the harness's own report, kept apart from gateway measurements.
    const n = e.native && typeof e.native === 'object' ? e.native : null;
    if (n) {
      if (typeof n.status === 'string' && n.status) pairs.push(['Native outcome', n.status, true]);
      if (typeof n.model === 'string' && n.model) pairs.push(['Native model', n.model, true]);
      if (typeof n.elapsed_ms === 'number') pairs.push(['Native elapsed', fmtMs(n.elapsed_ms), true]);
      if (typeof n.input_tokens === 'number') pairs.push(['Native input tokens', fmtInt(n.input_tokens), true]);
      if (typeof n.output_tokens === 'number') pairs.push(['Native output tokens', fmtInt(n.output_tokens), true]);
    }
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
        const reason = document.createElement('span');
        reason.textContent = a.reason == null || a.reason === '' ? 'no reason recorded' : String(a.reason);
        li.append(backend, statusChip(typeof a.status === 'number' ? a.status : null), reason);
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
    if (isHandoff(e)) addFlag('handed to provider', 'chip--handoff');
    if (isBlock(e) && !e.privacy_blocked) addFlag('blocked by policy', 'chip--bad');
    if (e.decision_fallback) addFlag('classifier fallback', 'chip--warn');
    if (e.privacy_blocked) addFlag('privacy blocked', 'chip--bad');
    if ((e.failovers || 0) > 0) addFlag(fmtInt(e.failovers) + ' failover' + (e.failovers > 1 ? 's' : ''), 'chip--bad');
    if (flags.children.length) td.appendChild(flags);
    return td;
  }

  function toggleTrace(e) {
    if (state.expanded.has(e.id)) {
      state.expanded.delete(e.id);
      state.kept.delete(e.id);
    } else {
      state.expanded.add(e.id);
      state.kept.set(e.id, { event: e, page: state.page.index });
    }
    renderTable();
  }

  function traceRows(e, frag, keptNote) {
    const tr = document.createElement('tr');
    if (state.fresh.has(e.id)) tr.classList.add('trace-row--new');
    const obs = observedStatus(e);
    if (obs != null && obs >= 400) tr.classList.add('trace-row--err');
    const expanded = state.expanded.has(e.id);

    const tdExpand = document.createElement('td');
    const b = document.createElement('button');
    b.type = 'button';
    b.className = 'expand-btn';
    b.dataset.trace = e.id;
    b.textContent = expanded ? '−' : '+';
    b.setAttribute('aria-expanded', String(expanded));
    b.setAttribute('aria-label', (expanded ? 'Hide' : 'Show') + ' details for the ' + (e.harness || 'unlabeled') + ' event at ' + fmtTime(e.timestamp));
    b.addEventListener('click', () => toggleTrace(e));
    tdExpand.appendChild(b);
    tr.appendChild(tdExpand);

    const tdTime = document.createElement('td');
    tdTime.className = 'measured';
    tdTime.textContent = fmtTime(e.timestamp);
    tr.appendChild(tdTime);
    const cells = [
      e.harness || 'unlabeled',
      e.tier || 'unlabeled',
      e.stage || 'unlabeled',
      isHandoff(e) ? 'native provider' : isBlock(e) && !e.backend ? 'blocked' : e.backend || 'unrouted',
    ];
    for (const text of cells) {
      const td = document.createElement('td');
      td.textContent = text;
      tr.appendChild(td);
    }
    const tdStatus = document.createElement('td');
    if (isHandoff(e)) {
      const span = document.createElement('span');
      span.className = 'chip measured chip--handoff';
      span.textContent = 'handed off';
      tdStatus.appendChild(span);
    } else {
      tdStatus.appendChild(statusChip(obs));
    }
    tr.appendChild(tdStatus);
    const tdTok = document.createElement('td');
    tdTok.className = 'measured num';
    if (isHandoff(e)) {
      tdTok.textContent = 'not observed';
      tdTok.classList.add('cell-dim');
    } else if (tokensReported(e)) {
      tdTok.textContent = fmtTok((e.input_tokens || 0) + (e.output_tokens || 0));
    } else {
      tdTok.textContent = 'unreported';
      tdTok.classList.add('cell-dim');
    }
    tr.appendChild(tdTok);
    const tdDur = document.createElement('td');
    tdDur.className = 'measured num';
    tdDur.title = 'Total request time at the gateway';
    if (isHandoff(e)) {
      tdDur.textContent = 'not observed';
      tdDur.classList.add('cell-dim');
    } else {
      tdDur.textContent = typeof e.duration_ms === 'number' && e.duration_ms > 0 ? fmtMs(e.duration_ms) : 'not timed';
    }
    tr.appendChild(tdDur);
    if (keptNote) tr.classList.add('trace-row--kept');
    frag.appendChild(tr);
    if (expanded) {
      const dtr = document.createElement('tr');
      dtr.className = 'detail-row';
      dtr.appendChild(detailCell(e));
      frag.appendChild(dtr);
    }
  }

  function renderTable() {
    const body = $('trace-body');
    const keptBody = $('trace-kept');
    const empty = $('traces-empty');
    const focused = document.activeElement && document.activeElement.dataset ? document.activeElement.dataset.trace : null;
    const rows = state.page.events;
    const onPage = new Set(rows.map((e) => e.id));

    // An open trace that a refresh pushed off this page stays open here.
    const kept = [];
    for (const id of state.expanded) {
      const k = state.kept.get(id);
      if (k && k.page === state.page.index && !onPage.has(id)) kept.push(k.event);
    }
    const kfrag = document.createDocumentFragment();
    if (kept.length) {
      const tr = document.createElement('tr');
      tr.className = 'trace-kept-head';
      const th = document.createElement('th');
      th.colSpan = 9;
      th.scope = 'rowgroup';
      th.textContent = kept.length === 1 ? 'Kept open: this trace has moved off the current page' : 'Kept open: these traces have moved off the current page';
      tr.appendChild(th);
      kfrag.appendChild(tr);
      for (const e of kept) traceRows(e, kfrag, true);
    }
    keptBody.replaceChildren(kfrag);
    keptBody.hidden = !kept.length;

    if (rows.length) {
      empty.hidden = true;
    } else {
      empty.hidden = false;
      empty.textContent = state.page.turning ? 'Loading traces.'
        : !state.dash
          ? (state.failed ? 'Unknown: the gateway has not answered for this window.' : 'Waiting for the first load from the gateway.')
          : state.page.index > 0 ? 'No older traces on this page. Go back to newer traces.'
          : 'No events in this window. Send a request through the gateway, or widen the filters.';
    }
    const frag = document.createDocumentFragment();
    for (const e of rows) traceRows(e, frag, false);
    body.replaceChildren(frag);
    state.fresh.clear();
    if (focused) $('trace-table').querySelector('[data-trace="' + CSS.escape(focused) + '"]')?.focus({ preventScroll: true });
    renderPager();
  }

  function renderPager() {
    const idx = state.page.index;
    const n = state.page.events.length;
    const total = state.dash ? state.dash.totals.total : null;
    let text;
    if (!state.dash) text = '';
    else if (idx === 0) text = n ? 'Newest ' + fmtInt(n) + ' of ' + fmtInt(total) + ' traces in this window, updating live' : '';
    else text = 'Page ' + (idx + 1) + ': ' + fmtInt(n) + ' older traces of ' + fmtInt(total) + ' in this window';
    $('pager-status').textContent = text;
    // Buttons stay enabled while a page loads so keyboard focus is never dropped.
    $('pager-newest').disabled = idx === 0;
    $('pager-newer').disabled = idx === 0;
    $('pager-older').disabled = !state.page.next;
    $('pager').hidden = !state.dash || (idx === 0 && !state.page.next);
  }

  function goPage(dir) {
    const p = state.page;
    if (dir === 'older') {
      if (!p.next) return;
      p.cursors = p.cursors.slice(0, p.index);
      p.cursors.push(p.next);
      p.index++;
    } else if (dir === 'newer') {
      if (p.index === 0) return;
      p.index--;
      p.cursors = p.cursors.slice(0, p.index);
    } else {
      p.index = 0;
      p.cursors = [];
    }
    p.events = [];
    p.next = '';
    p.turning = true;
    renderTable();
    refresh();
  }

  function renderAll() {
    renderReadings();
    renderStale();
    renderRequestsChart();
    renderLatencyChart();
    renderGroupBreakdown('bk-harness', state.dash ? state.dash.groups.harness : { rows: [], totalGroups: 0 }, 'harness');
    renderGroupBreakdown('bk-backend', state.dash ? state.dash.groups.backend : { rows: [], totalGroups: 0 }, null);
    renderStatusBreakdown();
    renderTokensChart();
    renderReliabilityChart();
    renderDistribution('chart-tier', state.dash ? state.dash.groups.tier : [], 'tier');
    renderDistribution('chart-stage', state.dash ? state.dash.groups.stage : [], 'stage');
    renderLatency();
    renderTable();
    renderOptions();
  }

  // ---------- filter pills ----------

  function pillBtn(label, aria, onRemove) {
    const b = document.createElement('button');
    b.type = 'button';
    b.className = 'pill';
    b.setAttribute('aria-label', 'Remove filter: ' + aria);
    const t = document.createElement('span');
    t.textContent = label;
    const x = document.createElement('span');
    x.className = 'pill-x';
    x.setAttribute('aria-hidden', 'true');
    x.textContent = '×';
    b.append(t, x);
    b.addEventListener('click', onRemove);
    return b;
  }

  function dropTime(which) {
    state.filters[which] = '';
    $('f-' + which).value = '';
    if (!state.filters.since && !state.filters.until) state.range = DEFAULT_RANGE;
    syncRangeButtons();
    refetch();
  }

  function renderPills() {
    const bar = $('pills');
    const frag = document.createDocumentFragment();
    if (state.range === 'custom') {
      if (state.filters.since) frag.appendChild(pillBtn('from ' + fmtStamp(state.filters.since), 'custom start time', () => dropTime('since')));
      if (state.filters.until) frag.appendChild(pillBtn('to ' + fmtStamp(state.filters.until), 'custom end time', () => dropTime('until')));
    }
    for (const k of FILTER_KEYS) {
      if (!state.filters[k]) continue;
      const v = state.filters[k];
      frag.appendChild(pillBtn(k + ' ' + v, k + ' ' + v, () => {
        state.filters[k] = '';
        const input = $('f-' + k);
        if (input) input.value = '';
        refetch();
      }));
    }
    bar.replaceChildren(frag);
    bar.hidden = !bar.children.length;
  }

  // ---------- time picker ----------

  function syncRangeButtons() {
    for (const b of document.querySelectorAll('.seg-btn[data-range]')) {
      b.setAttribute('aria-pressed', String(state.range === b.dataset.range));
    }
    $('range-custom').setAttribute('aria-pressed', String(state.range === 'custom'));
  }

  function openRangePop() {
    $('range-pop').hidden = false;
    $('range-custom').setAttribute('aria-expanded', 'true');
    $('range-error').textContent = '';
    $('f-since').focus();
  }

  function closeRangePop() {
    $('range-pop').hidden = true;
    $('range-custom').setAttribute('aria-expanded', 'false');
  }

  function setRange(r) {
    state.range = r;
    state.filters.since = '';
    state.filters.until = '';
    $('f-since').value = '';
    $('f-until').value = '';
    closeRangePop();
    syncRangeButtons();
    refetch();
  }

  function applyCustomRange() {
    const s = toRFC3339($('f-since').value);
    const u = toRFC3339($('f-until').value);
    if (s && u && Date.parse(s) > Date.parse(u)) {
      $('range-error').textContent = 'The start must be before the end.';
      $('f-since').setAttribute('aria-invalid', 'true');
      $('f-since').focus();
      return;
    }
    $('f-since').removeAttribute('aria-invalid');
    state.filters.since = s;
    state.filters.until = u;
    state.range = s || u ? 'custom' : DEFAULT_RANGE;
    closeRangePop();
    syncRangeButtons();
    refetch();
  }

  // ---------- filters and chrome ----------

  function syncTokenButtons() {
    $('tokens-g-tier').setAttribute('aria-pressed', String(state.tokenGroup === 'tier'));
    $('tokens-g-model').setAttribute('aria-pressed', String(state.tokenGroup === 'model'));
    for (const m of TOKEN_METRICS) $('tokens-m-' + m).setAttribute('aria-pressed', String(state.tokenMetric === m));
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
      const status = $('f-status').value.trim();
      if (status && !validStatus(status)) {
        $('f-status-error').textContent = 'Enter a three-digit HTTP status from 100 to 599, or leave it empty.';
        $('f-status').setAttribute('aria-invalid', 'true');
        $('f-status').focus();
        return;
      }
      $('f-status-error').textContent = '';
      $('f-status').removeAttribute('aria-invalid');
      state.filters.harness = $('f-harness').value.trim();
      state.filters.tier = $('f-tier').value.trim();
      state.filters.stage = $('f-stage').value;
      state.filters.status = status;
      refetch();
    });
    $('f-clear').addEventListener('click', () => {
      $('filters').reset();
      $('f-status-error').textContent = '';
      $('f-status').removeAttribute('aria-invalid');
      for (const k of FILTER_KEYS) state.filters[k] = '';
      refetch();
    });
    $('load-retry').addEventListener('click', retryLoads);
    $('pager-newest').addEventListener('click', () => goPage('newest'));
    $('pager-newer').addEventListener('click', () => goPage('newer'));
    $('pager-older').addEventListener('click', () => goPage('older'));

    const toggle = $('sidebar-toggle');
    const setSidebar = (open) => {
      document.body.classList.toggle('sidebar-open', open);
      toggle.setAttribute('aria-expanded', String(open));
    };
    setSidebar(window.innerWidth > 900);
    toggle.addEventListener('click', () => setSidebar(!document.body.classList.contains('sidebar-open')));

    for (const b of document.querySelectorAll('.seg-btn[data-range]')) b.addEventListener('click', () => setRange(b.dataset.range));
    $('range-custom').addEventListener('click', () => {
      if ($('range-pop').hidden) openRangePop();
      else closeRangePop();
    });
    $('range-apply').addEventListener('click', applyCustomRange);
    $('range-close').addEventListener('click', closeRangePop);
    $('range-pop').addEventListener('keydown', (e) => {
      if (e.key === 'Escape') {
        closeRangePop();
        $('range-custom').focus();
      }
    });
    document.addEventListener('click', (e) => {
      if ($('range-pop').hidden) return;
      if (!e.target.closest('.picker')) closeRangePop();
    });

    $('tokens-g-tier').addEventListener('click', () => setTokenGroup('tier'));
    $('tokens-g-model').addEventListener('click', () => setTokenGroup('model'));
    for (const m of TOKEN_METRICS) $('tokens-m-' + m).addEventListener('click', () => setTokenMetric(m));

    document.addEventListener('visibilitychange', () => { if (document.visibilityState === 'visible') tick(); });
  }

  // ---------- boot ----------

  async function boot() {
    $('tz-note').textContent = 'times local, ' + tzText();
    for (const id of ['leg-fo', 'leg-fb', 'leg-pb']) $(id).dataset.label = $(id).textContent;
    const ticket = extractTicket(); // scrubbed from the fragment before anything else runs
    readURL();
    writeURL(); // rebuild the query from known state: legacy root/exact/mode values vanish
    bindUI();
    renderWorkspace();
    renderAll(); // paint the waiting states before the first byte arrives
    setInterval(tick, TICK_MS);
    if (ticket) {
      clearView(); // a stale saved view never outlives a fresh ticket
      const ok = await exchangeTicket(ticket);
      if (!ok) { showAuth(); return; }
    } else {
      state.view = readStoredView();
      if (!state.view) { showAuth(); return; }
    }
    $('auth').hidden = true;
    loadPaths();
    connectStream(); // the first snapshot follows the stream's onopen
  }

  boot();
})();
