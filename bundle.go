// Package bundle contains portable assets shared by the binary and plugin.
package bundle

import "embed"

//go:embed assets/decision-eval-prompts.jsonl
var Eval []byte

// Portable holds the setup skill and its offline support files.
//
//go:embed skills/harness-router scripts/ensure-binary.sh scripts/ensure-binary.ps1 scripts/calibrate.sh scripts/probe.sh scripts/connectivity.sh references assets/decision-eval-prompts.jsonl
var Portable embed.FS
