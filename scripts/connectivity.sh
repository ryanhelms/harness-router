#!/bin/sh
set -eu
root=$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd -P)
router=$("$root/scripts/ensure-binary.sh")
"$router" status
exec "$router" doctor "$@"
