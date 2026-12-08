"""Offline FLUX 3 Image Klein text-to-image worker. Stdin JSON, stdout PNG."""

import contextlib
import json
import os
from pathlib import Path
import signal
import sys
import time

REVISION = "4e3428b948f1c5f4ce8c5f69c776e34e237792d5"


def load_pipeline():
    from flux3_mlx.pipeline import Pipeline
    return Pipeline(Path(__file__).resolve().parent / "flux3" / REVISION, low_memory=False)


def render(pipe, request):
    prompt, size, seed = request["prompt"], request["size"], request["seed"]
    if not isinstance(prompt, str) or not prompt.strip() or "\x00" in prompt or len(prompt.encode()) > 12288:
        raise ValueError("invalid prompt")
    if type(size) is not int or size not in (1024, 2048) or type(seed) is not int or not 0 <= seed < 2**32:
        raise ValueError("invalid image settings")
    return pipe.generate(prompt, [], size, size, steps=16, seed=seed)


def main():
    payload = sys.stdin.buffer.read(96 * 1024 + 1)
    if len(payload) > 96 * 1024:
        raise ValueError("image request is too large")
    request = json.loads(payload)
    signal.alarm(900 if request["size"] == 2048 else 300)
    with contextlib.redirect_stdout(sys.stderr):
        import mlx.core as mx
        start = time.monotonic()
        mx.reset_peak_memory()
        image = render(load_pipeline(), request)
    image.save(sys.stdout.buffer, format="PNG")
    if os.environ.get("FLUX3_MEASURE") == "1":
        print(json.dumps({"seconds": round(time.monotonic() - start, 3),
                          "mlx_peak_bytes": mx.get_peak_memory()}), file=sys.stderr)


if __name__ == "__main__":
    main()
