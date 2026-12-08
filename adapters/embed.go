// Package bundled contains the portable adapter manifests shipped in the binary.
package bundled

import "embed"

//go:embed *.yaml *.mjs native-hook.cjs
var Files embed.FS
