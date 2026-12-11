'use strict';
// window.RouterOps: the one authenticated POST to /api/operations that
// operations.js and the all-time stats in app.js use. The body never carries
// a cwd: the gateway binds the request to the session's workspace.
(() => {
  const OPS_PATH = '/api/operations';

  function httpError(r) {
    const e = new Error('status ' + r.status);
    e.status = r.status;
    if (r.status === 401) e.unauthorized = true;
    return e;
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

  window.RouterOps = Object.freeze({
    post: (fetchFn, command, action, args, signal) => opsPost(fetchFn, command, action, args, signal),
    key: requestKey,
  });
})();
