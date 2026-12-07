# Harness Router

A single-process, loopback LLM gateway for coding harnesses. It accepts Anthropic Messages, OpenAI Responses, Chat Completions and native Gemini requests. Routing rules handle explicit tiers, tools and private workspaces. Eligible human turns can use a local or remote decision model.

From this directory on macOS or Linux:

```sh
router="$(./scripts/ensure-binary.sh)"
"$router" init
"$router" start
"$router" detect
"$router" test-route "Compare two approaches to database locking."
"$router" ui
```

The marketplace installation and thin archive download the native binary from the pinned GitHub release. Sign in to GitHub CLI with an account that can read `ryanhelms/marketplace`. The bundled archive also works offline.

On Windows, resolve the executable with `$router = & .\scripts\ensure-binary.ps1` and invoke it with `& $router`. State lives under `~/.harness-router`; `HARNESS_ROUTER_HOME` selects a different state directory.

Install the Claude Code plugin as `harness-router@ryanhelms`, load this directory with `claude --plugin-dir`, or install it as a local Pi package with `pi install /absolute/path/to/harness-router`. Codex can load the marketplace plugin and its portable skill. Agents supporting the Agent Skills format can use `skills/harness-router/SKILL.md` or run `install-skill`.

Read the [setup skill](skills/harness-router/SKILL.md) for calibration and attachment. Build a bundled or thin release using the [vendoring guide](references/vendoring.md). For performance measurements, use `python3 scripts/measure-process.py /absolute/path/to/harness-router` on a macOS or Linux host. On Linux, add `--cold-executable` to evict the executable pages before each start and verify their initial residency with `mincore`.

## Choose models for different work

Open the dashboard with `harness-router ui` and select **Routing rules**. Each tier has an ordered list of configured models. The gateway checks capabilities before choosing a model and uses compatible fallbacks if an upstream fails before streaming.

Add a named rule to route a new human turn by harness, workspace subtree, phrases in the latest prompt, or a combination. All populated conditions must match. Phrases are case-insensitive and any one phrase is sufficient. Put more specific rules first. For example, a rule named **Code review** could match the phrases `review this change` and `review this pull request` and target the `reasoning` tier.

Preview a sample prompt against the draft, then save to apply the rules to the running gateway and persist them in `~/.harness-router/config.yaml`. Preview runs locally without invoking a model. Private requests, explicit overrides, context limits, capability checks and tool continuations retain their routing protections. Open a trace to see which custom rule matched.

## Follow dashboard development

From the plugin source directory, start a fresh daemon with the development assets and open its UI.

```sh
"$router" start --dev-ui "$PWD/internal/ui/public"
"$router" ui
```

The browser keeps its directory and time filters across edits. HTML, CSS and JavaScript reload from disk. A normal start serves the embedded dashboard. A running daemon keeps its original asset mode until its next start.

For explicitly enabled local request diagnostics, use `serve --debug-payloads`. Captures go to a separate private `debug-payloads.jsonl` file with a 64 KiB limit per request. The ordinary telemetry database and JSONL mirror contain decision metadata.
