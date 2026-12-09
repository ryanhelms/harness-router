---
phase: 5
title: "add-image-test-fixtures"
status: completed
priority: P1
effort: "4h"
depends_on: [2]
---

# Phase 5: Give kernel tests their own image fixtures

## Overview
Kernel tests rely on `config.init()` registering ming and flux3. Phase 11 removes that, and kernel tests may not import the plugin (Phase 14). Add `internal/config/configtest.RegisterImageFixtures(t)`: it registers literal descriptors and restores the catalog with `t.Cleanup`. Switch the kernel tests to it now, while `init()` still registers. Registering an identical descriptor twice is allowed, so the switch changes no behaviour.

## Tests (write first)
- [ ] `TestFixturesRestoreCatalog`: after a test using the fixtures ends, the catalog equals its snapshot from before.
- [ ] With `config.init()` registration stubbed off in a test build, the switched tests still pass. This proves they no longer depend on `init()`.

## Files
- **Create:** `internal/config/configtest/images.go`
- **Create:** `internal/config/configtest/images_test.go`
- **Modify (compatibility, call the fixture):** `internal/config/worktype_test.go`, `internal/router/worktype_test.go`, `internal/router/policy_acceptance_test.go`, `internal/ingress/server_test.go`, `internal/ingress/capability_test.go`

## Steps
1. Write the failing tests.
2. Add a fixture call to each listed test that uses ming or flux3; change nothing else.

## Success Criteria
- [ ] All listed packages pass with `-race`.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v ./internal/config/configtest) && grep -q -- '--- PASS: TestFixturesRestoreCatalog' <<<"$out" && GOWORK=off go test -mod=readonly -race -count=1 ./internal/config/... ./internal/router ./internal/ingress && make test`

## Risks
- Seven files → five are one-line test changes.
- A test missed here breaks in Phase 11 → Phase 11 runs all kernel tests with `init()` registration removed.
