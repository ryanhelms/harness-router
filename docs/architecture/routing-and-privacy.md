---
type: Architecture
title: Routing, Privacy & Gateway Architecture
description: Implemented v0.2.0 runtime architecture covering the loopback Go daemon, Stage A/B decision pipeline, System One scoring, privacy fail-closed rules, multi-protocol gateway, and dashboard security.
status: stable
tags: [architecture, routing, privacy, systemone, gateway, dashboard, telemetry]
generated:
  by: plugin-forge/0.4.0
  at: "2026-12-10T22:40:00Z"
stale_after: "2027-06-10T00:00:00Z"
---

# Routing, Privacy & Gateway Architecture

This document describes the **implemented `v0.2.0` runtime architecture** of Harness Router (`cmd/harness-router/` and `internal/`). For the proposed future kernel-and-SDK plugin extraction plan, see [Plugin Architecture (RFC)](plugin-architecture.md).

## Single-Process Loopback Daemon

Harness Router compiles to a single CGO-free Go binary (`CGO_ENABLED=0`, SQLite via pure-Go `modernc.org/sqlite`). At startup (`cmd/harness-router/main.go`), the process caps Go memory at `32 MiB` unless `GOMEMLIMIT` is explicitly set, acquires a machine-wide singleton lease (`internal/service/`), writes runtime metadata to `~/.harness-router/runtime.json`, and binds an HTTP server strictly to loopback.

Every inbound HTTP request passes through `ingress.Server.ServeHTTP` (`internal/ingress/server.go`):

1. **Host header allowlist:** Rejects (`403`) any `Host` other than `localhost`, `127.0.0.1`, or `harness-router.localhost` (with optional valid port) to defeat DNS rebinding.
2. **Public health & dashboard shell:** `GET /health` responds with signed daemon health metadata; dashboard HTML/JS/CSS and `/api/*` delegate to `internal/ui/` (which enforces view-scoped cookie auth on all data endpoints).
3. **Bearer authentication:** All control endpoints (`/_router/*`) and gateway routes (`/v1/*`, `/v1beta/models/*`) require constant-time verification against `HARNESS_ROUTER_TOKEN` (via `Authorization: Bearer`, `x-api-key`, or `x-goog-api-key`).
4. **Setup verification gate:** Unverified configurations return HTTP `412 Precondition Failed` on inference and native-turn endpoints while keeping `/health` and the workspace dashboard online so operators can finish verification in `/routing.html`.
5. **Fail-closed configuration watch:** A background watcher (`main.go:watch`) monitors `~/.harness-router/config.yaml` and `decision-setup.json` every second. If an edited file fails strict YAML decoding (`KnownFields(true)`), private-path symlink resolution, or setup receipt checks, `Store.Reload` revokes active verification so traffic stops cleanly instead of running with stale privacy rules.

## Routing Modes

### `provider_first` (Default)

Omitted `routing_mode` and explicit `routing_mode: provider_first` both preserve native execution. Native prompt hooks or `harness-router native-turn` submit a version-1 JSON envelope to `POST /_router/native-turn`, which executes `Engine.nativeDecision` (`internal/router/native.go`, `internal/router/worktype.go`):

1. **Privacy detection (Stage A, always first):** Marks a turn `private` if any of the following trigger:
   - The canonical `cwd` or `repo_root` falls inside any symlink-resolved path in `private_paths`.
   - The prompt contains `@private` or `@local`, targets model `private`, carries retained private session history, or matches the built-in credential/secret scanner (PEM private keys, `api_key`/`access_token`/`secret_key`/`password` assignments, `sk-`, `gh[pousr]_`, `AKIA` keys).
   - For dynamic work types, if any eligible work type's own name, description, examples, or candidate preferences match the secret scanner, scoring is automatically restricted to local voters (`localOnly = true`).
2. **Non-human & continuation pass-through:** Tool continuations and non-human turns never trigger local interception (`provider` for ordinary turns, `block` if private).
3. **Explicit rule & dynamic work-type eligibility:**
   - First matches ordered enabled `rules` by harness, workspace path (`.` resolves to exact directory and descendants), and keyword phrases.
   - If a matching rule targets a **work type**, scoring narrows to that single work type. If no explicit rule matches, all enabled `work_types` with compatible local candidates compete.
   - **Image prompt pre-filters (`internal/router/worktype.go`):** Before contacting any decision model for an `image.generate` work type, deterministic regex guards skip meta/coding/prompt-writing requests, tool-action requests, image edits (`inpaint`, `upscale`, `edit this image`), non-square orientations or unsupported formats (`svg`, `jpeg`, `webp`, multi-image batches), and sizes unsupported by the installed MLX workers.
4. **System One scoring (Stage B):**
   - Sends one `POST /v1/systemone` request containing binary `noul` probability questions (`confirm_local_rule` for explicit model/tier rules, or one question per eligible work type and per candidate preference).
   - Evaluates ordered `decision_models` within the shared `decision_timeout_ms` budget (split evenly across remaining fallbacks). Private turns may consult **only** verified local Ollama decision models (`m.Local == true`).
   - A work type wins only when its probability `p > 0.5`, `p >= min_confidence`, and the gap over the runner-up is at least `work_type_margin` (default `0.05`). A confident `no` (`1 - maxP >= min_confidence`) ends the vote immediately.
   - If a candidate preference on the winning work type scores `> 0.5` and `>= min_confidence`, that candidate moves to the front of the execution fallback chain; otherwise configuration order is preserved.
5. **Action resolution:**
   - Approved text work executes locally via `internal/egress/` (verifying local Ollama manifest before execution) and returns `{"schema_version":1,"action":"local","text":"..."}`.
   - Approved image work enqueues a sandboxed MLX render job in `internal/media/` and returns `action: "local"` immediately with `job_id`, `job_url`, and receipt text.
   - Unapproved ordinary turns return `{"schema_version":1,"action":"provider"}`; unapproved private turns fail closed with `{"schema_version":1,"action":"block","text":"..."}`.

### `tier_first` (Opt-In Multi-Protocol Gateway)

Setting `routing_mode: tier_first` enables the full authenticated proxy across four wire protocols (`internal/ingress/server.go`, `internal/egress/`):

- **Anthropic Messages:** `POST /v1/messages` and `POST /v1/messages/count_tokens`
- **OpenAI Responses:** `POST /v1/responses` (with cross-turn response history recovery via `previous_response_id`)
- **OpenAI Chat Completions:** `POST /v1/chat/completions`
- **Google Gemini:** `POST /v1beta/models/<model>:generateContent` and `:streamGenerateContent`
- **Model Discovery:** `GET /v1/models` (lists `auto`, configured tiers, text generation models, and enabled text work types)

In `tier_first` mode, Stage A handles privacy, tool-loop stickiness, `large_context_tokens` (default `16000`), explicit model/tier selection, inline `@tier`/`@provider`/`@local`/`@private` tags, work rules, background utility prompts (title/summary generation → `trivial`), and session affinity (`stickiness: session|turn`). Unresolved human turns fall through to Stage B generation-based tier classification (`trivial`, `coding`, `reasoning`, `large_context`, `private`), warm prompt cache stickiness (`cache_stickiness_tokens`, default `2048`, avoiding unnecessary switches when confidence `< 0.92` and no major tier jump occurred), cross-protocol SSE relay across all 16 source/target combinations, and retry/failover on HTTP `429`/`5xx` or pre-first-byte disconnects.

## Workspace Context & Configuration Scope

- Global configuration lives in `~/.harness-router/config.yaml` with workspace-specific overrides keyed by canonical directory under `workspace_overrides`.
- Work types inherit by stable ID; explicit rules track stable `id` values and per-workspace deltas (`rule_sources` and `reset_ids`) so unrelated global additions propagate automatically.
- Every headless mutation via CLI (`config apply`, `rules apply`) or MCP (`apply_changes`, `apply_rules`, `reset_rules`) requires the current base `revision` digest to prevent lost concurrent edits (`revision_conflict`).
- In gateway mode, clients without custom header support pass workspace context through path prefixes (`/h/<harness>/w/<context-id>/...` registered via `POST /_router/context`) or via `X-Harness-Id` and `X-Harness-Cwd` headers.

## Dashboard Security & Telemetry

- **Ticket-to-cookie exchange (`internal/ui/server.go`):** `harness-router ui` requests a 64-hex single-use ticket from `POST /_router/ui/ticket` bound to the caller's exact canonical CWD (60-second TTL). Opening the link exchanges the fragment ticket via same-origin `POST /_router/ui/exchange` for a per-view `HttpOnly`, `SameSite=Strict` cookie (8-hour TTL) paired with an `X-Harness-Router-View` header so tabs in different workspaces cannot collide or cross-read.
- **Strict CSP:** Every dashboard response enforces `default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; img-src 'self' data: blob:; font-src 'self'; frame-ancestors 'none'; form-action 'none'; base-uri 'none'` with zero external CDNs or build step.
- **Telemetry & diagnostics (`internal/telemetry/`):** Stores routing metadata (stage, work type, matched rule, decision latency, TTFT, failovers, token counts, and managed native session outcomes) in SQLite, with an optional `jsonl_mirror: true` export. Live traces stream over SSE (`GET /api/events/stream`). Raw request payloads are never written to ordinary telemetry; opt-in diagnostics via `start --debug-payloads` / `serve --debug-payloads` write capped (64 KiB) entries to a separate private `debug-payloads.jsonl`.

## Related Documentation

- [Harness Router Overview](../getting-started/overview.md) — First-run setup and System One quickstart.
- [Harness Integration & Local Services](../guides/harness-integration.md) — Prompt hooks, wrappers, local MLX image workers, and Port 80 services.
- [Native Sessions & Multi-Harness Fan-Out](../guides/native-sessions-and-fanout.md) — Managed session isolation and fan-out execution.
- [CLI, MCP Tools & Configuration Reference](../reference/cli-and-mcp.md) — Full YAML/JSON schemas, HTTP routes, and 44 MCP tools.
- [Plugin Architecture (RFC)](plugin-architecture.md) — Proposed future slot and SDK decomposition of these runtime seams.
- [Verification & Benchmarks](verification.md) — Measured Stage A latency, 50-stream SSE overhead, cold-start RSS, and calibration gates.
