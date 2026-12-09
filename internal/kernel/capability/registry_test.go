package capability

import (
	"errors"
	"testing"
)

func TestRegisterTwiceFails(t *testing.T) {
	r := New[string]("text.generate")
	if err := r.Register("image.generate", "image"); err != nil {
		t.Fatal(err)
	}
	if err := r.Register("image.generate", "other"); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("second register returned %v, want ErrDuplicate", err)
	}
	if got, ok := r.Lookup("image.generate"); !ok || got != "image" {
		t.Fatalf("duplicate replaced the first executor: %q %v", got, ok)
	}
}

func TestRegisterRejectsEmptyName(t *testing.T) {
	if err := New[string]("text.generate").Register("", "x"); !errors.Is(err, ErrName) {
		t.Fatalf("empty name returned %v, want ErrName", err)
	}
}

func TestEmptyCapabilityIsText(t *testing.T) {
	r := New[string]("text.generate")
	if _, ok := r.Lookup(""); ok {
		t.Fatal("empty capability resolved before text was registered")
	}
	if err := r.Register("text.generate", "text"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"", "text.generate"} {
		if got, ok := r.Lookup(name); !ok || got != "text" {
			t.Fatalf("Lookup(%q) = %q %v, want text", name, got, ok)
		}
	}
}

func TestUnknownCapabilityIsNotFound(t *testing.T) {
	r := New[string]("text.generate")
	_ = r.Register("text.generate", "text")
	if got, ok := r.Lookup("audio.transcribe"); ok || got != "" {
		t.Fatalf("unknown capability resolved to %q", got)
	}
}

func TestNilRegistryFindsNothing(t *testing.T) {
	var r *Registry[string]
	if got, ok := r.Lookup(""); ok || got != "" {
		t.Fatalf("nil registry returned %q %v", got, ok)
	}
	if err := r.Register("text.generate", "text"); !errors.Is(err, ErrNil) {
		t.Fatalf("nil register returned %v, want ErrNil", err)
	}
}
