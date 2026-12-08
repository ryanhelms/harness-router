# Harness Router

The plugin exposes an authenticated loopback inference gateway. The setup recipe is in [the harness-router skill](skills/harness-router/SKILL.md).

## Add a harness

1. Bootstrap the matching binary with `scripts/ensure-binary.sh` or `scripts/ensure-binary.ps1`. Both print its absolute path.
2. Run `setup` to verify local Ollama Tev1 or remote SubQ Snap for provider-first decisions. Configure a separate local generation model to answer offloaded prompts. Run `detect` to see which harnesses are available. A supported `run <name> -- [args...]` launch installs its native prompt interception.
3. For a new CLI or IDE, connect its pre-submit event to the [native turn interface](references/native-turn.md). Continue the caller's original turn on `provider`. Consume the submission and show the result on `local` or `block`. Exercise all three outcomes and missing setup in an isolated profile.
4. For an explicitly tier-first gateway integration, run `print-env <protocol> --harness <slug> --cwd <directory>` and map the result to the client's base URL, auth and model settings. Verify streaming, tool continuations, attach and detach in an isolated profile.
5. Run `ui` from that working directory to inspect its decisions. Native launches should continue to use their original provider.

For development, `make test` runs race tests and `make bench` runs benchmarks. `make dist` cross-compiles the six releases and packages the self-contained plugin.
