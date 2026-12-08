---
name: harness-router
description: Configure workspace model routing, run and follow native Codex, Claude Code and Gemini sessions, and inspect routing statistics and image jobs through Harness Router.
---

## Locate the gateway

Use an installed `harness-router` from PATH or find the binary bootstrap relative to this SKILL.md. A standalone skill created by `install-skill` has its own `scripts/`, `references/` and pinned native executable in this directory. For a marketplace plugin, these resources are at the plugin root two levels above the skill directory. On macOS or Linux, run `router="$(./scripts/ensure-binary.sh)"` from the directory containing `scripts/`. On Windows, use `$router = & .\scripts\ensure-binary.ps1`. Run the remaining commands through that absolute path. The bootstrap verifies prebuilt binaries and keeps the executable in the user's router state directory.

Run `detect`. Identify the calling harness, its wire protocol and the user's preferred scope. A launch-scoped `run` is sufficient for a first connection. Keep the router token and provider keys out of conversation, logs and committed files.

## Configure from a harness or script

When the user wants to inspect or change routing headlessly, use the installed plugin's MCP tools or the equivalent `config` and `rules` JSON commands from their working directory. Use `get_config` or `get_rules` first. For “this project,” set `scope` to `workspace`. Preview the complete ordered array against its current revision before applying the requested changes. `try_prompt` calls the configured decision runtime without executing the task. For initial decision setup, verify a proposed global policy against the chosen provider. Provision credentials through the local router environment. See the [headless tool and command reference](../../references/mcp-configuration.md).

## Run native sessions

Use `harness_list` or `harness_doctor` for readiness. If the user asks to install a missing CLI and sign in, call `harness_ensure` with the target, `install_if_missing: true` and `sign_in: true`. Poll `harness_operation` with its ID. User consent, MFA and device-code entry belong in the provider's private flow. An ordinary request to use a harness authorizes checking and running the existing installation.

For a named session use `session_start`, then `session_send` and `session_events`. For “use Claude, Codex and Gemini Neon to execute this prompt”, call `fanout_run` with the named targets, original prompt and a single request key. Preserve the group ID and replay cursor. Poll `fanout_events` and return each labeled result from `fanout_results`. Surface a failed child alongside the successful answers. Keep approval decisions with the user. Use `fanout_synthesize` or `fanout_share` when the user explicitly asks for a synthesis or a room status update.

Use `get_stats`, `get_traces`, `list_jobs` and `get_job` for the current workspace. Summarize native usage or cost only when a completion receipt reports it. Tool argument schemas and the corresponding terminal commands are in the [MCP reference](../../references/mcp-configuration.md).

## Select and calibrate the decision model

Run `ui` and open **Work types → Decision settings** for dashboard setup, or run `setup` (also available as `init`) for terminal setup. The dashboard can register a model, order fallbacks, set confidence and timeout, and accept a write-only remote API key. Verification uses synthetic tasks and applies a successful change to the running router. Ask which decision runtime the operator wants when they have not chosen one.

- **Local Ollama.** Use a direct loopback listener running Ollama 0.35 or later. Select Tev1 4B for accuracy or Tev1 0.8B for lower memory use. Check the installed weights with `ollama list`. When a download is authorized, use `ollama pull tev1:4b` or `ollama pull tev1:0.8b`. Run `setup --provider local --model tev1:4b` with the chosen tag. Use `--local-url` for a different direct loopback port. [Ollama decision support](https://ollama.com/blog/ollama-now-supports-jev-style-decision-models)
- **Remote SubQ.** Run `setup --provider subq --model subq-snap-1.3`. Supply `SUBQ_API_KEY` in the router’s private environment. Both setup and the service need this key. A remote-only decision configuration can hand ordinary prompts to the harness and blocks private turns requiring local approval. [SubQ Decisions API](https://docs.subq.ai/endpoints/decisions-api)

For another local decision model, pass its installed tag to the local preset. For a hosted System One implementation, use `setup --provider systemone --model <id> --url <https-base> [--key-env NAME]`. The base can include `/v1`. To switch to a registered backend use `setup --id <alias>`. Rerun verification for each change of runtime. Rules keep their existing local generation targets.

For an existing provider-first config with a chat decision model, select Tev1 or Snap with the same setup commands. Use `setup --current` once `decision_models` already points to `protocol: systemone` entries. Setup sends synthetic examples to the actual configured decision runtime and verifies both approval and deferral within the configured deadline. A successful receipt gates routing. A protocol-only fixture or service health check cannot establish that the operator’s runtime is ready.

Register a separate local generation model before creating an offload rule. An eligible rule triggers one named binary `noul` question on `/v1/systemone`. A local answer requires a timely probability above 0.5 that meets `min_confidence`. Ordinary prompts without a qualifying rule remain with the native provider.

Run `eval-router` for a scorecard using synthetic prompts and the configured decision runtime. It measures decisions without executing local tasks. For failed cases, check the installed model ID, endpoint, credentials, threshold and deadline. Reverify changes with `setup --current`, then `reload` a running daemon. Run a representative native turn to verify a real local answer after configuring the generator. For the opt-in `tier_first` gateway, use a generation-capable tier classifier and its separate setup and evaluation procedure. Details are in `references/decision-models.md`.

## Connect the harness

Open **Work types** in the authenticated dashboard. Define the requested deliverable and examples, then order compatible local models and describe when each is preferred. **Try a prompt** evaluates the draft using the verified decision model. Choose **Global defaults** for all workspaces or **This workspace** to override individual work types in the exact CWD. Save applies the change to new turns. Explicit rules can target work types, and existing tier chains remain available in Advanced. To enable local image jobs on Apple Silicon, install the worker, run `harness-router enable-images` and reload the running daemon. [Local image jobs](../../references/local-images.md)

Complete decision-model verification in the dashboard or with `harness-router setup` from the matching release. With the default `provider_first` policy, launch `run claude-code -- [args...]`, `run codex -- [args...]` or `run pi -- [args...]`. These launches retain the harness’s current model, provider and login. `attach <name>` installs a reusable launcher. When upgrading, reattach with the new executable to refresh any older launcher. Claude Code and Codex use a blocking `UserPromptSubmit` hook. Pi handles a local text input before forwarding it to its model.

Codex checks the hook definition for this launcher before opening a session. If the check fails, run the exact `codex -c …` command printed by the router, open `/hooks`, review and trust the listed Harness Router command, then exit without submitting a prompt and retry the wrapper. When launching the host directly, install and enable the matching plugin and review its hooks in the host before submitting private text. Packaged Claude and Codex hooks need Node.js on PATH and a locally bootstrapped, checksum-matched router binary. Host settings or enterprise policy can disable plugins or hooks entirely. Other trusted extensions may receive the original user input. Pi reports image attachments to the router without sending image bytes. Claude and Codex prompt hooks expose text and cannot reliably identify media pasted into an interactive prompt. Use Pi or an attachment-aware caller with `has_attachments: true` for private media.

For a script needing the actual local answer, pass a JSON object with `prompt` and `cwd` on stdin to `harness-router native-turn --harness <slug>`. Use `text` for `local` or `block` and invoke the harness with its original settings only for `provider`. Codex’s headless JSON stream can omit the block reason. Copilot CLI command hooks ignore prompt-hook output, so provider-first wrappers decline to launch Copilot or unrecognized clients. Use the individual-turn interface for those integrations.

With the explicit `tier_first` mode, use `attach` and `run` for gateway launches. For other clients, run `print-env <protocol> --harness <slug> --cwd <path>` and map the returned base URL, auth and model selection to the client. The context prefix carries the workspace through clients with limited header support.

Run `doctor` and run `ui` from the working directory to open its authenticated dashboard. Display the daemon's URL from `status`, keeping the one-time UI ticket private. Confirm a real request appears with its expected tier and backend. `detach <name>` removes the attachment. When the user wants auto-start or a clean port-80 URL, follow the OS service reference and check `service status` afterward.

The plugin includes `scripts/probe.sh`, `scripts/connectivity.sh` and `scripts/calibrate.sh` for these checks. See `references/decision-models.md`, `references/port-80.md` and `references/vendoring.md` beside the resource scripts directory.
