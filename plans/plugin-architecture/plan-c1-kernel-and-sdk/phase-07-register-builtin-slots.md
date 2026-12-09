---
phase: 7
title: "register-builtin-slots"
status: completed
priority: P1
effort: "1d"
depends_on: [4]  # also Plan B Phase 6 (watch through the backend)
---

# Phase 7: Declare kernel slots and register built-ins

## Overview
Declare every kernel slot from the design table with its openness and minimum tier, so the loader refuses wrong contributions with clear errors. Route two through the registry now:
- **`kernel.generate` (Extend, `slots.Declare[broker.Handler]`):** the text and image executors become kernel contributions. `capability.Registry` stays as the selector: it maps a capability to the one plugin that serves it, and it already refuses duplicates. The kernel calls only that plugin with `CallPlugin`, as `kernel`, carrying `prompt` always and `private` when `d.Private` is set.
- **`kernel.config.backend` (Replace):** a slot of `config.Backend` values, not brokered. The backend is selected before `Resolve`, from internal contributions only. The design selects it from a local bootstrap file; until Plan E, the file backend is the only provider.

`kernel.operation` and `kernel.ui.panel` are declared here and wired in Plan C2. The other slots are declared only.

## Tests (write first)
- [x] `TestKernelSlotTable`: the table matches the design; sealed slots refuse a private contribution; `kernel.config.backend` refuses a second provider.
- [x] `TestGenerateDeliversOnlyToSelected` (ingress): with text, image and a fake third generator registered, a text turn reaches only the text handler, and an image turn only the image handler. The fake never receives a request.
- [x] `TestGenerateCarriesPrivateLabel`: a private decision's call carries `prompt` and `private`. A generator without `prompt.private` or `LocalVerified` gets `ErrLabelDenied` and never sees the request.
- [x] Executors return a `NativeResult` value; the kernel writes the reply. The gateway still answers 409 with the generator's `gateway_refusal` text for a local image decision.
- [x] `TestBackendFailsClosed`: startup with no backend provider, or with a backend whose `Read` fails, does not route. (Lead review: startup reads `plugins:` with `Read`, never `Begin`, so it takes no lock and creates no files.)
- [x] Two generators for one capability fail at load.

## Files
- **Create:** `internal/kernel/kernelslots/table.go` (IDs, `SlotSpec`s, `Declare` for all)
- **Create:** `internal/kernel/kernelslots/table_test.go`
- **Modify:** `internal/ingress/native.go` (executors become Handlers over `generateRequest{Method, Turn, Req, Config, Decision}`; the registry is built from contributions; `dispatchNative` uses `CallPlugin`)
- **Create:** `internal/ingress/generate_test.go`
- **Create:** `cmd/harness-router/plugins.go` (composition root: kernel entries, backend selection, `PluginSettings`, `Resolve`, decode)
- **Modify:** `cmd/harness-router/main.go` (build the loader before `ingress.New`; the watcher logs "restart required" when `plugins:` changes)

## Steps
1. Write the failing tests.
2. Order at startup: select the backend → read `plugins:` with `config.PluginSettings` → `Resolve` → full decode.
3. Changing `plugins:` while the daemon runs reloads nothing.

## Success Criteria
- [x] Kernel, ingress and CLI tests pass; the daemon starts on a fresh home and on an existing `config.yaml`. (Covered by `TestComposeStartupOrder` and the characterization tests, which serve through `compose`; no live daemon was started, because `serve` binds the fixed rendezvous port. A home without `config.yaml` fails `serve` as before.)

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v ./internal/kernel/kernelslots ./internal/ingress ./cmd/harness-router) && grep -q -- '--- PASS: TestGenerateDeliversOnlyToSelected' <<<"$out" && grep -q -- '--- PASS: TestGenerateCarriesPrivateLabel' <<<"$out" && grep -q -- '--- PASS: TestBackendFailsClosed' <<<"$out" && make test`

## Risks
- Six files → `generate_test.go` is new test code; the five source files are the minimum for the switch.
- Plan C2 Phase 3 also edits `native.go` → C2 Phase 3 depends on this phase.
