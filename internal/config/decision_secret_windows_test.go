//go:build windows

package config

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func TestDecisionStoreRejectsPermissiveWindowsACL(t *testing.T) {
	home := t.TempDir()
	secret, err := NewDecisionSecret(home, Model{URL: "https://fixture.invalid", Model: "one", Protocol: "systemone"}, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	if err = secret.Persist(); err != nil {
		t.Fatal(err)
	}
	if _, err = ModelCredential(context.Background(), home, secret.Model()); err != nil {
		t.Fatal("could not read owner-private credential", err)
	}
	dir := filepath.Join(home, "decision-credentials")
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatal("expected one credential file", err)
	}
	name := filepath.Join(dir, entries[0].Name())
	sd, err := windows.SecurityDescriptorFromString("D:P(A;;FA;;;WD)")
	if err != nil {
		t.Fatal(err)
	}
	acl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err = windows.SetNamedSecurityInfo(name, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil); err != nil {
		t.Fatal(err)
	}
	if _, err = ModelCredential(context.Background(), home, secret.Model()); err == nil {
		t.Fatal("accepted a credential readable by everyone")
	}
}
