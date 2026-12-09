# Local image jobs

The `mlx/ming` backend renders square PNG images on an Apple Silicon Mac. The worker uses the MIT-licensed Ming-Image-0.2-Design checkpoint, its independent MLX port, and a local tokenizer. It supports text-to-image at 1024 × 1024 and 2048 × 2048, with 12 denoising steps. The default is 1024 × 1024. [Upstream model and license](https://github.com/inclusionAI/Ming-Image) · [Pinned MLX port](https://huggingface.co/amarck/Ming-Image-0.2-Design-MLX/tree/167212531758b9eabe443fdddc548c11d2281e22)

FLUX 3 Image Klein is available as `mlx/flux3-klein` on Apple Silicon. The independent 8-bit MLX checkpoint uses the distilled FLUX 3 Image Klein release. Its published license permits noncommercial use and provides a limited commercial-output exception for qualifying users. [Black Forest Labs license](https://huggingface.co/black-forest-labs/flux-3-image-klein/blob/main/LICENSE.md) · [Pinned MLX checkpoint](https://huggingface.co/VisualInference/FLUX-3-Image-Klein-MLX-8bit/tree/4e3428b948f1c5f4ce8c5f69c776e34e237792d5)

## Install and select FLUX 3 Image Klein

Use native arm64 Python 3.14 on macOS. From the plugin or installed skill directory, run `python3.14 scripts/install-flux3.py`. The installer downloads and verifies the pinned 8-bit weights and sets up a local MLX worker in the router home. Allow space for the approximately 10 GB checkpoint and the installation cache. The FLUX worker runs with the same network and filesystem isolation as the Ming worker.

After installing the desired worker and verifying decision setup, select its model for the global Image generation work type. Workspace overrides take precedence.

```sh
harness-router enable-images --model flux3
harness-router reload
```

Use `harness-router enable-images --model ming` to select Ming again. Each image request still goes through the configured decision model before the router creates a job.

## Install the Ming worker

Use native arm64 Python 3.14 and allow 35 GB of free disk space for the model, virtual environment and installation cache. The MLX model card specifies 32 GB of unified memory for 1024 × 1024 and recommends 48 GB for 2048 × 2048. [MLX hardware guidance](https://huggingface.co/amarck/Ming-Image-0.2-Design-MLX)

From the plugin or installed skill directory, run the installer.

```sh
python3.14 scripts/install-ming.py
```

The installer uses the router's `HARNESS_ROUTER_HOME`, defaulting to `~/.harness-router`. It downloads the public checkpoint from Hugging Face at revision `167212531758b9eabe443fdddc548c11d2281e22`, verifies the pinned checksum list and every listed file, and installs hash-pinned Python wheels in `media/venv`. An interrupted installation can resume. The ready marker is published after verification and a local Metal execution check. The model files, caches and helper stay under `media/`. A sandboxed process receives literal prompts on stdin and returns framed PNGs. The router keeps one pipeline warm for up to 45 seconds of idle time. Changing models or workspaces, or canceling active inference, releases that process. Model downloads occur during installation.

The macOS sandbox denies network connections and grants file reads for the pinned weights, worker, Python environment, standard library and supporting system libraries. Its writable files are confined to router-managed scratch space. The installer checks the GPU, socket restrictions and denied reads, writes and directory listings against a private test workspace. The Go daemon writes the returned PNG to the authorized workspace.

Complete the router's decision-model setup, then run `harness-router enable-images` followed by `harness-router reload` to register the model and global starter work type. In the dashboard’s **Work types** editor you can change its examples, disable it, or override it in the current workspace. The decision model classifies eligible prompts before generation. A configured remote voter can receive an ordinary prompt for classification. Private prompts require a local voter. Use a supported native harness from the workspace where the output should be saved.

## Job receipts and output

The harness returns a job receipt after the router accepts an image request. Open its dashboard link to see the status and, after completion, the image. The queue processes one job at a time and accepts three additional waiting jobs. FLUX jobs at 2048 × 2048 have a 15-minute render timeout. Other image jobs have a five-minute timeout. The PNG is a private file named `harness-image-<job-id>.png` directly in the submitting workspace. An existing file at that name causes the job to fail.

The router retains job status, generation options, timestamps and a content hash in its private home. Prompts stay in memory. Repeating the same submission ID with identical inputs returns the existing receipt. After an interrupted job, submitting a fresh image turn starts a new job. The workspace that submitted a job can read its status and verified artifact through the dashboard.

## Reproduce the local check

From a source checkout with the worker installed, run the opt-in hardware test.

```sh
HARNESS_ROUTER_VERIFY_MING="$HOME/.harness-router" go test ./internal/plugins/private/images/media -run '^TestRealMingImages$' -v -count=1 -timeout=18m
```

The test submits a still-life photograph, paper-cut illustration and typographic poster through the real queue. It reopens each PNG through the scoped artifact reader and records its fixed test prompt, dimensions, timing and MLX peak memory beside the three images in a fresh `media/verification/ming-*` directory.

On December 8, 2026, the Apple M5 Max with 128 GiB of unified memory and macOS 26.6 produced these results. Each row includes a separate worker launch, model loading, inference, PNG publication and reopening the verified artifact.

| Fixture | PNG dimensions | Queue to verified PNG | Peak MLX memory |
| --- | --- | ---: | ---: |
| Ceramic teapot photograph | 1024 × 1024 | 28.09 s | 18.89 GiB |
| Paper-cut fox illustration | 2048 × 2048 | 130.03 s | 24.41 GiB |
| Two-line poster | 1024 × 1024 | 33.80 s | 18.90 GiB |

Apple Vision recognized the poster's two lines as `MAKE ROOM` and `FOR ART`. These timings represent one run per prompt.


## Job history and worker fallback

An image work type can list several compatible workers. The router keeps their order, including any winning model preference. If generation fails or returns an invalid PNG before publication, the next eligible worker receives the same prompt, seed and dimensions. The receipt keeps its job ID and records `model` and `attempts`. After publication begins, the artifact digest supports recovery.

Workspace owners can cancel a queued or running job from the authenticated dashboard. To retry a failed or canceled job, supply the original prompt and a new idempotency key. The replacement records `retry_of`. Repeating those inputs returns the same replacement. The router stores a fingerprint of the prompt. A shareable receipt grants read access to its one result.

`GET /api/jobs?limit=50` returns an exact-workspace page ordered by creation time and ID. Send the opaque `next` value as `after` to continue. The first listing after upgrade indexes older JSON receipts. Subsequent pages seek the SQLite creation-time index.

A trusted Go worker can implement `media.WorkerBackend` and register with `media.RegisterWorker` using a version-1 capability descriptor, model ID, wire protocol, wire model and supported square sizes. The catalog exposes the descriptor through `config get`. The built-in MLX adapters require Apple Silicon macOS and a verified local installation.

On December 8, 2026, five sandboxed FLUX 3 Klein renders at 1024 × 1024 took 143.353 seconds in five fresh processes and 137.265 seconds in a single process, including its first load. The corresponding medians were 28.747 and 27.421 seconds. Both batches reached 13.29 GiB of MLX memory during rendering. The batches used one prompt with the same five seeds, on this Mac, with cold runs first. To exercise five renders through the complete Go queue, run `HARNESS_ROUTER_WARM_IMAGE_LIVE=1 go test ./internal/plugins/private/images/media -run '^TestWarmImageSamples$' -count=1 -v` from the plugin checkout.

A separate run through the Go queue submitted and reopened five verified 1024 × 1024 FLUX PNGs in one worker process. The end-to-end times were 26.248, 22.809, 21.975, 26.507 and 29.283 seconds. The median was 26.248 seconds.
