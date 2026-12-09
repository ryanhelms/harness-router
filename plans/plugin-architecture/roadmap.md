# Harness Router plugin architecture: roadmap

Status: in progress · Created 2026-12-08 · Design: `../../design/plugin-architecture.md` · Integration branch: `develop`

The design's nine build phases are five independently shippable plans. A to D are planned in detail here; D is split into D1–D4. Plan E only when D ships: it depends on code that does not exist yet.

## Goal

Harness Router runs as a locked kernel with internal, private and third-party plugins that share one SDK, with a replaceable configuration store, released from its own repository.

## Plans

| Plan | Covers design phases | Ships | Status | Depends on |
|---|---|---|---|---|
| [A. Move the repository](plan-a-move-repository/plan.md) | 0 | `ryanhelms/harness-router` with CI and releases; thin marketplace wrapper | shipped (v0.2.0) | - |
| [B. Open the kernel seams](plan-b-kernel-seams/plan.md) | 1–3 | Decision extensions, capability registry, `config.Backend` and `Tx`, slot registry, broker | planned | A |
| [C1. Register built-ins and ship the Go SDK](plan-c1-kernel-and-sdk/plan.md) | 3 (built-ins), 4 | Loader, `kernel.generate` and `kernel.config.backend` as slots; `sdk/` schema, codegen, Go runtime, `testkit`, example, kernel host with `Host.State()` | planned | B |
| [C2. Extract images as the first private plugin](plan-c2-images-plugin/plan.md) | 5 | `images` with `images.worker`, panel, `jobs` operation; import-boundary test; `sdk/go/v0.1.0` tag | planned | C1 |
| D1. [Shadow mode](plan-d1-shadow-mode/plan.md) | 6 | Third-party private gate, `voter.v1`, shadow runner and records, evaluation sets and `plugin verify`, staged rollout, shared label table | planned | C1 |
| D2. [Process host](plan-d2-process-host/plan.md) | 7 (host) | JSON-RPC codec, `serve.Run`, process host, restart budget, revocation list, `plugin validate/pack/install/grant/upgrade`, loading with pin re-check | planned | D1; D3 Phases 1–4 for install and load |
| D3. [Sandbox, confinement and verified locality](plan-d3-sandbox-locality/plan.md) | 7 (locality) | Deny-by-default sandbox launcher (macOS `sandbox-exec`, Linux Landlock and seccomp), confinement of every third-party process, egress probe, locality from verification, images verified (sign-off first), Plan D exit test | planned | D2 Phase 3; C2 for images |
| D4. [Language SDKs](plan-d4-language-sdks/plan.md) | 7 (SDKs) | Number rules, `plugin conformance -- <cmd>`, TypeScript and Python SDKs, CI; ask-first tags and publishing | planned | D2, D3 Phase 4 |
| E. Complete the plugin surface | 8 | `native-sessions`, `tier-first-gateway`, adapter extraction, config layers and remote stores, `kernel.rules.matcher`, `kernel.state`, sinks, native-turn v2 | outline; split into several plans when reached | D |

## Dependency graph

```
A ──► B ──► C1 ──► C2 ──────────────┐
            │                        ▼
            └──► D1 ──► D2 ◄─► D3 (images phases need C2) ──► E
                        └────► D4
```
D1 needs only C1; D3 Phase 1 (the launcher) can start at once. D2 and D3 interleave: D2 Phases 1–5, then D3 Phases 1–4 (confinement), then D2 Phases 6–10 and the rest of D3. E's private extractions can start after C2; its third-party-facing parts need D.

## Why this order

- **A first.** The module rename touches nearly every `.go` file. Doing it before the refactors avoids rebasing every later branch.
- **B before C.** The SDK and every extraction depend on the registry, broker and backend interfaces.
- **C before D.** Third-party plugins must reuse contracts already proven by internal and private plugins.
- **Shadow mode (D) before any non-internal plugin reaches the hot path.** The design makes this a requirement.

## Outline: Plan C (C1 and C2) entry and exit

- C1 entry: B shipped (Phase 6 still open on 2026-12-09); slot registry and broker benchmarks within budget. C1 exit: built-ins in slots; conformance suite runs against one example plugin.
- C2 exit: `images` runs as a private plugin; disabling it leaves provider-first routing working; `sdk/go` tagged `sdk/go/v0.1.0`.
- Parallel: C2 Phases 1, 2 and 5 need nothing from C1 and can run alongside it.

## Plan D entry and exit

- Entry: C1 shipped (done). C2 Phases 8 and 10–15 are still pending; only D3 Phases 7–11 and D4 Phase 10 wait for them. D3 Phase 11 also needs the user's sign-off on what macOS `local-verified` means. Signing key: decided (2026-12-08) — no key is created in D; until one exists, private sidecars are pinned like third-party plugins (see decisions).
- Exit: a third-party voter runs confined in shadow mode, then live for one workspace, and back in shadow after an upgrade (D3 Phase 12); private turns never reach it (D1 Phase 1, D3 Phase 12); TypeScript and Python SDKs pass conformance (D4 Phases 5, 8 and 9); repository public — **done** in Plan A.

## Outline: Plan E

Split per extraction when reached: one plan each for `native-sessions`, `tier-first-gateway`, config layers and remote stores, and native-turn v2.

## Plan A outcome (2026-12-08)
- `ryanhelms/harness-router` is public. `main` holds releases; `develop` is the integration branch for Plans B–E.
- v0.2.0 is released from this repository. The public `ryanhelms/marketplace` vendors the thin wrapper through `vendor.json` and its shared `vendor.yml` (marketplace PR #7). The caller workflow needs the `MARKETPLACE_TOKEN` secret.
- The `harness-router-0.1.x` releases stayed in the private `ryanhelms/marketplace-private`.
- `fanout share` pins agent-bus 0.5.0. Its real-CLI tests read `HARNESS_ROUTER_AGENT_BUS_SOURCE`.
- Not done from the original Phase 4: `go.work` and the marketplace pin-check script no longer apply after the marketplace split.
