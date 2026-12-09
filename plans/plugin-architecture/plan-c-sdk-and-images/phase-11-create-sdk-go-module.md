---
phase: 11
title: "create-sdk-go-module"
status: pending
priority: P1
effort: "4h"
depends_on: [6, 7]
---

# Phase 11: Create the `sdk/go` module

## Overview
Create `github.com/ryanhelms/harness-router/sdk/go` as its own module with no dependencies. Commit the generated output. The root module requires it through a `replace` to `./sdk/go`. That works with `GOWORK=off` and `-mod=readonly`, needs no network, and adds no `go.sum` lines. `./...` skips a nested module, so `make test` gains a second step; CI keeps calling `make test` and needs no change.

## Tests (write first)
- [ ] `cd sdk/go && go test ./...` builds every generated package; each `Validate()` accepts the valid vectors and rejects the invalid ones, read through `go:embed` from `internal/assets`.
- [ ] `go run ./sdk/tools/codegen -check` passes.
- [ ] `sdk/go/go.mod` has no `require` lines.
- [ ] `make test` fails when an `sdk/go` test fails.

## Files
- **Create:** `sdk/go/go.mod` (`module github.com/ryanhelms/harness-router/sdk/go`, `go 1.23.0`)
- **Create:** `sdk/go/vectors_test.go` (runs every vector against the generated validators)
- **Generate:** `sdk/go/zz_common.gen.go`, `sdk/go/data/datav1/`, `sdk/go/contract/{generate,imageworker,uipanel,operation}v1/`, `sdk/go/internal/assets/` (generated, not counted)
- **Modify:** `go.mod` (`require github.com/ryanhelms/harness-router/sdk/go v0.0.0` and `replace … => ./sdk/go`)
- **Modify:** `Makefile` (`test` also runs `cd sdk/go && $(GO) test -mod=readonly -race ./...`)

## Steps
1. Run codegen and commit its output.
2. Write the vector test.
3. Add the `require` and `replace`. Check that `make release` (`scripts/release.py build`, `CGO_ENABLED=0 -trimpath`) still builds all six targets.

## Success Criteria
- [ ] Both modules test green; `make dist` and `make check-release` pass locally.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && GOWORK=off go run -mod=readonly ./sdk/tools/codegen -check && make test`

## Risks
- `go install github.com/ryanhelms/harness-router/cmd/harness-router@<ver>` refuses modules with `replace` → releases build from the repository; Phase 23 swaps in the tag.
