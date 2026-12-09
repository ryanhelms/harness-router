# Audit: Plan B, open the kernel seams

Auditor: independent clean-context subagent · 2026-12-08 · Verdict: **revise-before-cook** (1 critical, 5 high, 9 medium, 4 low)

> Phases 1, 6 and 7 are sound, but the config phases (3–5) are out of order and miss real behaviour: the setup lock, bare unchanged() checks, the symlink recheck and os.IsNotExist callers. Phase 2 would block every local decision that has no capability set.

| Sev | Phase | Finding | Disposition |
|---|---|---|---|
| CRITICAL | 4 | Editors commit via `setupTransaction.publish` (setup.go:197; decision_policy.go:131, policy_edit.go:177) and the fake backend needs `Store` to hold a backend (config.go), both Phase 5 files. | New Phase 4 wires `Store` backend (nil → `FileBackend(home)`) and moves `setupTransaction` onto `Tx` before editors convert. |
| HIGH | 3 | File `Tx` omits `decision-setup.lock` (setup.go:146-157) and bare `unchanged()` checks; no-op Commit would change the inode and trigger reloads. | `Begin` takes the lock; `Tx.Check()`; unchanged bytes only check. Contract tests added. |
| HIGH | 3 | Hash-only revision drops symlink-target and fresh-state rechecks (setup.go:177-195). | `Tx` keeps target and fresh flag; tests for retargeted symlink and file appearing. |
| HIGH | 3 | `ErrNotFound` breaks `os.IsNotExist` callers (rules_config.go:52, config_command.go:79, adapters/command.go:230, decision_policy.go:56/144). | Not-found error wraps `fs.ErrNotExist` in a `*fs.PathError`; contract test; `./internal/adapters` in Verify. |
| HIGH | 2 | Empty `Decision.Capability` is the normal text path; blocking on lookup changes routing. | Empty capability resolves to `text.generate`; test added. |
| HIGH | 4 | No characterization tests for no-op saves and lock serialization. | Written first against today's code in new Phase 4. |
| MEDIUM | 5 | "Conflict leaves both files" contradicts `CompleteSetup` deleting the receipt (setup.go:327-332). | Test narrowed; re-verification outcome stated. |
| MEDIUM | plan | Setup sequence description incomplete (bridge receipt, compaction, no-prior, unchanged bytes, `PrepareDashboard`). | Full sequence in Constraints; tests per branch. |
| MEDIUM | 3 | "Move, not copy" impossible in Phase 3. | Phase 3 duplicates; Phase 4 deletes the copies. |
| MEDIUM | 3 | Contract suite in `_test.go` cannot be reused. | `internal/config/backendtest`. |
| MEDIUM | 3 | Interface differs from the design. | Exact interface listed; design updated in Phase 3. |
| MEDIUM | 1 | Invalid extension drops a telemetry batch (store.go:253-256); cap unenforced. | Sanitize in `telemetry.Store.Record`; tests. |
| MEDIUM | 1 | `decisionEvent` is unexported; no internal test file listed. | `internal/ingress/decision_event_test.go`. |
| MEDIUM | 4 | Named test files do not exist; `./internal/ingress` missing; `make test` not per phase. | Real files named; every Verify ends with `make test`. |
| MEDIUM | 7 | Broker tests rely on undefined validator, locality and outcome. | Stubs: `Validator`, caller-supplied `Locality`, `ErrReplyInvalid`. |
| LOW | 2 | Grep criterion matches nothing with `config.ImageGeneration`. | Criterion changed; relation to `RegisterImageWorker` stated. |
| LOW | 1 | RawMessage is compacted. | Semantic equality. |
| LOW | 2 | `&Server{}` literals skip the registry. | Nil registry falls back to text. |
| LOW | 7 | Grants and locality missing from Phase 6 types; CI retry unowned. | `Contribution` gains `Grants`, `Locality`; retry dropped. |

## Disposition
All findings applied on 2026-12-08. The config work is now four phases (3–6), so Plan B has eight phases.
