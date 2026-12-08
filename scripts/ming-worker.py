"""Private, offline Ming worker. Stdout is exactly one PNG; stdin is literal JSON."""

import contextlib
import json
import os
from pathlib import Path
import signal
import sys
import time

REVISION = "167212531758b9eabe443fdddc548c11d2281e22"


def load_pipeline():
    directory = Path(__file__).resolve().parent / "ming" / REVISION
    sys.path.insert(0, str(directory))
    from ming_mlx.pipeline import MingPipeline
    return MingPipeline.load(directory)


def render(pipe, request):
    prompt, size, seed = request["prompt"], request["size"], request["seed"]
    if not isinstance(prompt, str) or not prompt.strip() or "\x00" in prompt or len(prompt.encode()) > 12288:
        raise ValueError("invalid prompt")
    if type(size) is not int or size not in (1024, 2048) or type(seed) is not int or not 0 <= seed < 2**32:
        raise ValueError("invalid generation options")
    first, second = pipe.encode(prompt)
    pipe.release_encoder()
    latent = pipe.denoise(first, second, size, size, 12, seed)
    return pipe.to_pil(pipe.decode(latent))


def main():
    signal.alarm(300)
    payload = sys.stdin.buffer.read(96 * 1024 + 1)
    if len(payload) > 96 * 1024:
        raise ValueError("image request is too large")
    with contextlib.redirect_stdout(sys.stderr):
        start = time.monotonic()
        pipe = load_pipeline()
        import mlx.core as mx
        mx.reset_peak_memory()
        image = render(pipe, json.loads(payload))
    image.save(sys.stdout.buffer, format="PNG")
    if os.environ.get("MING_MEASURE") == "1":
        print(json.dumps({"seconds": round(time.monotonic() - start, 3),
                          "mlx_peak_bytes": mx.get_peak_memory()}), file=sys.stderr)


if __name__ == "__main__":
    main()
