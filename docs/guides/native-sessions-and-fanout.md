---
type: Guide
title: Native Sessions & Multi-Harness Fan-Out
description: Supervising reconnectable Claude Code, Codex, and sandboxed Antigravity sessions, isolated git worktrees, parallel fan-out, synthesis, and Agent Bus room sharing.
status: stable
tags: [guide, sessions, fanout, worktrees, sandboxing, antigravity, agent-bus]
generated:
  by: plugin-forge/0.4.0
  at: "2026-12-10T22:40:00Z"
stale_after: "2027-06-10T00:00:00Z"
---

# Native Sessions & Multi-Harness Fan-Out

Harness Router supervises native coding-agent processes (`internal/sessions/`, `internal/harnesses/`) independently of any single terminal or MCP client. Each target uses its own native login and CLI protocol while sharing a unified workspace-scoped event stream, exclusive controller leases, and optional isolated git worktrees.

## Built-In Profiles & Native Drivers

The profile registry lives at `~/.harness-router/harness-profiles.json` (up to 48 aliases, revision-checked on edits). Five built-in aliases ship by default:

| Alias | Kind | Executable | Native Driver Protocol | Built-In Capabilities |
| --- | --- | --- | --- | --- |
| `codex` | `codex` | `codex` | `codex-app-server` | `stream`, `resume`, `interrupt`, `approvals` |
| `claude` | `claude` | `claude` | `claude-stream-json` | `stream`, `resume`, `interrupt`, optional `approvals` |
| `gemini-neon` | `antigravity` | `agy` (model `gemini-4-neon-medium`) | `antigravity-acp` | `stream`, `approvals` |
| `pi` | `pi` | `pi` | Profile / adapter entry | Local prompt hook & gateway |
| `copilot` | `copilot` | `copilot` | Profile / adapter entry | `native-turn` / `tier_first` |

### Environment Isolation & OS Workspace Confinement

- **Allowlisted child environment:** `sessions.nativeEnv` forwards only user identity, locale, proxy/CA certs, and profile directory (`CODEX_HOME` or `CLAUDE_CONFIG_DIR`). Router admin tokens, provider API keys from `~/.harness-router/.env`, and gateway override URLs never cross into managed native children. Managed children also receive `HARNESS_ROUTER_MANAGED_SESSION` so they cannot recursively spawn sibling sessions or alter onboarding.
- **Antigravity (`agy`) OS sandboxing:** Because ACP agents can execute tools directly, `internal/sessions/confinement.go` enforces an outer OS sandbox around every `antigravity` session:
  - **macOS:** `/usr/bin/sandbox-exec` denying `file-write*` and `file-read-data` by default, allowing reads of the target workspace directory, system libraries, and read-only Keychain access, and granting writes only inside the isolated worktree (when `--mode isolated`) and Antigravity's native state/temp directories.
  - **Linux:** Bubblewrap (`bwrap --die-with-parent --unshare-pid --tmpfs /`) with explicit read-only binds of system paths and `--ro-bind` (read-only) or `--bind` (isolated) on the workspace directory.
  - Platforms without an enforced workspace sandbox refuse to launch `antigravity` sessions.
- **Trusted workspace profile overrides:** Workspace-scoped profile overrides (`harness set-profile --scope workspace`) can customize descriptions or models, but cannot introduce an executable path or `profile_dir` that has not already been registered globally.

## Readiness, Onboarding & Profiles

Installation and vendor login are always explicit operator actions—routine discovery never installs binaries or opens browser logins unexpectedly.

```sh
# Inspect all profiles, versions, auth state, and next_action
harness-router harness list
harness-router harness doctor gemini-neon

# Explicitly install or sign in (terminal or MCP with install_if_missing / sign_in)
harness-router harness install gemini-neon
harness-router harness login gemini-neon --interactive

# Inspect or update global / workspace aliases
harness-router harness profiles --scope workspace
```

From MCP, call `harness_list` or `harness_doctor`, use `harness_ensure` (with `install_if_missing: true` and/or `sign_in: true` only when requested by the user), and poll `harness_operation` with the returned operation ID (or abort via `harness_cancel`).

## Reconnectable Sessions & Worktree Modes

Sessions default to **`read-only`** mode. Pass `--mode isolated` (CLI) or `"mode": "isolated"` (MCP) to provision a dedicated git worktree per session so edits stay quarantined from your main checkout and can be inspected cleanly with `session diff`.

```sh
# Start a session and attach interactively (acquires exclusive controller lease)
harness-router session start codex
harness-router session start claude --mode isolated
harness-router session attach <session-id> --interactive

# Inspect diffs from an isolated session or retry a failed turn
harness-router session diff <session-id>
harness-router session retry <turn-id> --key retry-1 --prompt "Original prompt"
```

While attached via `session attach <id> --interactive`, you can send follow-up prompts directly or issue control slash commands:

- `/interrupt` — interrupt the currently running native turn.
- `/approve <approval-id>` / `/deny <approval-id>` — relay a human tool-approval decision.
- `/exit` — release the controller lease and detach while leaving the session intact.

Non-interactive observers (terminal `session events`, MCP `session_events`, or the **Sessions** panel in `harness-router ui`) poll sequenced events using the returned `next` cursor (`after` + `wait_ms`) without disturbing the active controller.

## Multi-Harness Fan-Out, Synthesis & Agent Bus Sharing

Fan-out submits the same prompt concurrently to up to 8 named targets (each running in its own supervised session, sharing `read-only` or per-target `isolated` git worktrees) and returns a `fan_<32-hex>` group ID:

```sh
printf '%s' 'Review the error handling. Include one concrete example.' |
  harness-router fanout run --target claude --target codex --target gemini-neon --prompt-stdin

harness-router fanout watch <group-id>
harness-router fanout results <group-id>
```

### Targeted Retry & Synthesis

- **Retry one failed child without re-running healthy siblings:** Pass the failed child's **turn ID**, original prompt, and a fresh idempotency `--key` to `fanout retry` (or MCP `fanout_retry`).
- **Request an explicit synthesis pass:** Once a group finishes, ask one target harness to synthesize the attributed answers:
  ```sh
  harness-router fanout synthesize <group-id> --target claude --key synth-1 --prompt "Compare findings and rank the top 3 fixes."
  ```
- **Idempotency:** Submitting `fanout run` with the same `key` and identical arguments returns the existing group rather than spawning duplicate work.

### Sharing Group Status to an Agent Bus Room

When explicitly requested, `fanout share <group-id> --room <room>` (or MCP `fanout_share`) posts **only** the group's overall status and each target's terminal status (`completed`, `failed`, `canceled`, or `interrupted`) as a `PROGRESS` envelope to the named Agent Bus room—answers, prompts, errors, native IDs, file paths, and artifacts are structurally excluded from the projection.

Harness Router verifies the Agent Bus CLI runtime files by SHA-256 before executing them from a clean temporary directory:
- By default, it locates the installed Agent Bus `0.5.0` plugin under `CODEX_HOME` or `CLAUDE_CONFIG_DIR` caches and verifies its bundled SHA-256 digest.
- Operators can bind a different verified installation globally via `~/.harness-router/agent-bus-share.json` (`plugin_root`, `sha256`, optional `node`, optional `pass_slack_bot_token`). See [Plugin Architecture (RFC)](../architecture/plugin-architecture.md) for the Phase 8 plan to trust Agent Bus release checksums dynamically.

## Privacy & Replay Retention

- Before any session or fan-out prompt dispatches to a native harness, `ingress.authorizeNative` runs deterministic privacy checks (`router.PreviewRules`) against the workspace's effective policy and refuses (`403`) any prompt flagged private or blocked.
- Persisted native session transcripts are disabled by default. Opt in with `HARNESS_ROUTER_REPLAY_RETENTION` (for example `1h`, up to a hard maximum of `24h`) for encrypted, time-limited transcript storage under `HARNESS_ROUTER_HOME`.

## Related Documentation

- [Harness Router Overview](../getting-started/overview.md) — Quickstart and architecture summary.
- [Harness Integration & Local Services](harness-integration.md) — Installing hooks, adapters, and standalone skills.
- [Routing, Privacy & Gateway Architecture](../architecture/routing-and-privacy.md) — Workspace privacy enforcement and telemetry recording.
- [CLI, MCP Tools & Configuration Reference](../reference/cli-and-mcp.md) — Full schemas for all 10 `harness_*`, 12 `session_*`, and 6 `fanout_*` MCP tools.
- [Verification & Benchmarks](../architecture/verification.md) — Isolated-worktree race testing and Agent Bus room verification logs.
