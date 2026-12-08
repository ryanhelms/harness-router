// Marketplace hooks may execute many times per session. Installation performs
// downloads; a prompt hook only uses locally available, checksum-pinned files.
const fs = require("node:fs");
const path = require("node:path");
const os = require("node:os");
const crypto = require("node:crypto");
const { spawnSync } = require("node:child_process");
const failure = "Harness Router could not check this prompt. Run harness-router setup and verify the installed binary before retrying.";
function verifiedInstallation(root) {
  const platform = process.platform === "win32" ? "windows" : process.platform;
  const arch = process.arch === "x64" ? "amd64" : process.arch;
  const target = platform + "-" + arch;
  const name = platform === "windows" ? "harness-router.exe" : "harness-router";
  const pins = JSON.parse(fs.readFileSync(path.join(root, "vendor", "checksums.json"), "utf8"));
  const pin = pins[target];
  if (typeof pin !== "string" || !/^[0-9a-f]{64}$/.test(pin)) throw Error(failure);
  const home = process.env.HARNESS_ROUTER_HOME || path.join(os.homedir(), ".harness-router");
  for (const candidate of [path.join(root, "bin", target, name), path.join(home, "bin", target, pin, name)]) {
    try {
      if (crypto.createHash("sha256").update(fs.readFileSync(candidate)).digest("hex") === pin) return { binary: candidate, pin };
    } catch {}
  }
  throw Error(failure);
}
function verifiedBinary(root) {
  return verifiedInstallation(root).binary;
}
function installedHook(slug, operation = "native-hook") {
  const completion = operation === "native-complete";
  const wrapperFlag = completion ? "HARNESS_ROUTER_WRAPPER_COMPLETIONS" : "HARNESS_ROUTER_WRAPPER_HOOK_ACTIVE";
  if (process.env[wrapperFlag] === "1" && process.env.HARNESS_ROUTER_WRAPPER_HOOK_ACTIVE_HARNESS === slug) return {};
  try {
    const { binary, pin } = verifiedInstallation(path.resolve(__dirname, ".."));
    if (!completion && operation !== "native-hook") throw Error(failure);
    if (!["claude-code", "codex"].includes(slug)) throw Error(failure);
    const result = spawnSync(binary, [operation, "--harness", slug], {
      stdio: ["inherit", "pipe", "pipe"], encoding: "utf8", windowsHide: true, timeout: completion ? 2000 : 55000, maxBuffer: 4 << 20,
      env: { ...process.env, HARNESS_ROUTER_WRAPPER_PIN: pin }
    });
    if (completion) return {};
    if (result.error || result.status !== 0) throw Error(failure);
    const decision = JSON.parse(result.stdout);
    if (decision && typeof decision === "object" && !Array.isArray(decision) && Object.keys(decision).length === 0) return {};
    if (decision?.decision === "block" && typeof decision.reason === "string" && decision.reason) {
      return {decision: "block", reason: decision.reason};
    }
  } catch {}
  return completion ? {} : {decision: "block", reason: failure};
}
module.exports = { verifiedBinary, failure, installedHook };
if (require.main === module) process.stdout.write(JSON.stringify(installedHook(process.argv[2], process.argv[3])) + "\n");
