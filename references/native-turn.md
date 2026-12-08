# Native turn interface

A harness submits a turn before it calls its provider. Each integration uses the same version 1 JSON object. Run `harness-router native-turn` with the object on standard input, or POST it to the authenticated loopback endpoint `/_router/native-turn` with the router's bearer token.

```json
{
  "schema_version": 1,
  "harness": "my-harness",
  "cwd": "/work/my-project",
  "prompt": "Translate the word hello into Spanish.",
  "has_attachments": false,
  "request_id": "stable-turn-id"
}
```

Supply the caller's actual working directory and latest human text. Set `has_attachments` when the host reports media or files. The command also accepts `--harness <name>` from host adapters. A conflicting harness name blocks the request. An optional `request_id` identifies one logical submission across retries. Use a new ID for a new turn.

| Response action | What the harness does |
| --- | --- |
| `{"schema_version":1,"action":"provider"}` | Continue the original turn in the same provider session with the harness's selected model, history, tools and account. |
| `{"schema_version":1,"action":"local","text":"Hola."}` | Display the completed standalone answer and consume the submission. |
| `{"schema_version":1,"action":"block","text":"…"}` | Display the reason and stop the submission. |

For an accepted image submission, `action` is `local`, `text` contains a receipt, and the response includes `job_id` and `job_url`. Display the receipt immediately and consume the turn. The worker writes a PNG in the exact submitting workspace. The receipt link grants read access to this job for 24 hours. A repeated request ID with identical inputs returns the original job. [Local image jobs](local-images.md)

The CLI turns setup, transport and protocol errors into a blocking response. An HTTP integration must also stop on a non-2xx status, an unknown response version or action, or a missing result. An unverified installation returns HTTP 412. The health endpoint and workspace-scoped dashboard remain available on a running service so the operator can inspect setup status.

## Decision model interface

For dynamic work types, one `POST /v1/systemone` contains the latest request and an independent binary question for each eligible work type and candidate preference. The router chooses the highest work-type score above 0.5 that meets the configured confidence threshold. A candidate preference that meets the same test moves that model to the front of the order. Equal scores preserve configured order.

For an explicit rule targeting a legacy tier or a single local model, Harness Router sends `POST /v1/systemone` to the configured decision runtime. The `state` describes the latest human text and matched work rule. The request contains exactly one question, `questions.confirm_local_rule`, with `type: "noul"`. Both Ollama Tev1 and SubQ Snap return the probability of a yes answer in `answers.confirm_local_rule.noul`. For example, 0.92 approves the rule at a threshold of 0.80. A value at or below 0.5 cannot approve local execution. The rule supplies the generation target.

A confident no ends the vote. A missing, invalid, late or uncertain answer can fall through to another configured decision model within the original deadline. An ordinary turn without approval continues with the calling harness. A private turn can use only verified local decision and generation engines and otherwise blocks. Setup probes the configured runtime with synthetic approval and deferral cases before enabling routing. [Decision models](decision-models.md) · [Ollama Tev1](https://ollama.com/library/tev1) · [SubQ Decisions API](https://docs.subq.ai/endpoints/decisions-api)
