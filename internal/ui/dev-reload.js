// Development hot-reload client. The Go dev server appends this file to
// app.js in dev mode only; it is never part of the production bundle.
(function () {
  'use strict';

  // Replaced by the Go dev server when it serves app.js.
  var SERVED_REVISION = '__HARNESS_ROUTER_DEV_REVISION__';
  var SENTINEL = '__HARNESS_ROUTER_DEV_' + 'REVISION__'; // split so self-serving this file can't false-match
  var POLL_INTERVAL_MS = 1000;
  var VIEW_KEY = 'harness-router-view';
  var VIEW_RE = /^[a-f0-9]{32}$/;

  // The same per-tab view the page redeemed; read fresh each tick so the
  // client picks it up once the exchange completes and drops it if cleared.
  function currentView() {
    try {
      var v = sessionStorage.getItem(VIEW_KEY);
      return typeof v === 'string' && VIEW_RE.test(v) ? v : null;
    } catch (e) {
      return null;
    }
  }

  var baseline = SERVED_REVISION === SENTINEL ? null : SERVED_REVISION;
  var inFlight = false;
  var reloading = false;
  var timer = null;

  function schedule(delay) {
    if (reloading || timer !== null) return;
    timer = setTimeout(function () {
      timer = null;
      poll();
    }, delay);
  }

  function poll() {
    if (inFlight || reloading || document.hidden) {
      schedule(POLL_INTERVAL_MS);
      return;
    }
    var view = currentView();
    if (!view) {
      // No valid view in this tab: send nothing. Keep the timer alive so a
      // later sign-in resumes revision checks without a page reload.
      schedule(POLL_INTERVAL_MS);
      return;
    }
    inFlight = true;
    fetch('/_router/dev/revision', {
      cache: 'no-store',
      credentials: 'same-origin',
      headers: { 'X-Harness-Router-View': view },
    })
      .then(function (res) {
        if (!res.ok) throw new Error('status ' + res.status);
        return res.json();
      })
      .then(function (body) {
        var revision = body && typeof body.revision === 'string' ? body.revision : null;
        if (!revision) return;
        if (baseline === null) {
          // Sentinel was not substituted (or first sighting): adopt the
          // server's revision as the baseline rather than reloading, which
          // would loop forever on an unchanged mismatch.
          baseline = revision;
          return;
        }
        if (revision !== baseline) {
          // Give the page a synchronous veto: the routing editor cancels this
          // while a draft is dirty or a save is pending. On a veto the old
          // baseline stays, so polling retries the same revision next tick.
          var proceed = window.dispatchEvent(
            new Event('harness-router:before-dev-reload', { cancelable: true })
          );
          if (!proceed) return;
          reloading = true;
          // Plain reload keeps the current URL (path, query, hash — and so
          // any filter state carried there) and the session cookies; the view
          // key survives in this tab's sessionStorage.
          location.reload();
        }
      })
      .catch(function () {
        // Server restarting or network blip: stay quiet and keep polling.
        // Never reload on an error path — only on a confirmed new revision.
      })
      .then(function () {
        inFlight = false;
        schedule(POLL_INTERVAL_MS);
      });
  }

  document.addEventListener('visibilitychange', function () {
    if (!document.hidden && !inFlight && !reloading) {
      if (timer !== null) {
        clearTimeout(timer);
        timer = null;
      }
      poll();
    }
  });

  schedule(POLL_INTERVAL_MS);
})();
