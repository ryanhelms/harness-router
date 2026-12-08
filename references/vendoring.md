# Vendoring Harness Router

## Self-contained plugin

From the repository root run `make dist` using Go 1.23+ and Python 3.9+. The release script builds stripped CGO-free binaries for both architectures on macOS, Linux and Windows. Every target is pinned by SHA-256 in `vendor/checksums.json`. The extracted `dist/harness-router-bundle.tar.gz` contains all runtime files and six executables. Run its bootstrap to select the native executable and cache it at `~/.harness-router/bin/<target>/<digest>/`. To compile your source checkout directly, run `make build` and use `bin/harness-router`.

## Thin release wrapper

The marketplace plugin and the thin archive both use the versioned GitHub release in `vendor/release-url.txt`. For this private repository, sign in with GitHub CLI using an account with read access. The bootstrap downloads one executable and verifies its SHA-256 before caching it. It runs the executable's version command to verify it can start on the host and rechecks the digest before each reuse. Installation requires no Go toolchain.

To publish a new version:

1. Update `vendor/release-url.txt` to the new release tag and run `make dist`. Commit the URL, generated checksums and generated `.mcp.json` together. The MCP manifest embeds the platform pins and the stdio launcher from `scripts/mcp-launch.cjs` so that both harnesses can launch in the project directory.
2. Tag that commit and upload the six named binaries and `checksums.json` from `dist/release/`, plus both plugin archives from `dist/`, to the tagged release.
3. For a third-party marketplace, extract `dist/harness-router-thin.tar.gz` into the plugin directory and point the catalog at it. To use your own HTTPS mirror, supply `BASE_URL` when running `make thin` or set `HARNESS_ROUTER_RELEASE_BASE_URL` during installation. Every mirror must serve the bytes pinned in the wrapper.

## Pinned source submodule

Keep the wrapper's manifests, skill and scripts. Replace `vendor/release-url.txt` with a git submodule at `vendor/source`, initialized to an exact commit, and record the full commit ID using `git -C vendor/source rev-parse HEAD > vendor/source.commit`. The bootstrap checks the pin, archives the committed snapshot, and builds from that snapshot. Both this repository and the older marketplace layout, with the router in `plugins/harness-router`, are supported. Installers using this mode need Git, Go 1.23+ and an initialized submodule.

Source builds run with `GOWORK=off` and `-mod=readonly`. Here `vendor/` contains release metadata for the plugin; Go dependencies are pinned in `go.mod` and `go.sum`. `make test` and `make bench` apply the correct module settings to a standalone checkout.
