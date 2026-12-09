---
phase: 15
title: "tag-sdk-go"
status: pending
priority: P2
effort: "4h"
depends_on: [14]
---

# Phase 15: Review the API and tag `sdk/go/v0.1.0` (ask first)

## Overview
`ryanhelms/harness-router` is **public**. Once pushed, the tag is fetched by the public module proxy and recorded in the checksum database permanently. It cannot be moved or deleted; the only remedy is a `retract` directive in `v0.1.1`. So review the API explicitly before asking for approval, and verify the tag from outside the repository: inside it, the `replace` makes `go list -m …@v0.1.0` resolve even with no tag.

## Tests (pre-tag checks, no approval needed)
- [ ] `cd sdk/go && GOWORK=off go mod tidy -diff` shows nothing.
- [ ] `go run -mod=readonly ./sdk/tools/codegen -check` passes.
- [ ] `TestExportedDocs` (in `sdk/go`, using `go/doc`): every exported symbol in every package has a doc comment.
- [ ] `make test` passes on the `develop` commit to be tagged.
- [ ] API review: list every exported identifier (`cd sdk/go && go doc -all ./<pkg>` per package) in the approval request, mark which ones images uses, and flag any that nothing uses.

## Files
- **Create:** `sdk/go/doc_test.go` (`TestExportedDocs`)
- **Modify:** `go.mod` (only after approval and the tag, and only if the approver chooses to pin the tag)

## Steps
1. Run the pre-tag checks and the API review.
2. **Ask first:** create and push the tag `sdk/go/v0.1.0` on the reviewed `develop` commit. State that it is public and permanent.
3. After the push, verify from an empty module outside the repository: `cd "$(mktemp -d)" && go mod init example.com/x && GOFLAGS=-mod=mod go list -m github.com/ryanhelms/harness-router/sdk/go@v0.1.0`.
4. **Ask first:** whether the root module drops `replace` and pins the tag. Dropping it needs network for `go.sum`; keeping it means releases use the in-tree copy, which is the same code.
5. Update the roadmap: Plans C1 and C2 shipped.

## Success Criteria
- [ ] The pre-tag checks pass; after approval, the outside-the-repository check resolves.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && (cd sdk/go && GOWORK=off go mod tidy -diff) && GOWORK=off go run -mod=readonly ./sdk/tools/codegen -check && out=$(cd sdk/go && GOWORK=off go test -mod=readonly -count=1 -v -run '^TestExportedDocs$' .) && grep -q -- '--- PASS: TestExportedDocs' <<<"$out" && make test`

## Risks
- A flaw found after tagging is permanent → fix it in `v0.1.1` with `retract v0.1.0`; that is why the API review comes before approval.
