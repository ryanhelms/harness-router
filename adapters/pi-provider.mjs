// Pi's extension API supplies per-launch provider registration without a global
// config rewrite when two workspaces use the router concurrently.
export default function registerRouter(pi) {
  pi.registerProvider("harness-router", {
    baseUrl: process.env.HARNESS_ROUTER_PI_URL,
    apiKey: "HARNESS_ROUTER_TOKEN",
    api: "openai-completions",
    models: [{
      id: "auto", name: "Harness Router", reasoning: false, input: ["text", "image"],
      cost: { input: 0, output: 0, cacheRead: 0, cacheWrite: 0 },
      contextWindow: 131072, maxTokens: 8192
    }]
  });
}
