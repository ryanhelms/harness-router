# Audit: Plan C (SDK and images) against `origin/develop`

Audited 2026-12-08 against `origin/develop` at `347fa53` (Plan B Phases 1–4, 7, 8). Code was read with `git show origin/develop:<path>`. Empirical checks ran on a `git archive` copy in a scratch directory, not in the main clone.

**Verdict: revise-before-cook.** No finding is critical, but 8 high findings break a phase's own tests, a guardrail, or a privacy rule if cooked as written. All have fixes that fit inside the plan.

Counts: CRITICAL 0 · HIGH 8 · MEDIUM 15 · LOW 11

## Findings

| # | Severity | Phase | Finding | Suggested fix |
|---|---|---|---|---|
| H1 | HIGH | 10, 16, 18 | `kernel.generate` is an Extend slot, and `broker.Call` delivers to **every** contribution (`internal/kernel/broker/broker.go`, loop over `b.reg.Contributions(slotID)`). No call reaches only one contributor. If cooked literally, `run` reaches every generator on every turn: the text and image executors, and in Plan D third-party generators. Each receives the prompt. Phase 10 also never says the call carries `private` when `d.Private` is set, so Phase 18's private-gating test can pass without proving anything. | Keep `capability.Registry` (it already refuses duplicates) as the selector. Add a targeted delivery (`Broker.CallPlugin(ctx, caller, slot, plugin, labels, req)`, or select the contribution first and deliver only to it) in Phase 2 or Phase 10. Add Phase 10 tests: the call carries `prompt` always and `private` when `d.Private` is set; a generator that does not serve the capability never receives the request. |
| H2 | HIGH | 8 (and 14, 22) | Today an unknown protocol fails to load (`internal/config/config.go:198-201`, "unknown protocol"). That is a fail-closed check. Phase 8 makes any protocol "no enabled generator claims" **Unavailable** and skips URL checks. Under `-tags no_images` the catalog is empty, so this has to cover every unknown protocol, including a mistyped remote endpoint. That weakens a fail-closed check, which `decisions.md` lists under **Never**. The decided trade-off covers models "whose plugin is off", not arbitrary unknown protocols. | Keep "unknown protocol" fatal. In `config`, reserve the first-party generator IDs and protocols (`mlx/ming`/`ming`, `mlx/flux3-klein`/`flux3`; IDs only, no code). Treat a model as Unavailable only when its ID and protocol are reserved, no linked plugin registered it, it is `local: true`, and it has no `url` or `key_env`. Add a test: an unknown protocol with a URL still fails to load. |
| H3 | HIGH | 12 | `decisionEvent` drops all extensions for private decisions (`internal/ingress/server.go:416-421`). Its comment defers that policy to Plan C: "Private decisions record no extensions until Plan C defines what plugins may record for them". Plan C never defines it. If `queueImage` writes `Extensions["images"].job_id` on the event directly, it bypasses the private guard. If it goes through the decision, private image events lose `job_id`, which `Event.JobID` records today (`native.go:230`), and Phase 1's event test breaks. `server.go` is not in Phase 12's files. | Decide the policy in Phase 12 and record it in `decisions.md`. For example: a namespace may record non-content identifiers on private turns only when the kernel allowlists them, and `images.job_id` is the only one now. Add `server.go` to the files. Test that a private image event keeps `job_id` and nothing else. Update the `server.go` comment. |
| H4 | HIGH | 19, 21 | Receipt links work **without** a dashboard session. `serveJobs` accepts the `X-Harness-Router-Receipt` header and refuses only mutation (`internal/ui/jobs.go`, "receipt" branch before `s.auth.session`). Phase 19 requires a signed workspace session for every `/api/plugins/<id>/*` request. Phase 21 forwards `/api/jobs` to the panel. So Phase 21 cannot keep Phase 1's receipt-link test. | In Phase 19, let a panel declare a read-only receipt mode. The kernel decrypts the receipt with the plugin's key and passes the handler a workspace scoped to the one job. Or keep `/api/jobs` receipt handling as a kernel alias that calls the plugin with a receipt-scoped workspace. Add a Phase 19 test for a receipt-only GET and a refused receipt mutation. |
| H5 | HIGH | 14 | Phase 14 removes the ming and flux3 registration from `config.init()` and moves it to `cmd/harness-router/plugins_images.go`. Every test outside `cmd` that relies on those models then sees them as Unavailable: `internal/config/worktype_test.go`, `internal/router/worktype_test.go`, `internal/router/policy_acceptance_test.go`, `internal/ingress/server_test.go`, `internal/ingress/capability_test.go`. None is in Phase 14's files, which breaks "existing tests pass unchanged". These tests also cannot import the plugin: Phase 22 forbids kernel tests from importing plugins. | Add a kernel-side test fixture, for example `internal/config/configtest.RegisterImageFixtures(t)`, that registers literal descriptors with `t.Cleanup` restore. List each affected test file in Phase 14 and name it as a compatibility change. Or keep `config.init()` registration until Phase 18. |
| H6 | HIGH | 1 (and 14, 18) | Phase 1's characterization tests cannot stay frozen, because two of their seams move. (a) `media.RegisterWorker` takes `config.ImageWorkerCapability` and also calls `config.RegisterImageWorker` (`internal/media/worker.go:46-58`). Phase 14 removes the `config` import and Phase 18 replaces the seam with `images.worker`, so the fake loses its catalog entry. (b) The tests build the server with `ingress.New`, which stops creating the media manager in Phase 18. Also, `RegisterWorker` refuses the ming and flux3 IDs (`worker.go:52`), and `images_test.go` has no worker fakes to reuse (it has one test and a `ready` func). | Put server construction and fake-worker registration in one helper file, `cmd/harness-router/images_fixture_test.go`, that Phases 14 and 18 may edit. Freeze only the assertion files. The fake needs its own ID and protocol. |
| H7 | HIGH | 22 (and 14) | `TestImportBoundary` scans `_test.go` files. The moved media tests import kernel packages: `native_submission_test.go` imports `internal/ingress`, `internal/config` and `internal/telemetry`; `managed_jobs_test.go`, `flux3_worker_test.go` and `warm_live_test.go` import `internal/config`. Phase 14 moves them "unchanged except import paths", so Phase 22 fails on the tree. Rewriting them (especially the end-to-end `ingress.New` test) is not in Phase 22's files. | Move `native_submission_test.go` to `cmd/harness-router` (the composition root) in Phase 18. Convert the other three to `media`'s own types in Phase 14. List these files explicitly. |
| H8 | HIGH | 23 | The premise is false: `ryanhelms/harness-router` is **public** (`gh repo view` → `PUBLIC`, and `roadmap.md` says so). The public proxy and checksum database will cache `sdk/go/v0.1.0` immediately and permanently. Also, the success check `go list -m …/sdk/go@v0.1.0` resolves with **no tag at all** when run inside the root module with the `replace`: verified, exit 0. So it proves nothing. | Correct the overview: the tag is public and permanent. Before asking for approval, run the check from an empty temporary module outside the repository (`cd $(mktemp -d) && go mod init x && GOFLAGS=-mod=mod go list -m …@v0.1.0`). Make the pre-tag API review explicit, because there is no retraction short of `retract` in v0.1.1. |
| M1 | MEDIUM | 1 | The private-turn probe measures the voter gate, not image privacy. `dynamicWork` sets `localOnly := d.Private`, and `eligibleVoters` drops remote voters (`internal/router/worktype.go`). With a remote-only voter, a private turn never queues an image. That result then sets Phase 5's `prompt.private` grant. | Pin both cases: a local System One voter (job queues?) and a remote-only voter (falls back). Phase 5 reads the local-voter case. |
| M2 | MEDIUM | 8 | The caller audit in Risks is wrong. `decision_policy.go:76` (`m.Capability() == ImageGeneration \|\| …`) would list an Unavailable model as a tier_first decision candidate. `config.go:186` also compares against `ImageGeneration`, not `TextGeneration`. | Audit with `!= TextGeneration` or an explicit `Unavailable` case. Add a test: `decisionSnapshot` in tier_first lists no Unavailable model. |
| M3 | MEDIUM | 8, 14 | The two phases contradict each other. Phase 8 says the catalog is filled "from enabled plugins". Phase 14's Risks says it holds "linked" plugins, and only the admitter or executor is gated. | Pick "linked" (Phase 14) and fix Phase 8's overview and tests. |
| M4 | MEDIUM | 9 | "Outputs keep their keys" is false. `/_router/test-route` replies with the whole `router.Decision` (`internal/ingress/server.go:388`), including `image_size` and `worker_readiness` (`router.go:27,33`). The `test-route` CLI prints it. | Add `Decision.MarshalJSON` that writes both keys from the extension, or list the change in the release note. |
| M5 | MEDIUM | 12 | `stats traces` and the MCP tool `get_traces` (`internal/ingress/observation.go:33`, `internal/mcp/operations.go:45`) return events, so new rows lose top-level `job_id`. This changes a public output. | Have `Event.MarshalJSON` also emit top-level `job_id` from the extension for one minor version, or document the move. |
| M6 | MEDIUM | 17 | Removing the `config.ImageWorker` shim needs edits to `internal/config/worktype.go` and `worktype_store.go`; neither is in Phase 17's files. It also drops `image_worker` (with `square_sizes`) from `WorkModelSummary` (`worktype_store.go:17,92`). That changes the output of `/api/work-types` and `config get`. | Add both files. Keep `image_worker` filled from the generator's `describe`, or record the output change. |
| M7 | MEDIUM | 10, 18 | The gateway's `refuseGateway` 409 (`internal/ingress/native.go:146`, `server.go:433`) is not carried into the generate contract. After Phase 18 removes the kernel image executor, a gateway request with a local image decision takes the text path and fails in egress (`egress/client.go:133`) instead of the 409. Phase 1 does not pin it. | Pin the gateway 409 in Phase 1. Add `gateway: false` (or a refusal text) to `generate.v1` `describe`, and keep the check in `execute`. |
| M8 | MEDIUM | 10 | The startup order is circular. The store backend comes from the `kernel.config.backend` slot, but the loader cannot resolve until it reads `plugins:` through that backend. `kernel.config.backend` is a slot of `config.Backend` values, not brokered, so "the caller checks `len(replies)` and `replies[0].Err`" tests nothing. | State the bootstrap: the backend is selected before `Resolve` from internal contributions only (the design says the local bootstrap file selects it). Rewrite the fail-closed test as "no provider, or `Begin` fails". |
| M9 | MEDIUM | 20 | `jobs` cannot become a dynamic group. The CLI checks `operation.Known` in its own process (`cmd/harness-router/operations.go:171`), which never runs the loader. Ingress rejects unknown groups (`internal/ingress/operations.go:155`), so a disabled plugin gives 400, not the planned 503. | Keep `jobs` statically reserved in `operation`. Route its dispatch through `kernel.operation`, and return 503 when no contribution exists. Add `cmd/harness-router/operations.go` to the files if it changes. |
| M10 | MEDIUM | 17, 18, 21 | Code that moves "verbatim" into `internal/plugins/private/images` (`admit.go`, `run.go`, `panel.go`) uses `config.WorkType`, `router.Decision`, `ir.Request` and `ui` helpers (`method`, `apiError`, `readRoutingJSON`, `sameOrigin`). Phase 22's boundary test then fails, and fixing it is outside Phase 22's files. | State in each phase that plugin code uses only `generatev1`, `imageworkerv1` and `uipanelv1` types, with `cmd` or `internal/kernel/host` adapting. Run the boundary test (or its plugin half) from Phase 17 onward, not only in Phase 22. |
| M11 | MEDIUM | 18, 22, DoD | Nothing proves that a `-tags no_images` binary excludes the plugin. It only has to compile. `cmd/harness-router/config_command.go` imports `media` for `config try` (line 230), and Phase 18's file list omits it. Phase 18 also needs a `no_images` stub file and `main.go` wiring that are not listed. | Add a DoD line: `test -z "$(GOWORK=off go list -mod=readonly -tags no_images -deps ./cmd/harness-router \| grep internal/plugins)"`. Add `config_command.go`, `main.go` and `images_disabled.go` (stub) to Phase 18. |
| M12 | MEDIUM | DoD, all Verify | `go test -run X` exits 0 with "no tests to run" (verified). The DoD lines for `TestImagesDisabled`, `TestImportBoundary`, `Conformance` and Phase 1's `Characterization` therefore pass when the test does not exist. The DoD shell line also passes when `go list` itself fails, because `test -z` sees empty output. | Use `go test -v … \| grep -q -- '--- PASS: TestImagesDisabledKeepsProviderFirst'`, or check `go test -list`. Use `set -o pipefail` and check the exit status of `go list` separately. |
| M13 | MEDIUM | 2 | Abandoned handlers keep running. After `Call` returns on a deadline, the handler goroutine continues, so a generate `run` may still submit an image job that the caller reported as failed. In-process calls also share `req` (Go values), so a late handler can race with the caller. The "deadline + 5 ms" test will be flaky under `-race` on CI. | Document that in-process handlers must not retain `req` after returning, and pass a copy where it is mutable. Make `run` honour `ctx` before `Submit`. Widen the tolerance to about 50 ms, or measure against a fake clock. |
| M14 | MEDIUM | 10, 17, 18 | Dependencies and file lists are incomplete. Phase 10 edits `ingress/native.go` after Phase 9 but lists only `depends_on: [5]`; the wave order hides this, but a depends_on-driven runner would run them in parallel. Phase 17 edits `cmd/harness-router/plugins.go` "not counted". Phase 18 omits `config_command.go`, `main.go` and the stub (see M11). | Add 9 to Phase 10's `depends_on`. List every edited file, counted or not. |
| M15 | MEDIUM | plan | Scope: 23 phases in three tracks is two plans. Kernel plus SDK (2–7, 10, 11, 13, 15, 16) ships on its own and has its own exit criterion (testkit plus example). Images extraction (1, 8, 9, 12, 14, 17–22) depends on it. Codegen is a settled decision, but 1 day is optimistic for a subset validator with `$ref`, golden tests and `-check`. | Split into C1 (SDK and kernel host) and C2 (images extraction). Keep Phase 23 at the end of C2, because the API must be used by images before tagging. Re-estimate Phase 7 at 2–3 days. |
| L1 | LOW | 23 | `go doc ./sdk/go/...` is not valid (`go doc` takes no `...` pattern). Run from the root, it fails with "inconsistent vendoring" because of `vendor/` (verified). | `cd sdk/go && go doc -all ./<pkg>` per package, or a `go/doc` test that checks every exported symbol has a comment. |
| L2 | LOW | 11 | `scripts/release.py` `source_stamp()` (line 49) hashes `adapters assets cmd internal references scripts skills` plus `go.mod`, but not `sdk/`. After Phase 11, an SDK change does not change `buildinfo.Source`. | Add `"sdk"` to the list in Phase 11. |
| L3 | LOW | 3 | The Risks section says the fingerprint trade-off is "recorded in `decisions.md`"; it is not. The claim itself holds: `setupFingerprint` hashes only decision models, mode, timeout, confidence and prompt (`internal/config/setup.go:56-84`). | Add the line to `decisions.md`, and add `decisions.md` to Phase 3's files. |
| L4 | LOW | 15 | The DoD runs `-run Conformance ./sdk/examples/...`, but Phase 15 does not name the test. | Name it `TestConformance` in `plugin_test.go`. |
| L5 | LOW | 14 | The "imports only" list misses test files that import `media`: `internal/ingress/observation_acceptance_test.go`, `internal/ui/job_receipt_test.go`, and Phase 1's files. | List them. |
| L6 | LOW | plan | The Approach says "Phase 3 and everything after it waits" for Plan B 4–6. That contradicts the waves: Phases 4, 6, 7 and 11 do not depend on Plan B. | Say "Phase 3 and the phases that depend on it". |
| L7 | LOW | 13, 16 | "Nothing that returns a router-home path" conflicts with `Dir()` returning `<home>/plugins/<id>` or `<home>/media`. The design says a plugin never receives "a path into the router home" (`design/plugin-architecture.md:92`). | Reword: no path outside the plugin's own directory. Note the deviation from the design. |
| L8 | LOW | DoD | The DoD `go list -deps` line omits `./internal/kernel/...` and does not see test imports. | Add `./internal/kernel/...`. Phase 22's test covers test imports. |
| L9 | LOW | 8 | "Tests reset the catalog explicitly" also wipes fakes that other tests in the same package registered. | Snapshot and restore with `t.Cleanup`. Do not reset globally. |
| L10 | LOW | 7 | `pattern` is compiled with Go RE2. TypeScript and Python (Plan D) use ECMA-262 and `re`, so the same schema can validate differently. | Limit patterns to a shared subset (anchors, classes, quantifiers), and have codegen refuse anything else. |
| L11 | LOW | 9, 12 | Phase 9's `images` extension (size, readiness) and Phase 12's `job_id` share a namespace, so a naive write overwrites. Phase 9 also starts recording `size` and `worker_readiness` in telemetry for non-private turns, which is new data. | Merge into one `images` object. Note the new telemetry fields. |

## Q5: `sdk/go` module layout

Verified on a `git archive` copy with `GOPROXY=off`:
- The `require v0.0.0` plus `replace => ./sdk/go` builds with `-mod=readonly` and adds no `go.sum` lines.
- `./...` from the root skips `sdk/go`, as Phase 11 says.
- The Windows `CGO_ENABLED=0` cross-build passes.
- In `sdk/go`, `go test`, `go vet` and `go mod tidy -diff` work offline. That directory has no `vendor/`.
- CI needs no change, because it calls `make test`.

The `vendor/` problem is not new. Any root command without `-mod=readonly` fails with "inconsistent vendoring" (verified for `go build` and `go doc`). Phase 23's `go doc` (L1) hits this. `go vet -mod=readonly ./...` is clean today, so Phase 22's added vet step should not break `make test`. The release stamp misses `sdk/` (L2).

## Q7: Plan B handoff notes

| Note | Covered by | Status |
|---|---|---|
| Per-plugin client with fixed identity, never `*Broker` | Phase 5 `Broker.For`, Phase 16 `Host.Broker()` | Covered |
| Loader grants internal plugins `prompt.read`, `prompt.private`, `LocalVerified` | Phase 5 | Covered |
| Only the slot owner calls a slot; the kernel cannot call `images.worker` | Phase 18 test (the broker already enforces this, `broker.go` `Owner` check) | Covered |
| `workspace-path` grant name | Phase 2 `workspace.read` | Covered |
| `slots.Declare[broker.Handler]`; SDK owns typed adapters | Phases 10, 13, 16 | Covered, but H1: the Extend fan-out was not considered |
| Replace-slot callers check `len(replies)` and `replies[0].Err` | Phase 10 | Covered only on paper: Plan C has no brokered Replace slot (M8) |
| Panic recovery, pre-emptive deadline, non-blocking `onSpan` | Phase 2 | Covered (see M13) |
| Size limits | Deferred to Plan D with a reason | Deferred explicitly |
| SDK registrar must not expose order | Phases 5 and 13 | Covered |
| No cap on extensions per event | Phase 12 (`MaxExtensions = 16`) | Covered |
| Policy-then-receipt | Plan E, `decisions.md` | Deferred explicitly |

## Checked and accurate

These claims were confirmed against `origin/develop`:
- The broker API and `TestBrokerLatencyBudget` (`broker_bench_test.go:46`).
- The slot registry API (`ErrNotDisableable`, `Resolve(disabled)`, ties).
- `config.RegisterImageWorker` and `init()` (`worktype.go:47-79`).
- `Capability()` falls back to text for unknown protocols (`worktype.go:94-108`).
- The `dynamicWork` image branches, the 1024 default, and `WorkerReadiness`.
- `queueImage` and `NativeResult.JobID`/`JobURL`.
- `newCapabilities` and the `capability.Registry` duplicate check.
- Receipt keys derived from the router token (`ui/server.go:170-176`).
- CSP `script-src 'self'` at `ui/server.go:209`.
- `window.RouterOps` in `jobs.js:913`.
- The `jobs` default of `list` (`cmd/harness-router/operations.go:160`).
- `sessions.privateKey` (`ledger.go:121`).
- `Store.Record` calls `SanitizeExtensions`.
- The `operation.groups` map.

## Disposition (2026-12-09)

Every finding is applied: HIGH 8/8, MEDIUM 15/15, LOW 11/11, none rejected. The plan is split as M15 recommends. Phase numbers below are in the new plans: C1 is `plan-c1-kernel-and-sdk`, C2 is `plan-c2-images-plugin`.

| # | Outcome | Where |
|---|---|---|
| H1 | Applied. `Broker.CallPlugin` delivers to one named contributor; `capability.Registry` selects the generator. Tests: only the selected generator receives the request; `prompt` always and `private` on private turns. | C1-1, C1-7, `decisions.md` |
| H2 | Applied. "Unknown protocol" stays fatal. Reserved first-party IDs and protocols may be Unavailable only if unregistered, local, and with no URL or `key_env`. Tested. | C2-2, `decisions.md` |
| H3 | Applied. Private turns record only kernel-allowlisted identifiers (`images.job_id`); `server.go` is in the files; the comment is updated. | C2-4, `decisions.md` |
| H4 | Applied with an alternative to the suggested fix. Receipts are a kernel service: the kernel mints and verifies them, gives read-only scope for one resource, and refuses mutation. It keeps today's token-derived key for images, so existing links keep working and the token never reaches the plugin. | C2-9, C2-13 |
| H5 | Applied. `configtest.RegisterImageFixtures(t)`, with the five test files listed, lands before `init()` registration is removed (C2-11). | C2-5, C2-11 |
| H6 | Applied. A single editable fixture file (fake ID `test/fake-image`); the assertion files are frozen. | C2-1 |
| H7 | Applied. Three tests are converted to `media` types in C2-6; `native_submission_test.go` moves to `cmd` in C2-10 (allowlisted until then). | C2-6, C2-8, C2-10 |
| H8 | Applied. The phase states the tag is public and permanent, verifies from an empty temporary module, and requires an explicit API review before the ask-first step. | C2-15 |
| M1 | Applied. Both local-voter and remote-only cases are pinned; the grants read the local-voter case. | C2-1, C2-10 |
| M2 | Applied. Explicit `Unavailable` audit; `decision_policy.go` is in the files; `decisionSnapshot` test. | C2-2 |
| M3 | Applied. The catalog holds "linked" plugins everywhere. | C2-2 |
| M4 | Applied. `Decision.MarshalJSON` keeps `image_size` and `worker_readiness`. | C2-3 |
| M5 | Applied. `Event.MarshalJSON` keeps top-level `job_id`. | C2-4 |
| M6 | Applied. A separate shim-removal phase lists both config files and keeps `image_worker` from `describe`. | C2-8 |
| M7 | Applied. The gateway 409 is pinned; `gateway_refusal` is added to `generate.v1` `describe`. | C2-1, C1-5, C1-7, C2-10 |
| M8 | Applied. Bootstrap order is stated; the fail-closed test is "no provider, or `Begin` fails". | C1-7 |
| M9 | Applied. `jobs` stays statically reserved; dispatch goes through the slot; 503 when no contribution exists. | C2-12 |
| M10 | Applied. Plugin code uses SDK types only, with host converters; the plugin half of the boundary test runs from C2-8. | C1-11, C2-7, C2-8, C2-13 |
| M11 | Applied. A DoD line for `-tags no_images` deps; the stub, `config_command.go` and `images.go` are listed. | C2 DoD, C2-11 |
| M12 | Applied. Every Verify and DoD test line greps `--- PASS: <name>`; `go list` output is captured with `&&` so its failure fails the line. | all phases, both DoD blocks |
| M13 | Applied. In-process handler rules are documented, the tolerance is 50 ms, and `run` checks `ctx` before `Submit`. | C1-1, C2-10 |
| M14 | Applied. C2-3 depends on C1-7; every edited file is listed. | C2-3, C2-7, C2-11 |
| M15 | Applied. Split into C1 and C2; the tag is the last C2 phase; codegen is re-estimated at 3 days. | both plans, `roadmap.md` |
| L1 | Applied. A `go/doc` test plus `go doc -all ./<pkg>` run per package from `sdk/go`. | C2-15 |
| L2 | Applied. `"sdk"` added to `source_stamp()`. | C1-8 |
| L3 | Applied. The fingerprint trade-off is recorded in `decisions.md`. | C1-2 |
| L4 | Applied. The test is named `TestConformance`. | C1-10 |
| L5 | Applied. Test files that import `media` are listed. | C2-6 |
| L6 | Applied. Entry wording now names the phases that wait. | C1 and C2 Approach |
| L7 | Applied. "No path outside the plugin's own directory"; the deviation is recorded. | C1-9, C1-11, `decisions.md` |
| L8 | Applied. `./internal/kernel/...` is added to the DoD; the boundary test covers test imports. | C2 DoD, C2-14 |
| L9 | Applied. Snapshot and restore with `t.Cleanup`. | C2-2, C2-5 |
| L10 | Applied. Portable pattern subset; codegen refuses the rest. | C1-3, C1-6 |
| L11 | Applied. One merged `images` object; the new telemetry fields are noted for the release notes. | C2-3, C2-4 |

New since the audit: `develop` now has Plan B Phase 5 (`edaa685`). C1's entry blocker is Plan B Phase 6, which only C1-7 needs.
