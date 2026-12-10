---
type: Overview
title: Harness Router Overview
description: Single-process loopback router keeping ordinary turns in your calling harness while selectively offloading eligible standalone tasks to verified local models.
status: stable
tags: [overview, harness-router, routing, local-models, fanout]
generated:
  by: plugin-forge/0.4.0
  at: "2026-12-10T21:30:00Z"
stale_after: "2027-06-10T00:00:00Z"
---

# Harness Router Overview

**Harness Router** runs as a single loopback Go binary that keeps ordinary turns in your calling harness (Claude Code, Codex, Pi, Antigravity) while using a verified System One decision model (local Ollama Tev1 or hosted SubQ Snap) to intercept and offload eligible standalone tasks or fan out prompts across multiple native harnesses.

## Quickstart

```bash
router="$(./scripts/ensure-binary.sh)"
"$router" setup --provider local --model tev1:4b
"$router" start
"$router" detect
"$router" test-route "Compare two approaches to database locking."
"$router" ui
```

## Documentation Map

- **Architecture & Verification:**
  - [Plugin Architecture](../architecture/plugin-architecture.md) — Locked kernel, three-tier plugin slots, replaceable config stores, and multi-language SDK roadmap.
  - [Verification & Benchmarks](../architecture/verification.md) — End-to-end verification logs, latency budgets, and reproducible test commands.
- **Reference & Runtime Mounts:**
  - [Brand Kit](../reference/brand-kit.md) — Confluence logo marks, icon sizes, palette tokens, and typography.
  - **Plugin References** (mounted read-only from `references/`): decision models, local image workers, MCP configuration, native turn protocol, port 80, and vendoring.
  - **Skills & Commands** (mounted read-only from `skills/`): setup and calibration skill.
