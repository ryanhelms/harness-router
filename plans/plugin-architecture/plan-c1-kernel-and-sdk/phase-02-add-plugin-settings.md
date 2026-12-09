---
phase: 2
title: "add-plugin-settings"
status: completed
priority: P1
effort: "4h"
depends_on: []
---

# Phase 2: Add the `plugins:` setting

## Overview
Add a strictly decoded `plugins:` section to `config.yaml`: a disabled list and per-slot contribution order. The loader reads it through the backend before the full decode. Plan B Phase 4 (store through the backend) is on `develop`.

## Tests (write first)
- [x] `TestPluginSettingsDefault`: a missing `plugins:` section means every linked plugin is enabled and nothing is reordered.
- [x] `plugins: {disabled: [images], order: {kernel.generate: [images]}}` round-trips through the file backend unchanged.
- [x] Unknown keys, duplicate IDs, a slot ID without a dot, or disabling `kernel` are rejected.
- [x] `TestPluginSettingsLenient`: `PluginSettings(raw)` reads only `plugins:` and succeeds on a document whose other sections would fail full validation.
- [x] `TestPluginsOutsideFingerprint`: changing `plugins:` does not change `setupFingerprint`, so routing does not relock.
- [x] A workspace override that sets `plugins:` is rejected.

## Files
- **Create:** `internal/config/plugins.go` (`Plugins{Disabled []string; Order map[string][]string}`, `PluginSettings(raw []byte)`)
- **Create:** `internal/config/plugins_test.go`
- **Modify:** `internal/config/config.go` (field on `Config`, validation hook)
- **Modify:** `plans/plugin-architecture/decisions.md` (only if the fingerprint entry changed during review)

## Steps
1. Write the failing tests.
2. Add the type and its validation; keep the YAML field `omitempty`, so an unchanged save writes no new key.
3. Add the lenient reader for the loader.

## Success Criteria
- [x] Config tests pass; existing `config.yaml` fixtures load byte-for-byte unchanged.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v ./internal/config) && grep -q -- '--- PASS: TestPluginSettingsLenient' <<<"$out" && grep -q -- '--- PASS: TestPluginsOutsideFingerprint' <<<"$out" && make test`

## Risks
- Leaving `plugins:` out of the fingerprint lets a user turn a plugin on without re-verifying. `setupFingerprint` covers only decision models, mode, timeout, confidence and prompt (`internal/config/setup.go`), and images adds only local, sandboxed targets. Recorded in `decisions.md`.
