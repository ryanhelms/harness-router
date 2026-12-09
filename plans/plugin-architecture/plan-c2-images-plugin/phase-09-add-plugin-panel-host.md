---
phase: 9
title: "add-plugin-panel-host"
status: completed
priority: P1
effort: "1d"
depends_on: [6]  # also C1 Phase 11
---

# Phase 9: Serve plugin panels and kernel-owned receipts

## Overview
Wire `kernel.ui.panel`. A panel contribution is `uipanel.v1` metadata, an `fs.FS` of assets and an `http.Handler`. The dashboard serves assets at `/plugins/<id>/` and the handler at `/api/plugins/<id>/*` behind the existing workspace session. The CSP stays (`script-src 'self'` already allows same-origin module scripts).

Receipt links work without a session today. A panel that declares `receipt_read` gets a kernel-owned receipt mode:
- The kernel mints receipts (`Host.MintReceipt(workspace, resource, ttl)`) and verifies them.
- A GET with a valid `X-Harness-Router-Receipt` reaches the handler with a read-only scope for that one resource. Mutations are refused.
- The kernel holds the receipt key. For `images` it keeps today's derivation from the router token, so links minted before the upgrade keep working; the token never reaches the plugin.
- Other plugins get a per-plugin key, `sha256("harness-router/receipt/v1\x00" + id + "\x00" + token)`.

## Tests (write first)
- [ ] `TestPanelStaticAllowlist`: `/plugins/<id>/<file>` serves only listed files with today's headers; `..` paths and unlisted files return 404; the CSP header is byte-identical.
- [ ] `/api/plugins/<id>/x` without a session returns today's unauthorized response; with one, the handler gets the workspace and never the router token.
- [ ] `TestReceiptReadOnly`: a GET with a valid receipt and no session reaches the handler scoped to one resource; a POST with a receipt is refused; another workspace's receipt is refused; an expired receipt is refused.
- [ ] `TestLegacyReceiptKey`: a receipt sealed with today's `ui` key opens through the images panel route.
- [ ] A disabled or unbuilt plugin has no panel; `/api/plugins` lists only enabled ones.

## Files
- **Create:** `internal/ui/panels.go` (registry, static and API routing, receipt mode, `/api/plugins`)
- **Create:** `internal/ui/panels_test.go`
- **Modify:** `internal/ui/server.go` (route `/plugins/` and `/api/plugins/`; `Handles`)
- **Modify:** `internal/ui/public/app.js` (load `/api/plugins`; add a module script and custom element per panel)
- **Modify:** `internal/ui/dev.go` (dev reload watches panel assets)

## Steps
1. Write the failing tests.
2. Reuse `credentials.session`; move the receipt sealing from `ui/jobs.go` into `panels.go` unchanged.

## Success Criteria
- [ ] UI tests pass; the dashboard renders with no panels.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v ./internal/ui) && grep -q -- '--- PASS: TestReceiptReadOnly' <<<"$out" && grep -q -- '--- PASS: TestLegacyReceiptKey' <<<"$out" && grep -q -- '--- PASS: TestPanelStaticAllowlist' <<<"$out" && make test`

## Risks
- Receipt minting is a kernel service the design does not list → recorded in `decisions.md`; Plan D exposes it as an RPC method.
