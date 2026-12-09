---
phase: 3
title: "add-plugin-settings"
status: pending
priority: P1
effort: "4h"
depends_on: []  # external: Plan B phases 4–6 must be on develop
---

# Phase 3: Add the `plugins:` setting

## Overview
Add a strictly decoded `plugins:` section to `config.yaml`: a disabled list and per-slot contribution order. The loader must read it before the full decode, because full validation depends on which plugins are on (Phase 8). This needs Plan B Phases 4–6 (the store on `Backend`), which are not on `develop` yet.

## Tests (write first)
- [ ] A missing `plugins:` section means every linked plugin is enabled and nothing is reordered.
- [ ] `plugins: {disabled: [images], order: {kernel.generate: [images]}}` round-trips through the file backend unchanged.
- [ ] Unknown keys, duplicate IDs, a slot ID without a dot, or disabling `kernel` are rejected.
- [ ] `PluginSettings(raw)` reads only `plugins:` and succeeds on a document whose other sections would fail full validation.
- [ ] Changing `plugins:` does not change `setupFingerprint`, so routing does not relock.
- [ ] `plugins:` is global only: a workspace override that sets it is rejected.

## Files
- **Create:** `internal/config/plugins.go` (`Plugins{Disabled []string; Order map[string][]string}`, `PluginSettings(raw []byte)`)
- **Create:** `internal/config/plugins_test.go`
- **Modify:** `internal/config/config.go` (field on `Config`, validation hook)

## Steps
1. Write the failing tests.
2. Add the type and its validation; keep the YAML field `omitempty` so an unchanged save writes no new key.
3. Add the lenient reader for the loader.

## Success Criteria
- [ ] Config tests pass; existing `config.yaml` fixtures load byte-for-byte unchanged.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && GOWORK=off go test -mod=readonly -race ./internal/config/... && make test`

## Risks
- Leaving the fingerprint unchanged lets a user turn images on without re-verifying → images adds only local, sandboxed targets; recorded in `decisions.md`.
