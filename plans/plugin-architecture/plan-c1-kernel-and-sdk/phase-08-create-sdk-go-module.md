---
phase: 8
title: "create-sdk-go-module"
status: completed
priority: P1
effort: "4h"
depends_on: [5, 6]
---

# Phase 8: Create the `sdk/go` module

## Overview
Create `github.com/ryanhelms/harness-router/sdk/go` as its own module with no dependencies. Commit the generated output. The root module requires it through a `replace` to `./sdk/go`. That works with `GOWORK=off` and `-mod=readonly`, needs no network, and adds no `go.sum` lines (the audit verified this, including the Windows cross-build). `./...` skips a nested module, so `make test` gains a second step; CI keeps calling `make test` and needs no change.

## Tests (write first)
- [ ] `TestVectors` in `sdk/go`: each generated `Validate()` accepts the valid vectors and rejects the invalid ones, read through `go:embed` from `internal/assets`.
- [ ] `go run ./sdk/tools/codegen -check` passes.
- [ ] `sdk/go/go.mod` has no `require` lines.
- [ ] `make test` fails when an `sdk/go` test fails.

## Files
- **Create:** `sdk/go/go.mod` (`module github.com/ryanhelms/harness-router/sdk/go`, `go 1.23.0`)
- **Create:** `sdk/go/vectors_test.go`
- **Generate:** `sdk/go/zz_common.gen.go`, `sdk/go/data/datav1/`, `sdk/go/contract/{generate,imageworker,uipanel,operation}v1/`, `sdk/go/internal/assets/` (generated, not counted)
- **Modify:** `go.mod` (`require github.com/ryanhelms/harness-router/sdk/go v0.0.0` and `replace … => ./sdk/go`)
- **Modify:** `Makefile` (`test` also runs `cd sdk/go && $(GO) test -mod=readonly -race ./...`)
- **Modify:** `scripts/release.py` (add `"sdk"` to the `source_stamp()` paths, so an SDK change changes `buildinfo.Source`)

## Steps
1. Run codegen and commit its output.
2. Write the vector test.
3. Add the `require` and `replace`. Check that `make release` still builds all six targets.

## Success Criteria
- [ ] Both modules test green; `make dist` and `make check-release` pass locally.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && GOWORK=off go run -mod=readonly ./sdk/tools/codegen -check && out=$(cd sdk/go && GOWORK=off go test -mod=readonly -count=1 -v ./...) && grep -q -- '--- PASS: TestVectors' <<<"$out" && make test`

## Risks
- `go install …/cmd/harness-router@<ver>` refuses modules with `replace` → releases build from the repository; C2's tag phase decides whether to pin the tag.
