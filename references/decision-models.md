# Decision models

A new human turn without a matching deterministic rule reaches the classifier. Tool continuations and explicit overrides take the fast path. The classifier needs predictable schema-conforming JSON and low tail latency. Compare candidate models with the same golden set and the same `decision_timeout_ms`.

| Deployment | Model configuration | What to verify |
| --- | --- | --- |
| Direct Ollama | `protocol: ollama`, loopback URL, downloaded model ID and `keep_alive: 30m` | Check `/api/tags` and run one chat turn. A cold model load can exceed the decision deadline. |
| LM Studio, llama.cpp or vLLM | `protocol: chat` and the server's model ID | Verify chat completions and JSON output. Make sure the server is running local weights before declaring `local: true`. |
| Remote API | `protocol: chat`, `responses`, `anthropic` or `gemini` according to the upstream wire format, with `local: false` | Check connectivity, key permissions, structured JSON validity and P95 over the actual link. |

List model keys in `decision_models` in preference order. The whole decision has one deadline, including fallback. A timeout or rejected verdict routes the request through the configured `default` chain. The `private` tier only accepts a local backend. Credentials belong in environment variables or a mode-0600 `~/.harness-router/.env`; `key_env` contains the variable's name.

For an Ollama model chosen for local routing, enable only the tools, vision and reasoning capabilities it actually supports, and set `max_context` to the engine's configured context. Select a separate upstream for coding work when the classifier is small. `test-route` prints the candidate chain and its reason. `eval-router` exercises the live pipeline from classification through selection.
