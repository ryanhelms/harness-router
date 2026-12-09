---
phase: 3
title: "add-process-host"
status: pending
priority: P1
effort: "2d"
depends_on: [2]  # also D1 Phase 3
---

# Phase 3: Add the kernel's process host

## Overview
`internal/kernel/process` turns an installed plugin into a `loader.Entry`:
- **Tier:** always third-party. The manifest's grants are a request; the entry gets the grants the user gave. Locality is `network` (D3 adds the sandbox).
- **Registration:** the entry replays a stored registration snapshot, so `Register` starts nothing. The process starts on its first call; at start the host re-runs `initialize` and `register` and refuses the plugin if either differs from the snapshot.
- **Contracts:** a third-party process may contribute only `voter.v1` in D, and may declare no slots of its own. Anything else is refused at registration. So a process plugin never calls `slot.call` on the host with labels of its own choosing; the host refuses that method in D.
- **Kernel to plugin:** each contribution is a `broker.Handler` that forwards `slot.call` with the call's labels and the remaining deadline as `deadline_ms`. The broker checks labels before the handler runs, so a denied call writes nothing. The host also refuses any call carrying `private` (a third gate). A request over the frame limit is refused before it is written; a reply over the limit, or one that fails `ValidateReply`, is `invalid_reply`.
- **Plugin to kernel:** `slot.call` is refused (no owned slots in D). `host.state.*` uses the encrypted store from `internal/kernel/host/state.go` under `<home>/plugins/<id>/state`. `host.record` goes through the recorder, limited to the plugin's own extension namespace.
- **Process:** exact `argv` from the install record, no shell, a clean environment (`PATH=/usr/bin:/bin`; `HOME` and `TMPDIR` point at a fresh scratch directory outside the router home), and the working directory set to the installed package. stderr is kept, capped at 64 KiB per plugin. D3 Phase 4 makes every start go through the confined launcher; until then the process host has no production caller (D2 Phase 8 waits for D3 Phase 4).

`processtest` runs a Go plugin through `serve` over in-memory pipes, for tests elsewhere.

## Tests (write first)
- [ ] `TestProcessLabelDeniedWritesNothing`: a call with `workspace-path` to a plugin without `workspace.read`, or with `private`, leaves the plugin's stdin empty.
- [ ] `TestProcessFrameLimit`: an oversized request is refused before it is written; an oversized reply is `invalid_reply`.
- [ ] `TestProcessRegistrationDrift`: a plugin whose live `register` differs from its snapshot is refused and never receives a call.
- [ ] `TestProcessOnlyVoterContract`: a `generate.v1` contribution from a process plugin is refused.
- [ ] `TestProcessStateAndRecord`: `host.state.put/get` round-trip encrypted; `host.record` to another namespace is refused.
- [ ] `TestProcessNoSlotsOfItsOwn`: a registration that declares a slot is refused; a plugin's `slot.call` to the host gets `caller`.

## Files
- **Create:** `internal/kernel/process/host.go` (entry, lazy start, snapshot check)
- **Create:** `internal/kernel/process/handler.go` (forwarding, limits, reply validation)
- **Create:** `internal/kernel/process/hostcalls.go` (state, record, owned-slot calls)
- **Create:** `internal/kernel/process/processtest/processtest.go`
- **Create:** `internal/kernel/process/host_test.go` (`TestMain` builds the example voter with `GOWORK=off CGO_ENABLED=0 go build -mod=readonly`)

## Steps
1. Write the failing tests.
2. Reuse `host.Entry` conversions; the process host adds transport only.
3. `TestMain` must pass `GOWORK=off` and `-mod=readonly` to its own `go build`: `-mod` given to `go test` does not reach a child build, and the repository's `vendor/` folder breaks the default.
4. Never put a frame body in a span, log or error message.

## Success Criteria
- [ ] Process tests pass with `-race`, against both `processtest` and a built binary.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v -run '^TestProcess' ./internal/kernel/process) && grep -q -- '--- PASS: TestProcessLabelDeniedWritesNothing' <<<"$out" && grep -q -- '--- PASS: TestProcessFrameLimit' <<<"$out" && grep -q -- '--- PASS: TestProcessRegistrationDrift' <<<"$out" && make test`

## Risks
- Process start-up latency on the first call → the first call is a shadow call, off the hot path (D1 Phase 5); a promoted voter is started in the background once the daemon is up.
