---
name: harness-router
description: Set up, calibrate, or troubleshoot the local harness-router LLM gateway and connect a coding CLI or IDE to it.
---

## Locate the gateway

Use an installed `harness-router` from PATH or find the binary bootstrap relative to this SKILL.md. A standalone skill created by `install-skill` has its own `scripts/`, `references/` and pinned native executable in this directory. For a marketplace plugin, these resources are at the plugin root two levels above the skill directory. On macOS or Linux, run `router="$(./scripts/ensure-binary.sh)"` from the directory containing `scripts/`. On Windows, use `$router = & .\scripts\ensure-binary.ps1`. Run the remaining commands through that absolute path. The bootstrap verifies prebuilt binaries and keeps the executable in the user's router state directory.

Run `detect`. Identify the calling harness, its wire protocol and the user's preferred scope. A launch-scoped `run` is sufficient for a first connection. Keep the router token and provider keys out of conversation, logs and committed files.

## Select and calibrate the decision model

Use `init` to create the state directory and run the golden evaluation suite. If a fresh installation has no suitable model, inventory the local inference server first. Ollama's `/api/tags` lists downloaded models. `ollama pull qwen2.5:1.5b` supplies a small classifier when the user chose local inference. For installations with a separate local engine behind a forwarding proxy, select the direct engine port. Verify its actual routing before marking it `local: true`. An embedding-only model cannot classify turns.

Set `decision_models` in `config.yaml` to the selected key(s) in `models`. A `chat` endpoint works with compatible local runtimes and remote providers. Use `key_env` to name a provider's credential variable. Keep `private` tier entries on verified local engines. Use the decision-model reference for protocol selection, environment files and calibration trade-offs.

Start or reuse the daemon with `start`. Run `eval-router` and inspect its schema validity, tier accuracy, latency percentiles and private egress. Use `test-route "<representative request>"` for a decision trace without an upstream inference call.

If evaluation fails, resolve the failure and rerun the same suite:

- **Connectivity or invalid JSON.** Check the chosen model ID, endpoint protocol, credential variable and structured output support. Select a model that can consistently return the required object.
- **Latency.** Warm the model and configure supported keep-alive. Compare a smaller model at the same deadline. Use a remote fallback only when remote inference is enabled.
- **Accuracy.** Inspect failed cases with `test-route`. Refine `decision_prompt` or `min_confidence` against the routing tiers and rerun the full suite. Keep the evaluation cases and acceptance thresholds fixed.
- **Private egress.** Verify private paths and remove forwarding or cloud endpoints from private chains. Recheck the synthetic private cases before attaching a harness.

Apply changes with `reload` for a running daemon. Repeat calibration until the full scorecard passes. Report the failing case and unavailable dependency if every suitable candidate has been exhausted.

## Connect the harness

To configure model selection by work type, open **Routing rules** in the authenticated dashboard. Choose the model order for each tier. Add rules for a harness, workspace subtree or prompt phrases, order them by priority, and preview representative prompts before saving. A preview that requires automatic classification leaves the classified tier unresolved. Saving applies the rules immediately to new decisions.

For a supported harness, use `attach <name>` and `run <name> -- [args...]`. For an unrecognized CLI or IDE, run `print-env <protocol> --harness <slug> --cwd <path>` and map the returned base URL, auth and model selection to the harness. The context prefix carries the workspace through clients with limited header support. A reusable adapter starts from an existing YAML manifest with the same protocol and config strategy.

Run `doctor` and use `ui` to open the authenticated dashboard. Display the daemon's URL from `status`, keeping the one-time UI ticket private. Select the workspace and confirm a real request appears with its expected tier and backend. `detach <name>` removes the attachment. When the user wants auto-start or a clean port-80 URL, follow the OS service reference and check `service status` afterward.

The plugin includes `scripts/probe.sh`, `scripts/connectivity.sh` and `scripts/calibrate.sh` for these checks. See `references/decision-models.md`, `references/port-80.md` and `references/vendoring.md` beside the resource scripts directory.
