# Harness Router plugin architecture: roadmap

Status: in progress · Created 2026-12-08 · Design: `../../design/plugin-architecture.md` · Integration branch: `develop`

The design's nine build phases are five independently shippable plans. Two are planned in detail here. Plan the next one only when the previous one ships: each depends on code that does not exist yet.

## Goal

Harness Router runs as a locked kernel with internal, private and third-party plugins that share one SDK, with a replaceable configuration store, released from its own repository.

## Plans

| Plan | Covers design phases | Ships | Status | Depends on |
|---|---|---|---|---|
| [A. Move the repository](plan-a-move-repository/plan.md) | 0 | `ryanhelms/harness-router` with CI and releases; thin marketplace wrapper | shipped (v0.2.0) | - |
| [B. Open the kernel seams](plan-b-kernel-seams/plan.md) | 1–3 | Decision extensions, capability registry, `config.Backend` and `Tx`, slot registry, broker | planned | A |
| [C1. Register built-ins and ship the Go SDK](plan-c1-kernel-and-sdk/plan.md) | 3 (built-ins), 4 | Loader, `kernel.generate` and `kernel.config.backend` as slots; `sdk/` schema, codegen, Go runtime, `testkit`, example, kernel host with `Host.State()` | planned | B |
| [C2. Extract images as the first private plugin](plan-c2-images-plugin/plan.md) | 5 | `images` with `images.worker`, panel, `jobs` operation; import-boundary test; `sdk/go/v0.1.0` tag | planned | C1 |
| D. Open the third-party host | 6–7 | Shadow mode, evaluation sets, process host with sandbox-enforced locality, limits, revocation; TypeScript and Python SDKs; public repository | outline | C |
| E. Complete the plugin surface | 8 | `native-sessions`, `tier-first-gateway`, adapter extraction, config layers and remote stores, `kernel.rules.matcher`, `kernel.state`, sinks, native-turn v2 | outline; split into several plans when reached | D |

## Dependency graph

```
A ──► B ──► C1 ──► C2 ──► D ──► E
            │           ▲
            └───────────┘  (E's private extractions can start after C2; its third-party-facing parts need D)
```

## Why this order

- **A first.** The module rename touches nearly every `.go` file. Doing it before the refactors avoids rebasing every later branch.
- **B before C.** The SDK and every extraction depend on the registry, broker and backend interfaces.
- **C before D.** Third-party plugins must reuse contracts already proven by internal and private plugins.
- **Shadow mode (D) before any non-internal plugin reaches the hot path.** The design makes this a requirement.

## Outline: Plan C (C1 and C2) entry and exit

- C1 entry: B shipped (Phase 6 still open on 2026-12-09); slot registry and broker benchmarks within budget. C1 exit: built-ins in slots; conformance suite runs against one example plugin.
- C2 exit: `images` runs as a private plugin; disabling it leaves provider-first routing working; `sdk/go` tagged `sdk/go/v0.1.0`.
- Parallel: C2 Phases 1, 2 and 5 need nothing from C1 and can run alongside it.

## Outline: Plan D entry and exit

- Entry: C shipped; signing key decision made (see decisions).
- Exit: a third-party voter runs sandboxed in shadow mode, then live for one workspace; private turns never reach it; TypeScript and Python SDKs pass conformance; repository public.

## Outline: Plan E

Split per extraction when reached: one plan each for `native-sessions`, `tier-first-gateway`, config layers and remote stores, and native-turn v2.

## Plan A outcome (2026-12-08)
- `ryanhelms/harness-router` is public. `main` holds releases; `develop` is the integration branch for Plans B–E.
- v0.2.0 is released from this repository. The public `ryanhelms/marketplace` vendors the thin wrapper through `vendor.json` and its shared `vendor.yml` (marketplace PR #7). The caller workflow needs the `MARKETPLACE_TOKEN` secret.
- The `harness-router-0.1.x` releases stayed in the private `ryanhelms/marketplace-private`.
- `fanout share` pins agent-bus 0.5.0. Its real-CLI tests read `HARNESS_ROUTER_AGENT_BUS_SOURCE`.
- Not done from the original Phase 4: `go.work` and the marketplace pin-check script no longer apply after the marketplace split.
