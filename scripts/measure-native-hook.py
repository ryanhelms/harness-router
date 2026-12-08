#!/usr/bin/env python3
"""Compare fresh provider handoffs through the real POSIX hook, its Node fallback, and the pinned CLI."""
import argparse
import hashlib
import json
import math
import os
from pathlib import Path
import platform
import shutil
from statistics import median
import subprocess
import tempfile
from time import perf_counter_ns


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--binary", required=True, type=Path)
    parser.add_argument("--home", required=True, type=Path, help="verified, running isolated router home")
    parser.add_argument("--samples", type=int, default=35)
    options = parser.parse_args()
    if options.samples < 1 or os.name == "nt":
        parser.error("a POSIX host and one or more samples are required")
    binary, home = options.binary.resolve(), options.home.resolve()
    plugin = Path(__file__).resolve().parents[1]
    system = platform.system().lower()
    arch = {"aarch64": "arm64", "x86_64": "amd64"}.get(platform.machine(), platform.machine())
    target = f"{system}-{arch}"
    digest = hashlib.sha256(binary.read_bytes()).hexdigest()
    wrapper = json.loads((plugin / "hooks/codex.json").read_text())["hooks"]["UserPromptSubmit"][0]["hooks"][0]["command"]
    env = dict(os.environ, HARNESS_ROUTER_HOME=str(home))
    for name in ("HARNESS_ROUTER_WRAPPER_HOOK_ACTIVE", "HARNESS_ROUTER_WRAPPER_HOOK_ACTIVE_HARNESS",
                 "HARNESS_ROUTER_MANAGED_SESSION", "HARNESS_ROUTER_DISPATCH"):
        env.pop(name, None)
    subprocess.run([binary, "status"], env=env, capture_output=True, check=True, timeout=5)
    with tempfile.TemporaryDirectory(dir=home, prefix="hook-benchmark-") as directory:
        root = Path(directory)
        cwd = root / "workspace"
        cwd.mkdir()
        (root / "vendor").mkdir()
        (root / "vendor/checksums.json").write_text(json.dumps({target: digest}))
        (root / "adapters").mkdir()
        for name in ("native-hook.sh", "native-hook.cjs"):
            shutil.copy2(plugin / "adapters" / name, root / "adapters" / name)
        installed = root / "bin" / target / "harness-router"
        installed.parent.mkdir(parents=True)
        shutil.copy2(binary, installed)
        env["PLUGIN_ROOT"] = str(root)
        commands = {"packaged_posix": ["sh", "-c", wrapper],
                    "node_fallback": ["node", str(root / "adapters/native-hook.cjs"), "codex"],
                    "direct": [str(installed), "native-hook", "--harness", "codex"]}
        timings = {label: [] for label in commands}
        labels = list(commands)
        for i in range(options.samples + 5):
            for label in labels[i % len(labels):] + labels[:i % len(labels)]:
                payload = json.dumps({"cwd": str(cwd), "prompt": "Hello.", "turn_id": f"bench-{label}-{i}"}).encode()
                start = perf_counter_ns()
                p = subprocess.run(commands[label], input=payload, env=env, cwd=cwd, capture_output=True, timeout=8, check=True)
                elapsed = (perf_counter_ns() - start) / 1e6
                if json.loads(p.stdout) != {}:
                    raise SystemExit("Benchmark requires an ordinary verified provider handoff.")
                if i >= 5:
                    timings[label].append(elapsed)
        print(json.dumps({label: {"samples": len(v), "p50_ms": round(median(v), 3),
                                  "p95_ms": round(sorted(v)[math.ceil(len(v) * .95) - 1], 3)}
                          for label, v in timings.items()}, indent=2))


if __name__ == "__main__":
    main()
