// Package bundled contains the portable adapter manifests shipped in the binary.
package bundled

import "embed"

//go:embed *.yaml pi-provider.mjs
var Files embed.FS
