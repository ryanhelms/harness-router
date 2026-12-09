---
phase: 2
title: "add-process-conformance-runner"
status: pending
priority: P1
effort: "1d"
depends_on: [1]  # also D2 Phase 3 and D3 Phase 4
---

# Phase 2: Add `plugin conformance -- <cmd>`

## Overview
`harness-router plugin conformance --contract <c> -- <cmd> [args...]` runs the shared vectors against any plugin process, in any language. It starts the command through the process host in conformance mode: any v0.1 contract is allowed, and there are no real prompts. It checks:
1. **Protocol:** `initialize` with `0.1` returns a valid manifest; an unknown schema is refused; an unknown method gives `unknown_method`; an oversized frame is refused; `register` lists a contribution for `<c>`.
2. **Requests:** each valid request vector gets a reply that validates. Each invalid request vector is sent raw, bypassing host validation, and must come back as `invalid_request`.
3. **Replies:** every reply is validated against the contract.

The runner resolves `<cmd>` and every argument that names an existing file to an absolute path **before** the host changes into the package directory. The command runs through the process host, so it is confined (D3 Phase 4) exactly as an installed plugin is.

Output: one `ok` or `not ok` line per case, then `PASS <c>` or `FAIL <c>`, with exit code 0 or 1. Cases marked `host_checked` are skipped with their reason.

## Tests (write first)
- [ ] `TestConformanceRunnerGoExample`: the Go keyword voter passes `voter.v1`.
- [ ] `TestConformanceRunnerRelativeArgs`: `-- ./main` given from the repository root works.
- [ ] `TestConformanceRunnerCatchesBadPlugin`: test plugins that accept an invalid request, return an invalid reply, or ignore the schema version each fail with a named case.

## Files
- **Create:** `internal/kernel/conformance/runner.go`
- **Create:** `internal/kernel/conformance/runner_test.go` (`TestMain` calls `sandbox.MaybeRunShim()` first, then builds the Go example with `GOWORK=off CGO_ENABLED=0 go build -mod=readonly`)
- **Modify:** `internal/kernel/process/host.go` (conformance mode)
- **Modify:** `cmd/harness-router/plugin_command.go` (`conformance`)

## Steps
1. Write the failing tests.
2. Read cases from the embedded assets, so the runner and the router binary always agree on the vectors.

## Success Criteria
- [ ] Runner tests pass with `-race`.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v ./internal/kernel/conformance) && grep -q -- '--- PASS: TestConformanceRunnerGoExample' <<<"$out" && grep -q -- '--- PASS: TestConformanceRunnerCatchesBadPlugin' <<<"$out" && make test`

## Risks
- Conformance mode widens the host → it exists only under the `conformance` command; the daemon never sets it (a test asserts that).
