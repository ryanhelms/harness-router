"""Install the pinned FLUX 3 Image Klein MLX worker for Apple Silicon."""

import concurrent.futures
import hashlib
import json
import os
from pathlib import Path
import platform
import runpy
import subprocess
import sys
import tempfile

SCRIPTS = Path(__file__).resolve().parent
SHARED = runpy.run_path(str(SCRIPTS / "install-ming.py"))
private_dir = SHARED["private_dir"]
install_lock = SHARED["install_lock"]
sha256 = SHARED["sha256"]
REVISION = "4e3428b948f1c5f4ce8c5f69c776e34e237792d5"
MODEL = "VisualInference/FLUX-3-Image-Klein-MLX-8bit"
CHUNK = 192 * 1024 * 1024


def fetch_snapshot(media):
    manifest = json.loads((SCRIPTS / "flux3-manifest.json").read_text())
    if manifest["repo"] != MODEL or manifest["revision"] != REVISION:
        raise ValueError("unexpected FLUX snapshot")
    snapshot = private_dir(private_dir(media / "flux3") / REVISION)
    parts = private_dir(private_dir(media / "cache") / "flux3-transfer")
    files = {}
    ranges = []
    for name, metadata in manifest["files"].items():
        rel = Path(name)
        if rel.is_absolute() or ".." in rel.parts:
            raise ValueError("unsafe snapshot path")
        dest = snapshot / rel
        if dest.resolve() != dest or (dest.exists() and (not dest.is_file() or dest.stat().st_nlink != 1)):
            raise ValueError("unsafe snapshot path")
        private_dir(dest.parent)
        if dest.is_file() and dest.stat().st_size == metadata["bytes"] and sha256(dest) == metadata["sha256"]:
            continue
        files[name] = []
        for start in range(0, metadata["bytes"], CHUNK):
            end = min(start + CHUNK, metadata["bytes"])
            chunk = parts / f"{metadata['sha256']}-{start}"
            files[name].append(chunk)
            ranges.append((name, start, end, chunk))

    def download(task):
        name, start, end, chunk = task
        if chunk.is_symlink() or (chunk.exists() and (not chunk.is_file() or chunk.stat().st_nlink != 1)):
            raise ValueError("unsafe download cache")
        if chunk.exists() and chunk.stat().st_size == end - start:
            return
        url = f"https://huggingface.co/{MODEL}/resolve/{REVISION}/{name}?download=true"
        cmd = ["curl", "-qfsSL", "--proto", "=https", "--proto-redir", "=https",
               "--retry", "4", "--connect-timeout", "20", "--max-filesize", str(end - start)]
        if manifest["files"][name]["bytes"] > CHUNK:
            cmd.extend(["--range", f"{start}-{end - 1}"])
        subprocess.run([*cmd, "-o", str(chunk), url], check=True)
        if chunk.stat().st_size != end - start:
            raise ValueError("incomplete snapshot transfer")

    with concurrent.futures.ThreadPoolExecutor(12) as pool:
        list(pool.map(download, ranges))
    for name, chunks in files.items():
        dest = snapshot / name
        digest = hashlib.sha256()
        with tempfile.NamedTemporaryFile(dir=dest.parent, delete=False) as tmp:
            staged = Path(tmp.name)
            try:
                for chunk in chunks:
                    with chunk.open("rb") as source:
                        for data in iter(lambda: source.read(4 * 1024 * 1024), b""):
                            digest.update(data)
                            tmp.write(data)
                tmp.flush()
                os.fsync(tmp.fileno())
                if digest.hexdigest() != manifest["files"][name]["sha256"]:
                    for chunk in chunks:
                        chunk.unlink(missing_ok=True)
                    raise ValueError("checksum mismatch for " + name)
                os.replace(staged, dest)
            finally:
                staged.unlink(missing_ok=True)
        for chunk in chunks:
            chunk.unlink()
        print("Verified", name, flush=True)
    return snapshot


def install(home, weights_only=False):
    if platform.system() != "Darwin" or platform.machine() != "arm64" or sys.version_info[:2] != (3, 14):
        raise SystemExit("Use native arm64 Python 3.14 on macOS.")
    if not home.is_absolute() or home.is_symlink():
        raise SystemExit("Router home must be a trusted absolute directory.")
    os.umask(0o077)
    home.mkdir(mode=0o700, parents=True, exist_ok=True)
    media = private_dir(private_dir(home.resolve()) / "media")
    with install_lock(media / ".flux3-install.lock"):
        snapshot = fetch_snapshot(media)
        if not weights_only:
            with install_lock(media / ".worker.lock"):
                (media / "flux3.ready").unlink(missing_ok=True)
                SHARED["install_runtime"](media, "flux3", REVISION)
            print(f"Installed FLUX 3 worker and verified weights in {snapshot}.")


if __name__ == "__main__":
    if sys.argv[1:] not in ([], ["--weights-only"]):
        raise SystemExit("usage: python3.14 scripts/install-flux3.py [--weights-only]")
    install(Path(os.environ.get("HARNESS_ROUTER_HOME", Path.home() / ".harness-router")).absolute(),
            weights_only=bool(sys.argv[1:]))
