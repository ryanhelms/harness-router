# Audit: Plan D (D1–D4) against `docs/plan-d`

Audited 2026-12-09 against `docs/plan-d` at `086c31c` (C1 shipped; C2 through Phase 7, `6db05c0`). The auditor did not write these plans. Plan claims were checked against the code on this branch, the `golang.org/x/sys@v0.31.0` module source, and the C1/C2 handoff notes. Three claims were checked by running them: the vendor-folder quirk, `node --test <dir>`, and `unittest discover` without `__init__.py`.

**Verdict: revise before cooking.** The two-gate private rule (D1 Phase 1), the shadow-after-decision design and the seccomp filter shape are sound. Six high findings would leave a third-party plugin able to escape file confinement, read the user's files, or run unverified code live, or would break phases outright on macOS or current Node. All have fixes that fit inside the plans.

Counts: HIGH 6 · MEDIUM 15 · LOW 18

## Claims that hold

- `golang.org/x/sys v0.31.0` is a direct requirement (`go.mod:10`). It has every symbol the plans name: `SockFilter`, `SockFprog`, `SYS_SECCOMP`, `SECCOMP_RET_ERRNO`, `SECCOMP_RET_KILL_PROCESS`, `SECCOMP_FILTER_FLAG_TSYNC`, `AUDIT_ARCH_X86_64`, `AUDIT_ARCH_AARCH64`, `PR_SET_NO_NEW_PRIVS`, `SYS_IO_URING_SETUP`, `LandlockRulesetAttr` (with `Scoped`), `LandlockPathBeneathAttr`, `SYS_LANDLOCK_*`, `LANDLOCK_CREATE_RULESET_VERSION`, `LANDLOCK_ACCESS_FS_TRUNCATE` and `LANDLOCK_SCOPE_ABSTRACT_UNIX_SOCKET`/`_SIGNAL`. There is no `SeccompData` type: use the fixed offsets (nr 0, arch 4, args 16).
- The filter design is correct: `NO_NEW_PRIVS` before the filter, an arch check that kills, x32 refused, `EPERM` for `socket`, and `ENOSYS` for `io_uring_*`, so libuv falls back to epoll. `socketpair` is a separate system call, and the RPC uses `os/exec` pipes, so denying `socket(2)` does not break the RPC.
- `holds()` gives `private` to any plugin with `prompt.private` and `LocalVerified` (`internal/kernel/broker/labels.go:57-66`). `Contribution` has a `Tier` (`internal/kernel/slots/spec.go:97`), so D1 Phase 1 fits in the listed files. The loader already refuses third-party `LocalVerified` (`internal/kernel/loader/loader.go:342-343`).
- `kernel.decision.voter` exists as an Extend slot with a third-party minimum tier (`internal/kernel/kernelslots/table.go:95`). The host maps four contracts (`internal/kernel/host/host.go:56-58`), so `voter.v1` is the fifth.
- `e52e643` exists, and both characterization files are unchanged since then. `TestCharacterizationPrivateImageLocalVoter` exists (`cmd/harness-router/images_characterization_test.go:130`).

## HIGH

### H1. On macOS, a network plugin can read the user's home directory
- **Plan:** D2 Phase 7.
- **Problem:** The phase says a plugin reads only its `pkg/`, system paths and its interpreter, and "nothing else under the router home or the user's home". The macOS rule it specifies only denies the router home: `(deny file-read* (subpath <router home>))`. Everything else stays readable, including `~/.ssh`, `~/.aws`, `~/.claude`, `~/.codex`, shell rc files that export provider keys, and every source tree. A `network` plugin can then send all of it off the machine. Linux uses an allow list, so the two platforms differ. No test covers reads of the user's home: `TestConfinedScratchOnly` tests writes only.
- **Evidence:** `plans/.../plan-d2-process-host/phase-07-confine-plugin-files.md` (Reads, macOS bullets). The repository already has a stricter precedent: `internal/sessions/confinement.go:45` uses `(deny file-read-data)` and then allows system paths.
- **Fix:** On macOS, deny reads by default (`(deny file-read*)`, as `confinement.go` and `scripts/ming-sandbox.py:47` do). Then allow only system paths, the resolved `pkg/`, the resolved interpreter prefix, the scratch directory and `/dev/null`. Add `TestConfinedCannotReadUserHome` on both platforms: it reads a marker file in a fake `$HOME` that the test sets.

### H2. Plugins can escape file confinement through the user's service managers
- **Plan:** D2 Phase 7, plus the network deny in D2 Phase 6 and D3 Phase 1.
- **Problem:** File confinement protects `rollout.json`, `installed.json`, the verify receipts and the token in `<home>/.env`. An unconfined helper process breaks all of that protection:
  - **macOS:** the profiles keep `(allow default)`, so `process-exec`, `mach-lookup` and `lsopen` stay allowed. A plugin can write `x.command` into its writable scratch directory and run `open -a Terminal x.command`, or use `launchctl submit`. launchd then starts the command outside the sandbox.
  - **Linux:** a `network` plugin gets no seccomp filter (the network deny is added only for local claims). It can create an `AF_UNIX` socket and connect to the session bus at `/run/user/<uid>/bus`. Landlock does not govern `connect()` to path sockets. Over the bus, `org.freedesktop.systemd1.Manager.StartTransientUnit` (what `systemd-run --user` uses) starts an unconfined process. The bus also exposes the Secret Service keyring.

  Either path defeats the D2 success criterion "a plugin process cannot write `rollout.json` … or read the router home". It does so for every plugin, whatever locality it claims.
- **Evidence:** `phase-07-confine-plugin-files.md` (rules list; "network deny is added only for a local claim"). The base profile is `(allow default)` in `internal/sessions/confinement.go:45` and `scripts/ming-sandbox.py:46`.
- **Fix:**
  - **macOS:** append kernel-owned rules after the plugin's rules and before the network rule: `(deny process-exec)` with an allowance for the resolved target and interpreter only, `(deny lsopen)`, `(deny appleevent-send)`, and `(deny mach-lookup)` with a short allow list. Test a minimal Node and Python start to find the allow list.
  - **Linux:** install a seccomp filter on every third-party process. It denies `socket()` when `args[0] == AF_UNIX`, keeps `AF_INET`/`AF_INET6` for `network` plugins, and still denies everything for local claims. Where the Landlock ABI is 6 or later, set `Scoped = LANDLOCK_SCOPE_ABSTRACT_UNIX_SOCKET | LANDLOCK_SCOPE_SIGNAL`.
  - **Tests:** add `TestConfinedCannotSpawnOutside` (macOS: `open` or `launchctl submit` fails and the marker file is not created) and `TestConfinedNoSessionBus` (Linux: `socket(AF_UNIX)` fails for a network plugin).

### H3. On macOS, `LocalVerified` proves only that sockets are denied, yet images' private turns depend on it
- **Plan:** D3 Phases 1 and 5; decision "Locality only from a probe".
- **Problem:** The probe tries TCP, UDP and a Unix socket. Images' worker profiles start with `(allow default)` and deny only `network-inbound`/`network-outbound`, so mach services stay reachable. A worker could pass a URL to LaunchServices or hand a request to `nsurlsessiond`, and the data would leave through a process outside the sandbox. D3 Phase 5 replaces "trusted by assertion" with this probe for the only path that carries private prompts: the in-process images plugin, then its workers. So "verified" claims more than the probe checks.
- **Evidence:** `scripts/ming-sandbox.py:46`; `phase-01-add-sandbox-verification.md` (probe cases); `decisions.md` "Images verified, not asserted".
- **Fix:** On macOS, append `(deny lsopen)`, `(deny appleevent-send)` and a `mach-lookup` deny list to every verified profile, including the images profiles. At minimum, deny the network-capable services (`com.apple.nsurlsessiond`, `com.apple.coreservices.launchservicesd`). Keep the Metal services the MLX workers need. Add a probe case that tries `lsopen` on a URL that points at a kernel listener. If that is not workable, record in `decisions.md` that macOS `LocalVerified` means "no direct sockets", and get the user's sign-off before D3 Phase 5.

### H4. The shim binary lives under the router home, which the profiles it runs under deny
- **Plan:** D2 Phases 6–7, D3 Phases 1 and 4.
- **Problem:**
  1. The released binary is installed at `$HOME/.harness-router/bin/<target>/<sha>/harness-router`.
  2. On darwin, D2 Phase 6 runs `sandbox-exec -p <profile>` around the shim (the router binary), so the profile already applies when the shim is executed.
  3. D2 Phase 7 denies reads of the router home, and images' profiles deny all reads except the Python trees.
  4. So on a real install, `sandbox-exec` cannot exec the shim. Every third-party plugin fails to start, and after D3 Phase 4 every images worker fails too.
  5. On Linux, the D3 probe is the router binary, executed after Landlock is applied. The probe therefore needs read and execute rights on that binary, which the allow list does not give.

  Tests will not catch this: `go test` binaries live in the Go build cache, not under the router home.
- **Evidence:** `scripts/ensure-binary.sh:6,27`; `scripts/ming-sandbox.py:46-47`; `phase-06-add-sandbox-launcher.md` (darwin bullet).
- **Fix:**
  - **darwin:** reverse the order to shim → `/usr/bin/sandbox-exec -p … target`. The shim sets limits and checks descriptors outside the profile, so no profile has to allow it.
  - **Probe:** every composed profile allows the exact resolved router path as a `literal` (macOS) or a Landlock execute and read rule (Linux). The probe and the target then share the same profile bytes.
  - **Test:** copy the test binary under the test's router home and launch from there.

### H5. A reinstalled or upgraded plugin keeps its `live` status without a new verify
- **Plan:** D1 Phase 8, D2 Phases 9–10.
- **Problem:** `plugin promote` checks the verify receipt once. The daemon then reads `rollout.json` at start and on `reload`, and the plans never say it compares the rollout entry's identity with the installed pin. Nor do they say that installing over an existing ID resets rollout. `plugin remove` deletes the rollout entry, but an in-place install or upgrade path is not specified. A new pin can therefore run live, unverified, in a promoted workspace. That bypasses shadow mode.
- **Evidence:** `phase-08-add-staged-rollout.md` (the entry stores identity; "daemon reads the file at start and on `reload`"); `phase-09-add-plugin-install-and-grants.md` (the install record says `mode shadow`, but `rollout.json` is a separate file).
- **Fix:** In `rollout.LiveIn`, treat an entry as live only if its identity, including the pin, equals the installed record and a passing receipt exists for that pin. Otherwise use shadow. Install refuses an existing ID unless `--upgrade` is given, and an upgrade sets the rollout entry back to shadow. Add `TestUpgradeReturnsToShadow` in D2 Phase 10.

### H6. `node --test <directory>` fails on Node 21 and later
- **Plan:** D4 Phases 4, 5 and 9, and the D4 Test Seams.
- **Problem:** Node 21 and later read `node --test` arguments as files or glob patterns, so a bare directory is loaded as a module. Run on Node 24, the planned command printed `Cannot find module '…/test'` and exited 1. `ubuntu-latest` now ships Node 22 or later. Every TypeScript Verify, `make test-sdks` and the CI step fail.
- **Evidence:** a scratch run of `node --test --test-reporter=tap test/`, which exited 1. The same run with `test/*.test.js` printed `ok 1 - testServeInitialize`.
- **Fix:** Use `node --test --test-reporter=tap sdk/typescript/test/*.test.js`, which the shell expands and Node 20, 22 and 24 all accept. Keep the `^ok .* - <name>` greps: the run above confirms that output format.

## MEDIUM

### M1. The vendor folder breaks `go` commands that do not pass `-mod=readonly`
- **Plan:** D2 Phases 3, 8 and 10; D3 Phases 2 and 6; D4 Phase 2.
- **Problem:** `vendor/` holds the wrapper pins but no `modules.txt`. With no `-mod` flag, Go defaults to vendor mode and fails: `GOWORK=off go list ./internal/kernel/loader` printed "inconsistent vendoring". Each `TestMain` that runs `go build` on the example voter fails unless it passes the flag. So does the new macOS CI job if it calls `go test` directly. `-mod` given to `go test` does not reach a child `go build`.
- **Evidence:** the empirical run above; `Makefile:13-14` passes `-mod=readonly` explicitly.
- **Fix:** State in each of these phases that `TestMain` runs `go build -mod=readonly` with `GOWORK=off` and `CGO_ENABLED=0`, and that the macOS CI job runs `GOWORK=off go test -mod=readonly …` or a Make target.

### M2. `MaybeRunShim` reaches `main` only in D3 Phase 1, but D2 already launches through the shim
- **Plan:** D2 Phases 6, 7, 9 and 10; D3 Phase 1.
- **Problem:** D2 Phase 6 says the shim must run first in `main` and `TestMain`, but `cmd/harness-router/main.go` is first edited in D3 Phase 1. D2 Phases 7, 9 and 10 launch every plugin through the shim, so the real binary and the `cmd` tests (`TestInstalled*`) re-exec into a `main` that does not handle `__sandbox-exec`. No `TestMain` in `process` or `cmd` is listed.
- **Fix:** In D2 Phase 6, add `main.go` and a `TestMain` calling `sandbox.MaybeRunShim()` to each package that launches: `sandbox`, `process`, `cmd/harness-router` and later `conformance`. D3 Phase 1 then adds only `__sandbox-probe`.

### M3. D2 Phase 1's Verify runs `make` in the wrong directory
- **Plan:** D2 Phase 1.
- **Problem:** `cd …/sdk/go && … && cd .. && make test` ends in `sdk/`, which has no Makefile.
- **Fix:** Use `cd ../..`, or run from the root as D2 Phase 2 does: `out=$(cd sdk/go && …) && … && make test`.

### M4. `unittest discover -s tests -t .` needs `tests/__init__.py`
- **Plan:** D4 Phases 7–9.
- **Problem:** Without the file, Python 3.11 and 3.15 both fail with "Start directory is not importable" (tested). D4 Phase 7 does not list the file.
- **Fix:** Add `sdk/python/tests/__init__.py` to D4 Phase 7. The phase then has six files: split off `pyproject.toml` or accept six.

### M5. The `sandboxtest` hook is a way to get a passing `Verification` without a probe
- **Plan:** D3 Phases 2–3.
- **Problem:** `Verification` has unexported fields, and "only `Verify` makes a passing one". But `sandboxtest` is a separate package, so `sandbox` must export a constructor for it. Production code can call that constructor. The boundary test checks only who imports `sandboxtest`. The loader also cannot tell whether a `Verification` belongs to the entry it is attached to.
- **Fix:** Make the export return an error unless `testing.Testing()`. Add a source test, like D2 Phase 11's, that only `sandboxtest` names it. Bind the `Verification` to the plugin ID, and have the loader refuse a mismatch.

### M6. Killing a plugin at every deadline quarantines slow live voters quickly
- **Plan:** D2 Phases 3–4.
- **Problem:** A live voter's deadline is its share of about 1.5 s. A slow answer kills the process, the next live call restarts it lazily on the hot path, and that start-up eats the next deadline. With 4 calls in flight, one hang fails 4 calls, which can count as 4 failures. Oversized requests that the host refuses before writing may also count. Quarantine can come within one turn.
- **Fix:**
  - Count one failure per process incarnation.
  - On a deadline, abandon the call first. Kill only if the process stays unresponsive past a grace period, such as a second deadline.
  - Restart a live voter in the background, not on the turn.
  - Do not count refusals the host makes before writing.
  - Add a test for each case.

### M7. Quarantine is written into `installed.json` before that file exists, by two writers
- **Plan:** D2 Phases 4, 9 and 10.
- **Problem:**
  - D2 Phase 4 keeps quarantine "in the install record", but D2 Phase 9 creates `installed.json`, and Phase 4 does not depend on Phase 9.
  - The daemon (quarantine) and the CLI (`grant`, `revoke-grant`) both rewrite the file, so one write can lose the other.
  - `plugin enable` clears quarantine on disk, but a running daemon keeps its in-memory state, and `reload` re-reads only `rollout.json`.
  - The name `enable` also reads like the opposite of `plugins.disabled`.
- **Fix:** Keep quarantine in a daemon-owned `<home>/plugins/quarantine.json`, or lock the records with an exclusive `flock` and a temp-file-and-rename write. Move persistence to D2 Phase 10. Either let `reload` re-read quarantine, or say that clearing it needs a restart. Rename the command to `plugin unquarantine`.

### M8. Install does not reserve the IDs of linked plugins
- **Plan:** D2 Phase 9.
- **Problem:** `PluginID` reserves only `kernel` (`sdk/schema/v0.1/common.schema.json:11-15`). Say `plugins.disabled: [images]` is set and a third-party plugin named `images` is installed. It then owns the `images` extension namespace, which is on the private allowlist (`images.job_id`), and `<home>/plugins/images/` (`internal/kernel/host/host.go:113`). The loader catches duplicate IDs only when both plugins load.
- **Fix:** `plugin install` refuses the ID of every linked entry (`images`, `text`, `image`) and a reserved list. Test it.

### M9. The example's `plugin.json` arrives in D3 Phase 6, but D2 uses it earlier
- **Plan:** D2 Phases 8 and 10, D3 Phase 6.
- **Problem:** `TestValidateExample` (D2 Phase 8) and `TestInstalledVoterLoadsInShadow` (D2 Phase 10) need `sdk/examples/go/keyword-voter/plugin.json`. D3 Phase 6 creates it.
- **Fix:** Create `plugin.json` and `eval/rules.jsonl` in D2 Phase 8. The test builds the binary into a temp copy of the package.

### M10. The TypeScript and Python examples read the SDK from outside their own directory
- **Plan:** D4 Phases 5 and 8, D2 Phase 7.
- **Problem:** The examples import the SDK from `sdk/typescript/src` or `sdk/python/src`. Under confinement, a plugin may read only its own package, so the conformance runs and the "run once through `sandbox.Command`" step fail. The runner also starts the command with the package as its working directory, so the relative paths in the Verify commands may not resolve.
- **Fix:** Before the run, copy the SDK into a temp package beside the example, as an installed plugin would vendor it. The runner resolves argv paths before it changes directory. Do not widen confinement for conformance mode.

### M11. D1 Phase 9 changes the public signature of `testkit.Holds`
- **Plan:** D1 Phase 9; open decision "SDK versioning".
- **Problem:** `Holds(grants, loc, l)` gains a tier parameter (`sdk/go/testkit/host.go:68`). That breaks callers, which contradicts the default "additive within 0.1.x". If C2 Phase 15 tags `v0.1.0` first, this breaks a tagged API.
- **Fix:** Keep `Holds` and add `HoldsTier` or `labels.Holds`. Otherwise, make D1 Phase 9 a blocker for C2 Phase 15.

### M12. A plugin's own evaluation sets are enough to get promoted
- **Plan:** D1 Phases 7–8.
- **Problem:** `--fixture` is optional, and `promote` accepts any passing receipt. A plugin that ships sets it is tuned to pass will verify every time.
- **Fix:** Promotion requires a receipt that also covers cases the plugin did not write: the router's calibration tasks (`internal/router/eval.go` `calibrationRule`) or a user fixture. The receipt records which. Add a test: a receipt from the plugin's own sets alone does not allow promotion.

### M13. The boundary test that replaces images' trust-by-assertion is easy to bypass
- **Plan:** D3 Phase 3; decision "Images verified, not asserted".
- **Problem:** The test bans named calls, not capabilities. `(&exec.Cmd{Path: …}).Start()`, `syscall.RawSyscall` and `x/sys/unix` all pass it. In D3 Phase 5, this test is the only control on in-process code that holds private prompts.
- **Fix:** Ban the imports instead: `os/exec`, `net`, `net/http`, `syscall` and `golang.org/x/sys/...` under `internal/plugins/private/`. Have the injected launcher return a small interface (`Start`, `Wait`, `StdinPipe`, `StdoutPipe`, `Kill`), so media no longer needs `os/exec`.

### M14. The Linux filter does not deny `ptrace`, `process_vm_*` or `pidfd_getfd`
- **Plan:** D2 Phase 6, D3.
- **Problem:** A local-verified process can use `pidfd_getfd` to take a connected socket from another process of the same user. It can also `ptrace`, or write into that process's memory with `process_vm_writev`. These work wherever Yama allows; Debian has no Yama by default. Landlock blocks them for third-party plugins, but the locality claim is supposed to stand on the filter alone, and D3 Phase 1's probe does not try them.
- **Fix:** Return `EPERM` for `ptrace`, `process_vm_readv`, `process_vm_writev`, `pidfd_getfd` and `kcmp`. Add one probe case: `pidfd_getfd` on a socket held by a kernel helper process.

### M15. Phase file lists miss files the phase must touch

| Phase | Missing |
|---|---|
| D1-6 | Wiring the sink to `telemetry.RecordShadow` (`cmd/harness-router/plugins.go` or the server); queue drops kept in router memory |
| D1-7 | A `loader.Entry` (or host `Env`) field for the evaluation-set `fs.FS` |
| D1-8 | The `reload` path that re-reads `rollout.json`; `main.go` for `doctor` |
| D2-7 | `sandbox_linux.go`/`sandbox_darwin.go` (the shim applies confinement); process tests; the `TestMain` files (see M2) |
| D2-11 | `internal/kernel/process/host.go` and `processtest/processtest.go` must set the new `Origin`. `Entry` has no `Origin` field today (`loader.go:38-55`). That makes 7 files. |
| D3-4 | `internal/plugins/private/images/plugin.go` (C2 Phase 10), to take the launcher |
| D3-5 | The ingress mapping from broker `ErrLabelDenied` to `403 privacy_blocked`, which `TestImagesPrivateNeedsVerifiedWorker` expects |
| D4-7 | `sdk/python/tests/__init__.py` (M4) |

- **Fix:** Add the files, and split any phase that then exceeds 5.

## LOW

| # | Plan/phase | Problem | Evidence | Fix |
|---|---|---|---|---|
| L1 | D1-9 | The broker's private gate becomes data in `labels.json`, shared with the testkits; one bad edit opens it | `labels.go:57-66` | Keep a hard-coded "third-party never `private`" check in the broker as well as the table lookup; benchmark the lookup |
| L2 | D1-6 | `shadow_votes` has no workspace key, but `stats` is workspace-scoped | `internal/telemetry/store.go:30-41` (`cwd_key`); `internal/mcp/operations.go:45` | Add `cwd_key`; scope `stats shadow` like `traces` |
| L3 | D1-8 | "Listed workspace" is undefined: exact path, repository root or subtree | `phase-08` Overview | Say whether `LiveIn` matches the repository root key or `config.Within`, and test subdirectories |
| L4 | D2-3, D2-11 | A process plugin's call to `slot.call` supplies its own labels; inheritance from the in-flight call is lost across the pipe | `sdk/schema/v0.1/openrpc.json:26-37`; C1P4 handoff note | Refuse slot declarations from process plugins in D, or bind host-side labels to the in-flight call |
| L5 | D2-5 | No release checklist exists in `references/`; the file is not listed | `references/` listing | Name the file to create, or add the check to `release.yml` |
| L6 | D2-5, D2-10 | `TestInstalledRevokedPinRefused` in `cmd` cannot set D2-5's unexported list | `phase-05` Steps | Export a test hook guarded by `testing.Testing()`, or take the list as a `Load` option |
| L7 | D2-9 | Directories at 0500 and files at 0400 make `remove` and upgrade fail to unlink | `phase-09` step 2 | `remove` adds `u+w` before deleting; test it |
| L8 | D2-8, D2-7 | The interpreter search path excludes home-directory installs, yet D2-7 plans for nvm/pyenv prefixes | `phase-08` `command` bullet | Pick one: allow a user-configured interpreter path, or drop the nvm note |
| L9 | D2-6 | `Profile + "(deny network*)"` with no newline: a trailing `;` comment in an editable `.sb` swallows the deny (the probe would catch it) | `phase-06` darwin bullet | Join with `"\n"`; test with a profile that ends in a comment |
| L10 | D2-6/7 | A confined plugin can signal the router or `kill(-1)` the user's processes | none in plans | Landlock `SCOPE_SIGNAL` (ABI 6 or later); macOS `(deny signal (target others))` |
| L11 | D2-6 | `RLIMIT_AS` has no value. Node reserves large virtual ranges (V8 cage, wasm guards). Setting limits before Landlock can break the race-instrumented shim. | `phase-06` Limits | Set limits last, just before `Exec`; give the default `AS` size and test Node under it |
| L12 | D2-6 | The darwin bullet always appends the deny, but D2-7 adds it only for local claims | `phase-06` vs `phase-07` | Add `Spec.DenyNetwork` and say so in both phases |
| L13 | D2-8, D3-1, D3-2 | Frontmatter `depends_on` disagrees with the tables: D2-8 says `[]` against "D1-7", while the waves say it can run beside D1; D3-2 names "D2 Phase 3" against "D2-7" | the frontmatter of each file | Align them; D2-8 waits for D1-7 |
| L14 | D2-6/7, D3-2, D3-6 | There is no macOS CI until D3-2, and that job runs only `sandbox` and `process`, while D2-7 and D3-6 require macOS passes | `.github/workflows/ci.yml:12` | Add the macOS job in D2-6; include `./cmd/harness-router -run 'ThirdPartyVoterExit\|Confine'` |
| L15 | D3-5 | Images verification is per profile, but each worker has its own `.sb`, and a worker installed after start stays unverified until restart | `media/worker.go:105,135` | Verify each installed worker profile lazily on first use, and cache by digest |
| L16 | D4-7, D4-4 | "Python 3.10 and 3.12" and "Node 20 and 22" are success criteria, but CI runs one version of each | `ci.yml:18` | Narrow the criteria to the CI versions, or ask first for a matrix with `actions/setup-node` |
| L17 | D4-11, D4-10 | npm trusted publishing needs npm 11.5 or later; Node 20 and 22 ship npm 10, so `npm i -g npm` is a new tool to approve. D4-10 also never says to update the root `require …/sdk/go v0.0.0` to the tag. | `go.mod:9,27` | List the npm upgrade under the ask-first dependencies; add the require pin to D4-10's ask-first step |
| L18 | D1-7 | Verify receipts sit in `<home>/plugins/<id>/`, which is a linked SDK plugin's own writable `Dir()` | `internal/kernel/host/host.go:113` | Store receipts at `<home>/plugins/receipts/<id>.json`, beside the other trust records |

## Summary

HIGH 6 · MEDIUM 15 · LOW 18 (39 findings).

Top 5:
1. **H2:** File confinement escapes through launchd and LaunchServices on macOS and through the D-Bus session bus (systemd `--user`) on Linux. Any plugin can then rewrite trust records and read the token.
2. **H1:** On macOS, a network plugin can read the whole user home: SSH keys, cloud and harness credentials, and source code.
3. **H4:** The shim and probe binary live under the router home, which the profiles deny. Third-party plugins and, after D3 Phase 4, images workers fail to start on real installs.
4. **H5:** An upgraded plugin inherits `live` without a new verify, which bypasses shadow mode.
5. **H3:** On macOS, `LocalVerified` checks sockets only. Images' private prompts would rest on a profile that still allows mach-based exfiltration.
