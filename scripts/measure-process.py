#!/usr/bin/env python3
"""Measure new process startup through its first authenticated model-list response."""
import argparse
import ctypes
from datetime import datetime
import http.client
from http.server import BaseHTTPRequestHandler, HTTPServer
import json
import mmap
import os
from pathlib import Path
import secrets
import re
import socket
import statistics
import subprocess
import tempfile
import threading
import time


class SetupFixture(BaseHTTPRequestHandler):
    """Simulate a decision-capable Ollama server for process measurements only."""

    def do_POST(self):
        length = int(self.headers.get("Content-Length", "0"))
        if not 0 < length <= 65536:
            self.send_error(400)
            return
        body = json.loads(self.rfile.read(length))
        if self.path == "/api/show":
            reply = {"model_info": {"general.architecture": "startup-probe"}, "capabilities": ["decision"]}
        elif self.path == "/v1/systemone":
            question = "confirm_local_rule"
            questions = body.get("questions", {})
            if set(questions) != {question} or questions[question].get("type") != "noul":
                self.send_error(400)
                return
            prompt = body["state"]["request"]
            probability = 0.99 if "the word apricot" in prompt else 0.01
            reply = {"model": body["model"], "answers": {question: {"type": "noul", "noul": probability}}}
        else:
            self.send_error(404)
            return
        payload = json.dumps(reply).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(payload)))
        self.end_headers()
        self.wfile.write(payload)

    def log_message(self, *_):
        pass


def evict_executable(binary):
    """On Linux, evict just this clean executable and verify residency using mincore."""
    if not hasattr(os, "posix_fadvise") or not hasattr(os, "POSIX_FADV_DONTNEED"):
        raise RuntimeError("--cold-executable requires Linux POSIX_FADV_DONTNEED and mincore.")
    size = binary.stat().st_size
    with binary.open("rb") as handle:
        fd = handle.fileno()
        os.fsync(fd)
        os.posix_fadvise(fd, 0, 0, os.POSIX_FADV_DONTNEED)
        # ACCESS_COPY makes a private mapping. Taking its address does not fault in its pages.
        with mmap.mmap(fd, size, access=mmap.ACCESS_COPY) as mapping:
            address = ctypes.addressof(ctypes.c_char.from_buffer(mapping))
            entries = (size + mmap.PAGESIZE - 1) // mmap.PAGESIZE
            residency = (ctypes.c_ubyte * entries)()
            libc = ctypes.CDLL(None, use_errno=True)
            result = libc.mincore(ctypes.c_void_p(address), ctypes.c_size_t(size), residency)
            if result:
                raise OSError(ctypes.get_errno(), "mincore")
            return sum(entry & 1 for entry in residency), entries


def sample(binary, root, cold_executable, fixture_url):
    env = {"PATH": os.environ["PATH"], "HOME": str(root), "TMPDIR": str(root), "HARNESS_ROUTER_HOME": str(root),
           "HARNESS_ROUTER_TOKEN": secrets.token_hex(32)}
    subprocess.run([str(binary), "setup", "--provider", "local", "--model", "startup-probe",
                    "--local-url", fixture_url], env=env, check=True, stdout=subprocess.DEVNULL,
                   timeout=15)
    pages = None
    if cold_executable:
        pages = evict_executable(binary)
        if pages[0] != 0:
            raise RuntimeError(f"{pages[0]} executable pages are still resident; copy to a local disk and retry.")
    wall = time.time()
    started = time.perf_counter()
    child = subprocess.Popen([str(binary), "serve"], env=env, stdout=subprocess.DEVNULL,
                             stderr=subprocess.PIPE, text=True)
    try:
        while time.perf_counter() - started < 5:
            if child.poll() is not None:
                raise RuntimeError("daemon exited during startup: " + child.stderr.read()[:300])
            try:
                state = json.loads((root / "runtime.json").read_text(encoding="utf-8"))
                if state["pid"] != child.pid:
                    raise RuntimeError("Another instance already owns the machine singleton.")
                client = http.client.HTTPConnection("127.0.0.1", state["port"], timeout=1)
                try:
                    client.request("GET", "/v1/models", headers={"Authorization":"Bearer " + env["HARNESS_ROUTER_TOKEN"]})
                    reply = client.getresponse()
                    payload = reply.read()
                    if reply.status == 200 and json.loads(payload).get("object") == "list":
                        ready = time.perf_counter() - started
                        break
                finally:
                    client.close()
            except (FileNotFoundError, ConnectionRefusedError, ValueError):
                pass
            time.sleep(0.0001)
        else:
            raise RuntimeError("No healthy listener within five seconds.")
        time.sleep(0.35)
        rss_kib = int(subprocess.check_output(["ps", "-o", "rss=", "-p", str(child.pid)], text=True).strip())
        stamp = re.sub(r"\.(\d+)Z$", lambda m: "." + m[1].ljust(6, "0")[:6] + "Z", state["started_at"])
        acquired = datetime.fromisoformat(stamp.replace("Z", "+00:00")).timestamp() - wall
        return {"ready_ms": round(ready * 1000, 3), "listener_ms": round(acquired * 1000, 3),
                "rss_bytes": rss_kib * 1024, "executable_pages_before_spawn": pages}
    finally:
        if child.poll() is None:
            child.terminate()
            try:
                child.wait(timeout=5)
            except subprocess.TimeoutExpired:
                child.kill()
                child.wait()
        child.stderr.close()


def main():
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("binary", type=Path)
    cli.add_argument("--samples", type=int, default=7)
    cli.add_argument("--cold-executable", action="store_true",
                     help="Evict executable file pages before every sample and require zero resident pages (Linux).")
    options = cli.parse_args()
    if options.samples < 1:
        cli.error("--samples must be positive")
    # The production service owns a fixed machine rendezvous. A new HOME alone
    # cannot isolate a second daemon. Check the port without sending it a request.
    with socket.socket() as check:
        check.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
        try:
            check.bind(("127.0.0.1", 47239))
        except OSError as err:
            cli.error(f"the singleton port is unavailable ({err}); run in an isolated network namespace")
    rows = []
    with HTTPServer(("127.0.0.1", 0), SetupFixture) as fixture:
        worker = threading.Thread(target=fixture.serve_forever, daemon=True)
        worker.start()
        try:
            for _ in range(options.samples):
                with tempfile.TemporaryDirectory(prefix="harness-router-profile-") as directory:
                    rows.append(sample(options.binary.resolve(), Path(directory), options.cold_executable,
                                       f"http://127.0.0.1:{fixture.server_port}"))
        finally:
            fixture.shutdown()
            worker.join()
    ready = [r["ready_ms"] for r in rows]
    rss = max(r["rss_bytes"] for r in rows)
    passed = max(ready) < 20 and rss < 20_000_000
    print(json.dumps({"samples": rows, "first_ready_ms": ready[0], "median_ready_ms": statistics.median(ready),
                      "max_ready_ms": max(ready), "max_idle_rss_bytes": rss, "pass": passed}, indent=2))
    return 0 if passed else 1


if __name__ == "__main__":
    raise SystemExit(main())
