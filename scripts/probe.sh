#!/bin/sh
set -eu
root=$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd -P)
printf 'System: %s %s\n' "$(uname -s)" "$(uname -m)"
for executable in go ollama lms llama-server vllm; do
    if path=$(command -v "$executable"); then printf '%s: %s\n' "$executable" "$path"; fi
done
if command -v go >/dev/null 2>&1; then go version; fi
router=$("$root/scripts/ensure-binary.sh")
exec "$router" detect
