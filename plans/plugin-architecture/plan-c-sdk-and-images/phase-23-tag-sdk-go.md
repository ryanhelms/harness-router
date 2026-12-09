---
phase: 23
title: "tag-sdk-go"
status: pending
priority: P2
effort: "1h"
depends_on: [22]
---

# Phase 23: Tag `sdk/go/v0.1.0` (ask first)

## Overview
Publish the Go SDK. Pushing a tag is outward-facing and needs approval first (`decisions.md`, agent boundaries). While `ryanhelms/harness-router` stays private, only accounts with access can fetch the module, and the public proxy cannot. Do every step after the pre-tag checks only with explicit approval.

## Tests (pre-tag checks, no approval needed)
- [ ] `cd sdk/go && GOWORK=off go mod tidy -diff` shows nothing.
- [ ] `go run ./sdk/tools/codegen -check` passes.
- [ ] `GOWORK=off go doc ./sdk/go/...` lists every exported symbol with a comment.
- [ ] `make test` passes on the commit to be tagged, which is on `develop`.

## Files
- **Modify:** `go.mod` (after approval and the tag: `require …/sdk/go v0.1.0`; keep `replace` for development, or drop it, as decided)
- **Modify:** `.github/workflows/release.yml` (only if the approver wants a tag-driven SDK release note)

## Steps
1. Run the pre-tag checks.
2. **Ask first:** create and push the tag `sdk/go/v0.1.0` on the `develop` commit.
3. **Ask first:** decide whether the root module drops `replace` and pins the tag. Dropping it needs network for `go.sum`; keeping it means release builds use the in-tree copy, which is the same code.
4. Update the roadmap: Plan C shipped.

## Success Criteria
- [ ] `GOWORK=off GOFLAGS=-mod=mod GOPRIVATE=github.com/ryanhelms go list -m github.com/ryanhelms/harness-router/sdk/go@v0.1.0` resolves (after approval).

## Verify
`cd ~/GitHub/ryanhelms/harness-router && (cd sdk/go && GOWORK=off go mod tidy -diff) && GOWORK=off go run -mod=readonly ./sdk/tools/codegen -check && make test`

## Risks
- A tag cannot be moved after the proxy caches it → tag only after Phase 22 and approval; fixes go in `v0.1.1`.
