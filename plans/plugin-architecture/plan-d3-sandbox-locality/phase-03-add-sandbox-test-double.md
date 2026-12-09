---
phase: 3
title: "add-sandbox-test-double"
status: pending
priority: P2
effort: "4h"
depends_on: [1]  # also C2 Phase 8 (creates the boundary test)
---

# Phase 3: Add a test-only verification and keep it out of production

## Overview
The C2 image fixtures register fake workers that never start a process, and Linux CI has no `sandbox-exec`. So Phases 4–5 need a way to give a fixture a passing verification. `sandboxtest.Verified(t)` returns one, bound to a spec the test names. Only `_test.go` files may import `sandboxtest`.

Extend the import-boundary test in `packaging/`:
- only test files import `internal/kernel/sandbox/sandboxtest`;
- code under `internal/plugins/private/` must not start processes or open network connections itself. It may not call `exec.Command`, `exec.CommandContext`, `os.StartProcess`, `syscall.Exec`, `syscall.ForkExec` or `net.Dial*`, or use `net/http`'s `Client`, `Get` or `Post`. Plugin code starts processes only through a launcher that `cmd` injects (Phase 4).

## Tests (write first)
- [ ] `TestSandboxTestOnlyInTests`: a non-test file importing `sandboxtest` fails the boundary test (checked against a fixture tree).
- [ ] `TestPluginCodeSpawnsNothing`: a fixture file under a fake `internal/plugins/private/x` that calls `exec.Command` fails; the real tree passes with one listed exception, `media/worker.go`, which Phase 4 removes. (`media/warm.go` uses only the `*exec.Cmd` that `worker.go` builds; the rule bans the calls that start processes, not the type.)

## Files
- **Create:** `internal/kernel/sandbox/sandboxtest/sandboxtest.go`
- **Modify:** `packaging/import_boundary_test.go`
- **Create:** `packaging/testdata/boundary/` (fixture trees)

## Steps
1. Write the failing tests.
2. Read the existing boundary test first and extend its walker; do not add a second one.

## Success Criteria
- [ ] Packaging tests pass.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -count=1 -v -run '^(TestSandboxTestOnlyInTests|TestPluginCodeSpawnsNothing)$' ./packaging) && grep -q -- '--- PASS: TestSandboxTestOnlyInTests' <<<"$out" && grep -q -- '--- PASS: TestPluginCodeSpawnsNothing' <<<"$out" && make test`

## Risks
- The exception list grows → Phase 4 deletes the only entry, and the test refuses a list longer than it.
