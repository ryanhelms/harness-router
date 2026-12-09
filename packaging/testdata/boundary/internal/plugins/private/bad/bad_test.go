// Package bad is a boundary-test fixture: a plugin test file that imports
// the kernel configuration. TestImportBoundaryPlugins must reject it.
package bad

import (
	"testing"

	"github.com/ryanhelms/harness-router/internal/config"
)

func TestBad(t *testing.T) { _ = config.ImageGeneration }
