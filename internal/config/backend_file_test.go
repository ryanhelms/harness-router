package config_test

import (
	"testing"

	"github.com/ryanhelms/harness-router/internal/config"
	"github.com/ryanhelms/harness-router/internal/config/backendtest"
)

func TestFileBackendContract(t *testing.T) {
	backendtest.Run(t, backendtest.Files(config.FileBackend))
}
