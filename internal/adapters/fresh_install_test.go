package adapters

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/ryanhelms/harness-router/internal/service"
)

// With no policy yet, print-env reports the provider-first default rather
// than a read error, and detect does not need a policy.
func TestFreshInstallPrintEnvAndDetect(t *testing.T) {
	home := t.TempDir()
	t.Setenv("PATH", t.TempDir())
	ensure := func(context.Context) (service.Runtime, error) {
		t.Fatal("a fresh install started the router")
		return service.Runtime{}, nil
	}
	var out bytes.Buffer
	err := Command(context.Background(), []string{"print-env", "chat", "--harness", "unknown", "--cwd", home}, home, ensure, &out)
	if err == nil || !strings.Contains(err.Error(), "provider-first uses the native harness session") {
		t.Fatalf("fresh print-env = %v", err)
	}
	if err := Command(context.Background(), []string{"detect"}, home, ensure, &out); err != nil {
		t.Fatalf("fresh detect = %v", err)
	}
}
