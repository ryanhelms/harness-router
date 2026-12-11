package router

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/ryanhelms/harness-router/internal/config"
	"github.com/ryanhelms/harness-router/internal/ir"
	"github.com/ryanhelms/harness-router/internal/spi"
)

func TestDLPZeroProviderFallback(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HARNESS_SPI_HOME", filepath.Join(dir, "spi-empty"))

	c := config.Defaults()
	c.RoutingMode = "tier_first"
	e := New(classify(func(context.Context, config.Model, string, string) (string, error) {
		return `{"tier":"coding","confidence":0.9,"reason":"Code request"}`, nil
	}))

	rSecret, err := ir.Parse("responses", []byte(`{"input":"password=example_secret"}`), "codex", dir, dir)
	if err != nil {
		t.Fatal(err)
	}
	dSecret := e.Route(context.Background(), c, rSecret)
	if !dSecret.Private || dSecret.Tier != "private" {
		t.Fatalf("expected fallback local secret match to mark private, got %+v", dSecret)
	}

	rClean, err := ir.Parse("responses", []byte(`{"input":"CUSTOM_CORP_SECRET_123"}`), "codex", dir, dir)
	if err != nil {
		t.Fatal(err)
	}
	dClean := e.Route(context.Background(), c, rClean)
	if dClean.Private {
		t.Fatalf("expected unknown custom marker to remain non-private with zero DLP providers, got %+v", dClean)
	}
}

func TestDLPSwappedMockProvidersAndFailClosedSafety(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell mock provider test")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	spiHome := filepath.Join(dir, "spi")
	t.Setenv("HARNESS_SPI_HOME", spiHome)

	writeDLPMock := func(name, needle string) string {
		p := filepath.Join(dir, name+".sh")
		body := `#!/bin/sh
read -r line
case "$line" in
  *"` + needle + `"*)
    printf '{"spi":"0.2","id":"1","ok":true,"provider":"` + name + `","result":{"decision":"deny","clean":false,"findings":[{"ruleId":"custom-1","category":"secret","severity":"high","message":"matched ` + needle + `"}],"findingCount":1,"reason":"matched custom secret","provider":"` + name + `"}}\n'
    ;;
  *)
    printf '{"spi":"0.2","id":"1","ok":true,"provider":"` + name + `","result":{"decision":"allow","clean":true,"findings":[],"findingCount":0,"provider":"` + name + `"}}\n'
    ;;
esac
`
		if err := os.WriteFile(p, []byte(body), 0700); err != nil {
			t.Fatal(err)
		}
		return p
	}

	corpExec := writeDLPMock("mock-corp-dlp", "CUSTOM_CORP_SECRET_123")
	betaExec := writeDLPMock("mock-beta-dlp", "BETA_SECRET_999")
	crashExec := filepath.Join(dir, "mock-crash-dlp.sh")
	if err := os.WriteFile(crashExec, []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}

	provDir := filepath.Join(spiHome, "contracts", "dlp-sanitizer@0.1", "providers")
	if err := spi.WriteJSONAtomic(filepath.Join(provDir, "mock-corp-dlp.json"), spi.ProviderDescriptor{
		SPIVersion: spi.Version, Contract: spi.ContractDlpSanitizer, ContractVersion: "0.1.0",
		ID: "mock-corp-dlp", Priority: 200, Features: []string{"scan-payload", "redact-payload"},
		Transport: spi.TransportExec, Exec: &spi.ExecTransportConfig{Command: corpExec},
	}); err != nil {
		t.Fatal(err)
	}

	c := config.Defaults()
	c.RoutingMode = "tier_first"
	e := New(classify(func(context.Context, config.Model, string, string) (string, error) {
		return `{"tier":"coding","confidence":0.9,"reason":"Code request"}`, nil
	}))

	rCorp, _ := ir.Parse("responses", []byte(`{"input":"send CUSTOM_CORP_SECRET_123 to cloud"}`), "codex", dir, dir)
	if d := e.Route(context.Background(), c, rCorp); !d.Private || d.Tier != "private" {
		t.Fatalf("expected mock-corp-dlp to flag CUSTOM_CORP_SECRET_123 as private, got %+v", d)
	}
	rNormal, _ := ir.Parse("responses", []byte(`{"input":"hello world"}`), "codex", dir, dir)
	if d := e.Route(context.Background(), c, rNormal); d.Private {
		t.Fatalf("expected clean prompt to pass mock-corp-dlp, got %+v", d)
	}

	// Swap to mock-beta-dlp via bindings.json (disabling mock-corp-dlp so pipeline runs only beta)
	if err := spi.WriteJSONAtomic(filepath.Join(provDir, "mock-beta-dlp.json"), spi.ProviderDescriptor{
		SPIVersion: spi.Version, Contract: spi.ContractDlpSanitizer, ContractVersion: "0.1.0",
		ID: "mock-beta-dlp", Priority: 100, Features: []string{"scan-payload", "redact-payload"},
		Transport: spi.TransportExec, Exec: &spi.ExecTransportConfig{Command: betaExec},
	}); err != nil {
		t.Fatal(err)
	}
	if err := spi.WriteJSONAtomic(filepath.Join(spiHome, "bindings.json"), spi.UserBindingsFile{
		SPIVersion: spi.Version,
		Contracts: map[string]spi.UserContractBinding{
			spi.ContractDlpSanitizer: {Disabled: []string{"mock-corp-dlp"}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if d := e.Route(context.Background(), c, rCorp); d.Private {
		t.Fatalf("expected swapped mock-beta-dlp not to flag CUSTOM_CORP_SECRET_123, got %+v", d)
	}
	rBeta, _ := ir.Parse("responses", []byte(`{"input":"send BETA_SECRET_999"}`), "codex", dir, dir)
	if d := e.Route(context.Background(), c, rBeta); !d.Private || d.Tier != "private" {
		t.Fatalf("expected swapped mock-beta-dlp to flag BETA_SECRET_999, got %+v", d)
	}

	// Verify fail-closed behavior when a registered DLP provider crashes.
	if err := spi.WriteJSONAtomic(filepath.Join(provDir, "mock-crash-dlp.json"), spi.ProviderDescriptor{
		SPIVersion: spi.Version, Contract: spi.ContractDlpSanitizer, ContractVersion: "0.1.0",
		ID: "mock-crash-dlp", Priority: 300, Features: []string{"scan-payload", "redact-payload"},
		Transport: spi.TransportExec, Exec: &spi.ExecTransportConfig{Command: crashExec},
	}); err != nil {
		t.Fatal(err)
	}
	if d := e.Route(context.Background(), c, rNormal); !d.Private || d.Tier != "private" {
		t.Fatalf("expected crashing dlp-sanitizer@0.1 stage to fail closed as private, got %+v", d)
	}
}
