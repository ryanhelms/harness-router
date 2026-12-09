---
phase: 2
title: "reserve-image-models"
status: completed
priority: P1
effort: "1d"
depends_on: [1]
---

# Phase 2: Reserve first-party image model IDs

## Overview
Today `config.init()` registers ming and flux3. If images is off or not built, `mlx/ming` would hit "unknown protocol" and lock routing. Do not weaken that check. Instead, `config` reserves the first-party IDs and protocols (`mlx/ming`/`ming`, `mlx/flux3-klein`/`flux3`) as data, with no code. A model is **Unavailable** only when all of these hold:
- its ID and protocol are reserved;
- no linked plugin registered it;
- it is `local: true`;
- it has no `url` or `key_env`.

An Unavailable model is kept, round-trips unchanged, and is never eligible. Everything else that is unknown still fails to load. The catalog lists models of *linked* plugins; being enabled gates only the admitter and executor (Phases 7, 10).

## Tests (write first)
- [ ] `TestReservedModelUnavailable`: with ming and flux3 unregistered, a config holding both and an enabled `image-generation` work type loads. `Capability()` is `Unavailable`; the work type is valid with no eligible candidates.
- [ ] `TestUnknownProtocolStillFatal`: an unknown protocol with a URL fails with "unknown protocol"; a reserved ID with a `url` or `key_env`, or with `local: false`, fails too.
- [ ] With today's registrations, every Phase 1 test and existing config test passes unchanged.
- [ ] A rule or tier editor save on such a config keeps the Unavailable models and work types byte-for-byte.
- [ ] `TestDecisionSnapshotSkipsUnavailable`: in tier_first, `decisionSnapshot` lists no Unavailable model as a candidate.
- [ ] `RegisterGeneratorModel` rejects kernel protocols and a second registration of an ID with a different descriptor.

## Files
- **Modify:** `internal/config/worktype.go` (`GeneratorModel`, `RegisterGeneratorModel`, `reservedGenerators`, `Unavailable`; keep `ImageWorker` as a shim until Phase 8)
- **Modify:** `internal/config/config.go` (`validateBaseline`: reserved-and-unregistered path; `:186` compares with `ImageGeneration`, so add an explicit `Unavailable` case)
- **Modify:** `internal/config/decision_policy.go` (`:76` excludes `Unavailable`)
- **Modify:** `internal/config/worktype_store.go` (summary reports Unavailable models)
- **Create:** `internal/config/generator_models_test.go`

## Steps
1. Write the failing tests.
2. Audit every `Capability()` caller for an explicit `Unavailable` case, not only `!= TextGeneration`. In `config`: `config.go`, `decision_policy.go`, `rules.go`, `routing.go`, `rule_editor.go`. Outside `config` (`egress/client.go`, `egress/codec.go`, `ingress/server.go` `/v1/models`, `router/router.go`, `router/eval.go`), every caller requires `TextGeneration` and needs no edit; a test per package confirms it. If one does need an edit, add it to this list and keep it out of Phase 3's wave.
3. Tests that change the catalog snapshot it and restore it with `t.Cleanup`; never reset it globally.

## Success Criteria
- [ ] Config, router and Phase 1 tests pass with `-race`.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v ./internal/config) && grep -q -- '--- PASS: TestReservedModelUnavailable' <<<"$out" && grep -q -- '--- PASS: TestUnknownProtocolStillFatal' <<<"$out" && grep -q -- '--- PASS: TestDecisionSnapshotSkipsUnavailable' <<<"$out" && make test`

## Risks
- `Capability() == ""` already means decision-only (`systemone`) → use a distinct constant; a test checks that `DecisionOnly()` is unchanged.
