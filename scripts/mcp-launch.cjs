// Embedded verbatim in .mcp.json by release.py. Codex passes plugin-root
// placeholders literally in this manifest format. Keeping cwd unset binds
// the server to the host workspace, while the release pin locates the binary.
const { createHash } = require("node:crypto");
const { spawn } = require("node:child_process");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");

function main() {
  const platform = process.platform === "win32" ? "windows" : process.platform;
  const arch = process.arch === "x64" ? "amd64" : process.arch;
  const target = platform + "-" + arch;
  const pin = JSON.parse(process.argv[1])[target];
  if (typeof pin !== "string" || !/^[a-f0-9]{64}$/.test(pin)) {
    throw Error("Unsupported Harness Router platform.");
  }
  const home = process.env.HARNESS_ROUTER_HOME || path.join(os.homedir(), ".harness-router");
  const name = platform === "windows" ? "harness-router.exe" : "harness-router";
  const binary = path.join(home, "bin", target, pin, name);
  const sha = createHash("sha256").update(fs.readFileSync(binary)).digest("hex");
  if (sha !== pin) throw Error("Harness Router checksum mismatch.");
  const env = { ...process.env, HARNESS_ROUTER_MCP_PIN: pin };
  if (platform !== "windows" && typeof process.execve === "function") {
    process.execve(binary, [binary, "mcp"], env);
  }
  const server = spawn(binary, ["mcp"], { stdio: "inherit", windowsHide: true, env });
  server.on("error", () => {
    console.error("Could not start the verified Harness Router executable.");
    process.exitCode = 1;
  });
  server.on("exit", code => { process.exitCode = code ?? 1; });
  for (const signal of ["SIGINT", "SIGTERM", "SIGHUP"]) {
    process.once(signal, () => server.kill(signal));
  }
}

try {
  main();
} catch {
  console.error("Run this plugin's scripts/ensure-binary.sh (Windows: scripts/ensure-binary.ps1) to install its checksum-verified Harness Router executable, then reconnect.");
  process.exitCode = 1;
}
