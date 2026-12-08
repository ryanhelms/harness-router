// Local output is shown outside the conversation. Appending it to the Pi
// transcript would include private text in a subsequent provider request.
import path from "node:path";
import { fileURLToPath } from "node:url";
import { execFile } from "node:child_process";
import { createRequire } from "node:module";
const require = createRequire(import.meta.url);
const fail = "Harness Router could not check this input. Run harness-router setup and verify the installed binary.";
export default function nativeInput(pi) {
  const source = fileURLToPath(import.meta.url);
  const wrapped = process.env.HARNESS_ROUTER_WRAPPER_HOOK_ACTIVE === "1" && process.env.HARNESS_ROUTER_WRAPPER_HOOK_ACTIVE_HARNESS === "pi";
  if (wrapped && path.resolve(source) !== process.env.HARNESS_ROUTER_PI_EXTENSION) return;
  pi.on("input", async (event, ctx) => {
    try {
      // Pi also expands @file arguments into text envelopes, including
      // images it could not decode. Preserve that text for local privacy checks.
      const hasAttachments = Boolean(event.images?.length) || /<file\s+name\s*=/i.test(event.text);
      const exe = wrapped ? process.env.HARNESS_ROUTER_NATIVE_EXECUTABLE :
        require("./native-hook.cjs").verifiedBinary(path.dirname(path.dirname(source)));
      if (!exe || !path.isAbsolute(exe)) throw Error(fail);
      const output = await new Promise((resolve, reject) => {
        const child = execFile(exe, ["native-turn", "--harness", "pi"], {
          encoding: "utf8", timeout: 55000, maxBuffer: 4 << 20, windowsHide: true
        }, (err, value) => err ? reject(Error(fail)) : resolve(value));
        child.stdin.on("error", () => reject(Error(fail)));
        child.stdin.end(JSON.stringify({prompt: event.text, cwd: ctx.cwd, has_attachments: hasAttachments}));
      });
      const result = JSON.parse(output);
      if (result?.action === "provider") return { action: "continue" };
      if (hasAttachments && result?.action === "local") throw Error(fail);
      if (!["local", "block"].includes(result?.action) || typeof result.text !== "string" || !result.text) throw Error(fail);
      if (ctx.hasUI) ctx.ui.notify(result.text, result.action === "local" ? "info" : "error");
      else process.stderr.write(result.text + "\n");
    } catch {
      if (ctx.hasUI) ctx.ui.notify(fail, "error");
      else process.stderr.write(fail + "\n");
    }
    return { action: "handled" };
  });
}
