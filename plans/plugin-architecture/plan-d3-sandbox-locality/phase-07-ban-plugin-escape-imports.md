---
phase: 7
title: "ban-plugin-escape-imports"
status: pending
priority: P1
effort: "1d"
depends_on: [5]  # also C2 Phase 8
---

# Phase 7: Add the verification test double and ban escape imports in plugin code

## Overview
**Test double.** C2's image fixtures use fake workers that never start a process, and Linux has no `sandbox-exec`. So `sandbox` exports `NewVerificationForTest(pluginID, spec)`. It returns an error unless `testing.Testing()` is true. `sandboxtest.Verified(t, pluginID, spec)` wraps it.

**Boundary test.** Extend `packaging/import_boundary_test.go`:
- only `_test.go` files import `internal/kernel/sandbox/sandboxtest`, and only `sandboxtest` names `NewVerificationForTest`;
- code under `internal/plugins/private/` may not import `os/exec`, `net`, `syscall`, `unsafe`, `plugin` or `golang.org/x/sys/...`;
- it may import `net/http` for panel handlers, but may not name `http.Client`, `http.DefaultClient`, `http.Get`, `http.Post`, `http.Head`, `http.PostForm`, `http.NewRequest` or `http.Transport`.

This bans capabilities, not named calls, so `(&exec.Cmd{}).Start()` or a raw system call cannot slip through. Three files break the ban today; they are listed exceptions, and the test refuses a longer list. Phase 10 empties the list:
- `media/worker.go` and `media/warm.go` import `os/exec` (Phase 9 removes the import).
- `media/files_unix.go` imports `golang.org/x/sys/unix` for `Openat`, `Flock` and `Unlinkat`. Phase 8 moves these calls to a kernel-owned file helper that `cmd` injects.

## Tests (write first)
- [ ] `TestSandboxTestOnlyInTests`: a fixture tree whose non-test file imports `sandboxtest` fails.
- [ ] `TestVerificationForTestRefusedInProduction`: built without the test flag (a small `go run` helper), the constructor returns an error.
- [ ] `TestPluginCodeEscapeImports`: fixture files that import `os/exec`, `syscall` or `x/sys/unix`, or that name `http.Client`, each fail. The real tree passes with exactly the listed exceptions.

## Files
- **Create:** `internal/kernel/sandbox/fortest.go`
- **Create:** `internal/kernel/sandbox/sandboxtest/sandboxtest.go`
- **Modify:** `packaging/import_boundary_test.go`
- **Create:** `packaging/testdata/boundary/` (fixture trees)

## Steps
1. Write the failing tests.
2. Read the existing boundary test first and extend its walker; do not add a second one.

## Success Criteria
- [ ] Packaging and sandbox tests pass.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -count=1 -v -run '^(TestSandboxTestOnlyInTests|TestPluginCodeEscapeImports)$' ./packaging) && grep -q -- '--- PASS: TestSandboxTestOnlyInTests' <<<"$out" && grep -q -- '--- PASS: TestPluginCodeEscapeImports' <<<"$out" && out=$(GOWORK=off go test -mod=readonly -count=1 -v -run '^TestVerificationForTestRefusedInProduction$' ./internal/kernel/sandbox) && grep -q -- '--- PASS: TestVerificationForTestRefusedInProduction' <<<"$out" && make test`

## Risks
- `reflect` or `unsafe` tricks get past an import ban → `unsafe` is banned too; images is first-party code, and the ban guards against mistakes, not a hostile author.
