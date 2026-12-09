---
phase: 19
title: "add-plugin-panel-host"
status: pending
priority: P1
effort: "1d"
depends_on: [16]
---

# Phase 19: Serve plugin panels from the dashboard

## Overview
Wire `kernel.ui.panel`. A panel contribution is metadata (the `uipanel.v1` schema), an `fs.FS` of assets, and an `http.Handler`. The dashboard serves assets at `/plugins/<id>/` and the handler at `/api/plugins/<id>/*`, behind the existing workspace-bound session. The CSP stays as it is (`default-src 'none'`, no `frame-src`). Panels are same-origin web components; `index.html` mounts each listed panel's custom element.

## Tests (write first)
- [ ] `/plugins/<id>/<file>` serves only files the panel lists, with today's content types and CSP headers; `..` paths and unlisted files return 404.
- [ ] `/api/plugins/<id>/x` without a signed workspace session returns today's unauthorized response; with one, the handler gets the workspace and never the router token.
- [ ] A panel cannot register a path outside its own prefix.
- [ ] A disabled or unbuilt plugin has no panel: `/api/plugins` lists only enabled ones.
- [ ] `Handles` still routes every existing path.

## Files
- **Create:** `internal/ui/panels.go` (registry from contributions, static and API routing, `/api/plugins`)
- **Create:** `internal/ui/panels_test.go`
- **Modify:** `internal/ui/server.go` (route `/plugins/` and `/api/plugins/`; `Handles`)
- **Modify:** `internal/ui/public/app.js` (load `/api/plugins`, add a `<script type="module">` and a custom element per panel)
- **Modify:** `internal/ui/dev.go` (dev reload watches panel assets)

## Steps
1. Write the failing tests.
2. Keep the session and ticket code untouched; panels reuse `credentials.session`.

## Success Criteria
- [ ] UI tests pass; the dashboard renders with no panels.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && GOWORK=off go test -mod=readonly -race ./internal/ui && make test`

## Risks
- Panel scripts must load under the current CSP → it already sends `script-src 'self'` (`ui/server.go:209`), so same-origin module scripts load; a test asserts the header is byte-identical.
