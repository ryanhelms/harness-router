#!/bin/sh
set -eu
root=$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd -P)
router=$("$root/scripts/ensure-binary.sh")
"$router" eval-router
exec "$router" test-route "Trace the cause of a race between two goroutines."
