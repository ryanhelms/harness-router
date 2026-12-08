"""Build a macOS sandbox profile for the verified venv's actual runtime."""

import ctypes
import json
from pathlib import Path
import ssl  # Load the interpreter's TLS dylibs before enumerating its dependencies.
import sys
import sysconfig

import mlx.core
import mlx.nn
import numpy
from PIL import Image
import tokenizers


def profile(media, revision, family="ming"):
    media = media.resolve()
    if family not in ("ming", "flux3"):
        raise ValueError("unsupported image worker family")
    venv = media / ("venv" if family == "ming" else "flux3-venv")
    scratch = media / ("tmp" if family == "ming" else "flux3-tmp")
    # Only the Python stdlib is a directory grant outside managed/system
    # paths. Native libraries elsewhere (e.g. Homebrew) get exact-file grants.
    trees = {venv, media / family / revision, scratch,
             Path(sysconfig.get_path("stdlib")).resolve(), Path("/System/Library"),
             Path("/usr/lib"), Path("/usr/share"), Path("/Library/Apple"),
             Path("/private/var/db/dyld")}
    files = {media / f"{family}-worker.py", Path("/dev/null"), Path("/dev/random"),
             Path("/dev/urandom"), Path("/dev/zero"), Path("/private/etc/localtime")}
    if Path("/") in trees or not Path(sysconfig.get_path("stdlib")).name.startswith("python3."):
        raise ValueError("expected a versioned Python standard library")
    loader = ctypes.CDLL(None)
    loader._dyld_get_image_name.restype = ctypes.c_char_p
    for i in range(loader._dyld_image_count()):
        library = Path(loader._dyld_get_image_name(i).decode()).resolve()
        if not any(library.is_relative_to(tree) for tree in trees):
            files.add(library)
    ancestors = {p for value in trees | files for p in value.parents}

    def filters(kind, paths):
        return " ".join(f"({kind} {json.dumps(str(p), ensure_ascii=False)})" for p in sorted(paths))

    # dyld requires read-data on the root directory. Ancestors of exact
    # runtime paths need metadata access, not directory listing access.
    return "\n".join(["(version 1)", "(allow default)", "(deny network-inbound network-outbound)",
                      "(deny file-read* file-write*)", '(allow file-read-data (literal "/"))',
                      f"(allow file-read* {filters('subpath', trees)} {filters('literal', files)})",
                      f"(allow file-read-metadata {filters('literal', ancestors)})",
                      f"(allow file-write* {filters('subpath', [scratch])} (literal \"/dev/null\"))"])


if __name__ == "__main__":
    print(profile(Path(sys.argv[1]), sys.argv[2], *sys.argv[3:]))
