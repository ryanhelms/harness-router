// Package bundle contains portable assets shared by the binary and plugin.
package bundle

import (
	"embed"
	"encoding/json"
)

//go:embed package.json
var packageMetadata []byte

// PackageVersion is shared by the binary, its daemon, and release packaging.
func PackageVersion() string {
	var p struct{ Version string }
	if err := json.Unmarshal(packageMetadata, &p); err != nil || p.Version == "" {
		panic("invalid embedded package version")
	}
	return p.Version
}

//go:embed assets/decision-eval-prompts.jsonl
var Eval []byte

// Portable holds the setup skill and its offline support files.
//
//go:embed skills/harness-router scripts/ensure-binary.sh scripts/ensure-binary.ps1 scripts/calibrate.sh scripts/probe.sh scripts/connectivity.sh scripts/install-ming.py scripts/ming-worker.py scripts/ming-sandbox.py scripts/ming-requirements.txt references assets/decision-eval-prompts.jsonl
//go:embed scripts/install-flux3.py scripts/flux3-manifest.json scripts/flux3-worker.py scripts/flux3-requirements.txt
var Portable embed.FS
