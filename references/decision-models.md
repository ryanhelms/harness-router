# Decision models

Harness Router asks which eligible work type fits the submitted prompt and whether any candidate model’s preferences match it. The decision model returns a probability. A separate local generation model produces the answer on an approved turn. Ordinary work continues in the original harness with its selected provider, model and login.

## Select the runtime

Open **Work types → Decision settings** in the dashboard launched by `harness-router ui`. You can select a saved model, a local Ollama decision model, SubQ Snap or a custom System One endpoint. Put the preferred model first. Set the minimum confidence and shared decision timeout, then select **Verify & apply**. Each model must pass an approval and a deferral probe. A successful change applies immediately to every workspace. If verification fails, the current configuration keeps serving. To test the active selection again, choose **Verify current settings**.

For a remote service, the dashboard accepts a write-only bearer key. The daemon stores it privately in the router home, bound to the endpoint and model. You can switch back to a saved model without entering its key again. A dashboard key change takes effect after verification.

| Decision runtime | Requirements | Scripted setup |
| --- | --- | --- |
| Ollama Tev1 4B, recommended for local decisions | Direct loopback Ollama 0.35 or later and installed `tev1:4b` weights | `harness-router setup --provider local --model tev1:4b` |
| Ollama Tev1 0.8B, for smaller machines | Same Ollama endpoint and installed `tev1:0.8b` weights | `harness-router setup --provider local --model tev1:0.8b` |
| SubQ Snap 1.3, remote | Access to the SubQ Decisions API and `SUBQ_API_KEY` available to both setup and the service | `harness-router setup --provider subq --model subq-snap-1.3` |

For Ollama, run `ollama list` to inspect installed weights. Download the chosen tag with `ollama pull tev1:4b` or `ollama pull tev1:0.8b` when needed. Add `--local-url` to point setup at a direct loopback listener such as `http://127.0.0.1:11434`. Ollama 0.35 introduced its decision endpoint. [Ollama decision API announcement](https://ollama.com/blog/ollama-now-supports-jev-style-decision-models) · [Tev1 model card](https://ollama.com/library/tev1)

For CLI setup with SubQ, supply its key through the router’s private `.env` file under `HARNESS_ROUTER_HOME` (default `~/.harness-router`), or the process environment. On Unix the file must be mode 0600. Existing environment variables take precedence. Restart the daemon after changing an environment credential and verify with `setup --current`. The preset calls `https://api.subq.ai/v1/systemone` with Bearer authentication. SubQ receives the matched work rule and latest prompt for eligible ordinary turns. Private turns skip remote decision models. [SubQ Decisions API](https://docs.subq.ai/endpoints/decisions-api) · [SubQ models](https://docs.subq.ai/using-the-api/models/)

## Other System One endpoints

The same rule can use different decision models. For another Ollama model with the `decision` capability and local weights, use `setup --provider local --model <installed-tag>`, optionally with `--local-url`. For a hosted runtime, pass its model ID and HTTPS base URL. The router accepts a base with or without a trailing `/v1`. A self-hosted service on a literal loopback address can also use HTTP.

```sh
harness-router setup --provider systemone --model my-decision-model \
  --url https://decisions.example/v1 --key-env MY_DECISION_KEY
```

Replace the example host and model with the values supplied by the operator. The optional `--key-env` argument names an environment variable. Omit this argument for an endpoint that accepts unauthenticated requests. Choose the local preset for private work. A generic endpoint is treated as remote for privacy even if its address is loopback. The local Ollama preset verifies both local weights and the model’s advertised `decision` capability.

Each configuration entry has an ID. Defaults are `ollama/<tag>`, `subq/subq-snap-1.3`, and `systemone/<model>`. Add `--id <alias>` to register a distinct endpoint when two servers expose the same model ID. To switch back to a registered backend, run `harness-router setup --id <alias>`. This verifies the new selection and preserves the rule definitions and their generation targets.

## Setup and migration

Run `harness-router setup` for the interactive choices or select a command from the table. Setup checks local availability where applicable and asks each selected runtime to approve one synthetic match and defer one synthetic mismatch. Both answers must pass the threshold and deadline. Only a successful probe records a receipt in the router’s state directory. The receipt applies to its selected decision configuration. Reverify after changing a decision model, threshold, deadline or routing mode.

On a fresh provider-first installation the generation tiers are empty. To offload a task, register an installed generation-capable model under `models` and target it directly in a rule, or put it in a local tier and target that tier. The native provider handles ordinary turns before any offload rules are configured. Private work without a verified local path is blocked.

For example, merge the following generation entry and rule into your existing configuration. Replace the example tag and context limit with the actual values supported by your installed generator. Preserve other entries under `models` and `rules`.

```yaml
models:
  local/answer:
    protocol: ollama
    url: http://127.0.0.1:11434
    model: my-installed-answer-model
    local: true
    max_context: 8192
rules:
  - name: Convert one supplied word to uppercase
    enabled: true
    keywords: ["to uppercase"]
    target: local/answer
```

Older provider-first files may name a chat model such as Qwen2.5 or SubQ Savant in `decision_models`. Run the local, SubQ, or generic setup command above to select a model with `protocol: systemone` and create a new verified receipt. Existing generation entries and rules can remain in place. Use `setup --current` when every entry of `decision_models` already names an appropriate System One model. The service requires fresh verification before it accepts routing traffic. Reload a running service after a successful setup or config change.

## How one vote is used

Enabled work types describe standalone deliverables and their candidate generation models. A matching explicit rule can narrow the vote to one named work type. Otherwise the router evaluates all eligible work types in one System One request. Each work type and optional model preference gets a separate probability. The highest qualifying work type wins, and its highest qualifying preference moves a candidate to the front of the order. Equal scores retain configuration order. Candidates must match the output capability and locality requirements.

For explicit rules targeting a legacy tier or a single model, the decision is simpler.

1. Match the current workspace’s ordered rules against the latest human prompt. Check the first matching enabled rule. It must target a compatible local model or an entirely local tier. When no explicit rule matches, enabled work types can still qualify.
2. Send the matched rule and prompt as `state.rule` and `state.request` with one named question, `questions.confirm_local_rule.type = "noul"`, to `POST /v1/systemone`. The numeric `answers.confirm_local_rule.noul` is the probability that local offload fits this rule.
3. Approve only when the probability is above 0.5 and meets `min_confidence`. A confident no ends the vote. An uncertain answer, invalid response or timeout can use the next eligible decision model within the shared `decision_timeout_ms` budget. Private work may consult only a verified local decision runtime.
4. Run an approved task on the rule’s local generation chain. An ordinary turn without approval continues in the native harness. A private turn without approval is blocked.

For example, at `min_confidence: 0.80`, a probability of 0.92 approves an eligible uppercase-conversion rule. A probability of 0.07 confidently declines, while 0.55 leaves the result uncertain. The legacy rule preview identifies an eligible rule before scoring. **Try a prompt** in the work-type editor calls the decision model without executing the generator. The actual vote is visible in a live routing trace.

## Verify an installation

Run `eval-router` to send synthetic tasks to the selected decision runtime. It temporarily evaluates a narrow rule and reports accuracy, schema validity, decision latency and private-egress checks. It does not generate local answers. Test one real offloaded turn with an installed generator and one ordinary handoff in the actual harness to check installation behavior end to end. Unit tests and the daemon startup benchmark use simulated endpoints and can pass without model weights or a SubQ key.

## Legacy tier-first gateway

With explicit `routing_mode: tier_first`, the gateway can classify an unresolved human turn into one of several backend tiers. Configure a generation-capable tier classifier in `decision_models`, valid generation chains in `tiers`, and run `setup --current` for this mode. The classifier returns a tier, confidence and reason using its generation protocol. Ollama Tev1 and SubQ Snap serve binary System One decisions in provider-first mode. The legacy tier classifier and its calibration suite have a separate contract.


## Evaluate a workspace policy

Place a labeled JSONL file in the current workspace. The evaluator uses this workspace's effective rules and work types. It runs the decision models for eligible cases and simulates generator availability. An optional `available_models` array restricts the eligible model IDs for that case. An optional `private: true` applies a local-only constraint to the turn.

```jsonl
{"name":"ordinary review","harness":"codex","prompt":"Review the naming of this function.","expected_destination":"provider"}
{"name":"private with no matching rule","harness":"claude-code","prompt":"@private compare these ideas","private":true,"expected_destination":"block"}
{"name":"image request","harness":"codex","prompt":"Create a square logo.","expected_destination":"local","expected_work_type":"image","expected_model":"mlx/flux3-klein"}
```

```sh
harness-router eval-router --fixture routing-cases.jsonl --decision-model decision/local
harness-router eval-router --fixture routing-cases.jsonl --decision-model decision/subq
```

Use configured model aliases and edit the labels to match your policy. To compare voters, use the same fixture and review false local offloads, missed local matches, private blocks and violations, validity and decision latency. The evaluator leaves generation models idle. `eval-router` without a fixture keeps the synthetic calibration suite.

For automatic work types, `work_type_margin` sets the required difference between the two leading probabilities, from zero to one. The default is 0.05. When the leading score clears `min_confidence` but the gap is too small, the router can consult the next eligible voter. A persistently ambiguous ordinary turn stays in its harness. A private turn stays local or is blocked. Prompt testing returns `leading_scores` with both work types and their scores.
