"""Framed local worker protocol v1. Only bundled adapter source runs here."""
import contextlib
import io
import json
import os
import signal
import sys
import time

adapter = {"__name__": "harness_worker", "__file__": sys.argv[2]}
exec(compile(sys.argv[1], "<bundled-image-adapter>", "exec"), adapter)
pipeline = None
while True:
    signal.alarm(90)
    line = sys.stdin.buffer.readline(96 * 1024 + 1)
    if not line:
        break
    try:
        if len(line) > 96 * 1024 or not line.endswith(b"\n"):
            raise ValueError("invalid request")
        request = json.loads(line)
        signal.alarm(900 if request["size"] == 2048 else 300)
        with contextlib.redirect_stdout(sys.stderr):
            start = time.monotonic()
            if pipeline is None:
                pipeline = adapter["load_pipeline"]()
            import mlx.core as mx
            mx.reset_peak_memory()
            image = adapter["render"](pipeline, request)
            png = io.BytesIO()
            image.save(png, format="PNG")
        size = png.tell()
        if size <= 0 or size > 24 * 1024 * 1024:
            raise ValueError("invalid image payload")
        header = {"v": 1, "length": size, "seconds": time.monotonic() - start,
                  "peak_bytes": mx.get_peak_memory()}
        sys.stdout.buffer.write(json.dumps(header).encode("ascii") + b"\n")
        sys.stdout.buffer.write(png.getbuffer())
        sys.stdout.buffer.flush()
        del image, png, request, line
    except Exception:
        sys.stdout.buffer.write(b'{"v":1,"length":0}\n')
        sys.stdout.buffer.flush()
        sys.exit(1)
