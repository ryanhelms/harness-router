// Package router is a boundary-test fixture: a kernel test file that
// imports a plugin. TestImportBoundaryKernel must reject it.
package router

import (
	"testing"

	"github.com/ryanhelms/harness-router/internal/plugins/private/bad"
)

func TestBad(t *testing.T) { bad.TestBad(t) }
