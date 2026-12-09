---
phase: 8
title: "keep-disabled-plugin-models"
status: pending
priority: P1
effort: "1d"
depends_on: [1, 3]
---

# Phase 8: Keep models and work types whose plugin is off

## Overview
Today `config.init()` registers ming and flux3, and `Model.Capability()` and `validateBaseline` depend on that registry. If images is off, `mlx/ming` has an unknown protocol, fails URL validation, and routing locks. Replace the image-worker registry in `config` with a generic catalog of generator models that the loader fills from enabled plugins. A model whose protocol no enabled generator claims becomes **unavailable**: it is kept, round-trips unchanged, and is never eligible.

## Tests (write first)
- [ ] An empty catalog and a config with `mlx/ming`, `mlx/flux3-klein` and an enabled `image-generation` work type: it loads, `Capability()` is `Unavailable`, and the work type is valid but has no eligible candidates.
- [ ] With the catalog filled as today, every Phase 1 test and existing config test passes unchanged.
- [ ] A rule or tier editor save on such a config keeps the unavailable models and work types byte-for-byte.
- [ ] `RegisterGeneratorModel` rejects kernel protocols (`chat`, `anthropic`, `ollama`, `responses`, `gemini`, `systemone`) and a second registration of an ID with a different descriptor.
- [ ] A configured model whose fields differ from its registered descriptor is still rejected, as today.
- [ ] `RegisterImageModel` with an unavailable ID returns `ErrInvalidRouting`.

## Files
- **Modify:** `internal/config/worktype.go` (`GeneratorModel{ID, Protocol, WireModel, Capability}`, `RegisterGeneratorModel`, `Unavailable`; keep `ImageWorker` as a shim until Phase 17)
- **Modify:** `internal/config/config.go` (`validateBaseline` accepts unavailable models without URL checks)
- **Modify:** `internal/config/worktype_store.go` (summary reports unavailable models)
- **Create:** `internal/config/generator_models_test.go`

## Steps
1. Write the failing tests.
2. Move `SquareSizes` out of the catalog: sizes become images data (Phase 17). Until then, the shim keeps today's descriptors.
3. Keep `config.init()` filling the catalog until Phase 14 moves registration to `cmd`. Tests reset the catalog explicitly.
4. In work-type validation, a candidate whose capability is `Unavailable` matches any non-text work type but is never eligible.

## Success Criteria
- [ ] Config tests and Phase 1 tests pass with `-race`.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && GOWORK=off go test -mod=readonly -race ./internal/config/... ./internal/router ./cmd/harness-router && make test`

## Risks
- `Capability() == ""` already means decision-only (`systemone`) → use a distinct constant, and test that `DecisionOnly()` is unchanged.
- Egress or router code treats an unknown capability as text → audit every `Capability()` caller (`egress/client.go`, `egress/codec.go`, `ingress/server.go` `/v1/models`, `router.go:134`, `rules.go`, `routing.go`, `rule_editor.go`, `decision_policy.go`, `eval.go`); each compares with `TextGeneration`, so `Unavailable` is excluded.
