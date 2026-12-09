---
phase: 10
title: "tag-sdk-go-and-schema"
status: pending
priority: P2
effort: "4h"
depends_on: [9]  # also D3 Phase 12 (the exit test proves the API)
---

# Phase 10: Review the API and tag `sdk/go` and the schema (ask first)

## Overview
Plan D adds public Go API: `sdk/go/rpc`, `sdk/go/serve`, `sdk/go/labels`, `contract/voterv1`, and `testkit.HoldsTier` (`testkit.Holds` keeps its signature). It also adds the `voter.v1` schema. `ryanhelms/harness-router` is public. Once pushed, a Go tag is cached by the module proxy and the checksum database for good; the only remedy is `retract` in a later version.

Which version depends on an open decision:
- if C2 Phase 15 has not tagged `sdk/go/v0.1.0` yet, D's additions go into `v0.1.0`;
- otherwise they go into `v0.1.1` (additive within schema 0.1, the default) or `v0.2.0`.

Tag `sdk/schema/v0.1.x` to match.

## Tests (pre-tag checks, no approval needed)
- [ ] `cd sdk/go && GOWORK=off go mod tidy -diff` shows nothing; `codegen -check` passes.
- [ ] `TestExportedDocs` covers the new packages.
- [ ] `make test` and `make test-sdks` pass on the `develop` commit to be tagged.
- [ ] API review: `go doc -all` for each new package, in the approval request, marking what the examples and the kernel use and flagging anything unused.

## Files
- **Create or modify:** `sdk/go/doc_test.go` (C2 Phase 15 creates it if that phase has run)

## Steps
1. Run the pre-tag checks and the API review.
2. **Ask first:** push the chosen tags on the reviewed commit. Say they are public and permanent.
3. **Ask first, same approval:** in the root `go.mod`, change `require github.com/ryanhelms/harness-router/sdk/go v0.0.0` to the new tag, keep the `replace` for local builds, and run `make test`.
4. Verify from an empty module outside the repository: `cd "$(mktemp -d)" && go mod init example.com/x && GOFLAGS=-mod=mod go list -m github.com/ryanhelms/harness-router/sdk/go@<version>`.

## Success Criteria
- [ ] Pre-tag checks pass; after approval, the outside check resolves.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && (cd sdk/go && GOWORK=off go mod tidy -diff) && GOWORK=off go run -mod=readonly ./sdk/tools/codegen -schema sdk/schema -conformance sdk/conformance -out sdk/go -check && out=$(cd sdk/go && GOWORK=off go test -mod=readonly -count=1 -v -run '^TestExportedDocs$' .) && grep -q -- '--- PASS: TestExportedDocs' <<<"$out" && make test && make test-sdks`

## Risks
- A flaw found after tagging is permanent → fix it in the next version with `retract`; that is why the review comes before approval.
