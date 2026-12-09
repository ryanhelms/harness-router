# Decisions for the Harness Router plugin architecture
_Captured during plan on 2026-12-08_

## Non-goals (intentionally excluded)
- **Shared team gateway** - reason: the router stays on loopback; a gateway changes the trust model and needs its own design.
- **Plugins between the prompt hook and the kernel** - reason: `native-hook.sh` → pinned binary is a security boundary.
- **Third-party Go code in the router process** - reason: no isolation; the Go `plugin` package also cannot build with `CGO_ENABLED=0` or on Windows.
- **WASM plugins** - reason: deferred until pure-function plugins (matchers, detectors) need them; not in plans A–D.
- **Dashboard plugin panels from other origins or iframes** - reason: the current CSP stays.

## Trade-offs
- **Schema-first SDK** - chose JSON Schema as source of truth over generating it from Go types, so Go is not privileged.
- **SDK inside the router repository** - chose `sdk/` in `ryanhelms/harness-router` over a separate repository, so contract and kernel changes land atomically.
- **SDK data types move to Plan C** - the design lists them in phase 1; they need the `sdk/` module, which Plan C creates. Plan B adds only kernel-side `Extensions` fields and the capability registry.
- **Setup write order stays receipt-then-policy in Plan B** - the design proposes policy-then-receipt for remote stores; with only the file backend that would add a new lockout mode, so it moves to Plan E.
- **Built-ins register as slots in Plan C** - the design lists this in phase 3; it moves to Plan C to keep Plan B at seven phases.

## Constraints accepted
- **Existing installs pin `ryanhelms/marketplace` releases `harness-router-0.1.x`** - those releases and assets stay.
- **Build settings** - `CGO_ENABLED=0`, `GOWORK=off`, `-mod=readonly`, six cross-compiled targets.
- **No behaviour change in refactor phases** - the existing race and acceptance tests define "unchanged".
- **Hot-path budget** - decisions have about 1.5 s; the broker must stay under 1 ms per in-process call.

## Agent boundaries
- **Always:** add tests; refactor inside files a phase names; run `make test` before declaring a phase done.
- **Ask first:** creating or changing visibility of a GitHub repository; pushing branches or tags; publishing releases or packages; changing `vendor/checksums.json`, `.mcp.json` or `vendor/release-url.txt`; editing the marketplace's `plugins/harness-router` directory; new Go dependencies.
- **Never:** delete or move existing `harness-router-0.1.x` releases or tags; commit secrets; merge pull requests; weaken a privacy or fail-closed check to make a test pass.
