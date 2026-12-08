package buildinfo

import (
	"slices"
	"strings"
	"testing"
)

func TestNegotiatedIdentityAndMixedBinaries(t *testing.T) {
	cli := Current()
	if cli.Version == "" || !validPin(cli.Digest) || cli.Protocol == 0 || cli.Target == "" || cli.Source == "" || len(cli.Features) == 0 {
		t.Fatalf("missing build identity: %+v", cli)
	}
	if v := Compare(cli, &cli, cli.Digest); len(v) != 0 {
		t.Fatal(v)
	}
	mismatched := cli
	mismatched.Protocol--
	mismatched.Digest = strings.Repeat("0", 64)
	mismatched.Features = nil
	problems := Compare(cli, &mismatched, mismatched.Digest)
	for _, s := range []string{"plugin checksum does not match the CLI", "CLI and daemon protocols differ", "CLI and daemon builds differ", "daemon missing managed-sessions"} {
		if !slices.Contains(problems, s) {
			t.Fatal(problems)
		}
	}
	if issues := Compare(cli, nil, ""); len(issues) != 1 || !strings.Contains(issues[0], "predates") {
		t.Fatal(issues)
	}
	t.Setenv("HARNESS_ROUTER_MCP_PIN", cli.Digest)
	t.Setenv("HARNESS_ROUTER_WRAPPER_PIN", "")
	if pin := WrapperPin(); pin != cli.Digest {
		t.Fatal("MCP build pin unavailable")
	}
}
