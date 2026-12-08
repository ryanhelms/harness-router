"""Install the optional pinned local image worker on Apple Silicon."""

import concurrent.futures
import fcntl
import hashlib
import os
from pathlib import Path
import platform
import stat
import subprocess
import sys
import tempfile

REVISION = "167212531758b9eabe443fdddc548c11d2281e22"
CHECKSUMS = "ebb4740112bc689eb7b13f1138b3661672f2be5de8051ceb6860c375cd70bece"
BASE = f"https://huggingface.co/amarck/Ming-Image-0.2-Design-MLX/resolve/{REVISION}/"


def private_dir(path):
    path.mkdir(mode=0o700, exist_ok=True)
    info = path.lstat()
    if not stat.S_ISDIR(info.st_mode) or info.st_mode & 0o022 or info.st_uid != os.getuid():
        raise ValueError("unsafe router directory: " + str(path))
    return path


def install_lock(path):
    fd = os.open(path, os.O_RDWR | os.O_CREAT | os.O_NOFOLLOW, 0o600)
    lock = os.fdopen(fd, "rb+")
    info = os.fstat(fd)
    if not stat.S_ISREG(info.st_mode) or info.st_nlink != 1 or info.st_uid != os.getuid():
        lock.close()
        raise ValueError("unsafe installation lock")
    fcntl.flock(fd, fcntl.LOCK_EX)
    return lock


def sha256(path):
    digest = hashlib.sha256()
    with path.open("rb") as stream:
        for chunk in iter(lambda: stream.read(4 * 1024 * 1024), b""):
            digest.update(chunk)
    return digest.hexdigest()


def install(home):
    if platform.system() != "Darwin" or platform.machine() != "arm64" or sys.version_info[:2] != (3, 14):
        raise SystemExit("Use native arm64 Python 3.14 on Apple Silicon macOS.")
    if not home.is_absolute() or home.is_symlink():
        raise SystemExit("Router home must be a trusted absolute directory.")
    os.umask(0o077)
    home.mkdir(mode=0o700, parents=True, exist_ok=True)
    media = private_dir(private_dir(home.resolve()) / "media")
    lock = install_lock(media / ".install.lock")
    # Existing queued jobs finish on their verified installation first.
    worker_lock = install_lock(media / ".worker.lock")
    (media / "ming.ready").unlink(missing_ok=True)
    snapshot = private_dir(private_dir(media / "ming") / REVISION)

    def fetch(item):
        name, expected = item
        rel = Path(name)
        if rel.is_absolute() or ".." in rel.parts:
            raise ValueError("invalid manifest path")
        path = snapshot / rel
        if path.resolve() != path or (path.exists() and not path.is_file()):
            raise ValueError("unsafe snapshot path")
        if path.exists() and sha256(path) == expected:
            return
        path.parent.mkdir(parents=True, exist_ok=True)
        temp = path.with_name(path.name + ".partial")
        if temp.is_symlink() or (temp.exists() and (not temp.is_file() or temp.stat().st_nlink != 1)):
            raise ValueError("unsafe temporary file")
        for attempt in range(2):
            result = subprocess.run(["curl", "-qfsSL", "--proto", "=https", "--proto-redir", "=https",
                                     "--retry", "4", "--connect-timeout", "20", "-C", "-", "-o",
                                     str(temp), BASE + rel.as_posix() + "?download=true"])
            if result.returncode == 0 and sha256(temp) == expected:
                os.replace(temp, path)
                print("Verified", name, flush=True)
                return
            if result.returncode not in (0, 33):
                result.check_returncode()  # keep partial transfer for the next invocation
            temp.unlink(missing_ok=True)
        raise ValueError("checksum or range failure for " + name)

    fetch(("SHA256SUMS", CHECKSUMS))
    manifest = [(name, digest) for digest, name in
                (line.split(maxsplit=1) for line in (snapshot / "SHA256SUMS").read_text().splitlines())]
    with concurrent.futures.ThreadPoolExecutor(5) as pool:
        list(pool.map(fetch, manifest))

    install_runtime(media, "ming", REVISION)
    print(f"Installed Ming worker and verified weights in {snapshot}.")
    worker_lock.close()
    lock.close()


def install_runtime(media, family, revision):
    """Install a private venv and operating-system sandbox for fixed worker code."""
    if family not in ("ming", "flux3"):
        raise ValueError("unknown image worker family")
    scripts = Path(__file__).resolve().parent
    venv = media / ("venv" if family == "ming" else "flux3-venv")
    tempdir = private_dir(media / ("tmp" if family == "ming" else "flux3-tmp"))
    pip_cache = private_dir(private_dir(media / "cache") / "pip")
    env = dict(os.environ, TMPDIR=str(tempdir), HOME=str(media), PIP_CONFIG_FILE=os.devnull)
    if venv.is_symlink():
        raise ValueError("refusing a linked worker environment")
    if not venv.exists():
        subprocess.run([sys.executable, "-m", "venv", "--copies", str(venv)], env=env, check=True)
    interpreter = private_dir(private_dir(venv) / "bin") / "python"
    if interpreter.is_symlink() or not interpreter.is_file():
        raise ValueError("expected the copied router Python interpreter")
    python = str(interpreter)
    subprocess.run([python, "-I", "-m", "pip", "--isolated", "install", "--disable-pip-version-check",
                    "--cache-dir", str(pip_cache), "--only-binary=:all:", "--no-deps", "--require-hashes",
                    "--force-reinstall",
                    "-r", str(scripts / f"{family}-requirements.txt")], env=env, check=True)
    subprocess.run([python, "-I", "-m", "pip", "check"], env=env, check=True)
    worker_env = {"PATH": "/usr/bin:/bin", "HOME": str(media), "TMPDIR": str(tempdir),
                  "HF_HUB_OFFLINE": "1", "TOKENIZERS_PARALLELISM": "false"}
    profile = subprocess.check_output([python, "-I", "-B", str(scripts / "ming-sandbox.py"),
                                       str(media), revision, family], env=worker_env)
    # The canary occupies an ungranted sibling of the weights, scratch and
    # Python environment. The worker cannot list, read or write this workspace.
    probe = """import errno, socket, sys
from pathlib import Path
import mlx.core as mx
from PIL import Image
import tokenizers
assert mx.default_device() == mx.Device(mx.gpu)
assert mx.array([1]).item() == 1
assert socket.socket().connect_ex(('127.0.0.1', 9)) in (errno.EPERM, errno.EACCES)
f = Path(sys.argv[1])
for operation in (f.read_bytes, lambda: list(f.parent.iterdir()), lambda: f.write_bytes(b'x')):
    try:
        operation()
    except PermissionError:
        continue
    raise RuntimeError('worker filesystem confinement failed')
"""
    with tempfile.TemporaryDirectory(dir=media) as workspace:
        canary = Path(workspace) / "private"
        canary.write_bytes(b"test")
        subprocess.run(["/usr/bin/sandbox-exec", "-p", profile.decode(), python, "-I", "-B",
                        "-c", probe, str(canary)], env=worker_env, check=True)
    if family == "flux3":
        # Validate the pinned runner can load all three components with the
        # production sandbox and absolute snapshot before publishing readiness.
        load = "from flux3_mlx.pipeline import Pipeline; import sys; Pipeline(sys.argv[1])"
        subprocess.run(["/usr/bin/sandbox-exec", "-p", profile.decode(), python, "-I", "-B",
                        "-c", load, str(media / family / revision)], env=worker_env, check=True, timeout=180)
    for dest, data in [(media / f"{family}.sb", profile),
                       (media / f"{family}-worker.py", (scripts / f"{family}-worker.py").read_bytes()),
                       (media / f"{family}.ready", (revision + "\n").encode())]:
        with tempfile.NamedTemporaryFile(dir=media, delete=False) as tmp:
            tmp.write(data)
        os.replace(tmp.name, dest)


if __name__ == "__main__":
    install(Path(os.environ.get("HARNESS_ROUTER_HOME", Path.home() / ".harness-router")).absolute())
