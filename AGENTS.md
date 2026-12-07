# Harness Router

The plugin exposes an authenticated loopback inference gateway. The setup recipe is in [the harness-router skill](skills/harness-router/SKILL.md).

## Add a harness

1. Bootstrap the matching binary with `scripts/ensure-binary.sh` or `scripts/ensure-binary.ps1`. Both print its absolute path.
2. Run the binary's `detect` command and inspect the manifests in `adapters/`. Prefer `run <name> -- [args...]` for a launch-scoped endpoint.
3. For a new CLI or IDE, determine its wire protocol and base-URL, auth, and model-selection settings. Run `print-env <protocol> --harness <slug> --cwd <directory>` and map its output to those settings. Keep the generated token inside the process environment.
4. To make the mapping reusable, start from the closest adapter YAML. Verify attach, a request with a tool continuation, doctor, and detach against a temporary harness config before using a live profile.
5. Open `ui` and select the working directory to inspect the decision. Native launches should continue to use their original provider.

For development, `make test` runs race tests and `make bench` runs benchmarks. `make dist` cross-compiles the six releases and packages the self-contained plugin.
