// Package sdk is a boundary-test fixture: sdk/go importing the router.
// TestImportBoundarySDK must reject it.
package sdk

import _ "github.com/ryanhelms/harness-router/internal/router"
