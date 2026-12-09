package operation

import (
	"errors"
	"fmt"
	"testing"
)

// Each operation error code maps to the HTTP status the jobs operation
// answered with before it moved into the images plugin. An unknown code
// is a bad request.
func TestStatus(t *testing.T) {
	for code, want := range map[string]int{
		NotFound: 404, Conflict: 409, QueueFull: 429, Unavailable: 503, Invalid: 400, "other": 400, "": 400,
	} {
		if got := Status(code); got != want {
			t.Errorf("Status(%q) = %d, want %d", code, got, want)
		}
	}
}

// jobs stays a statically known group, so the CLI accepts it in its own
// process, but a plugin serves it: images.
func TestJobsIsPluginServed(t *testing.T) {
	for _, a := range []string{"list", "get", "cancel", "retry"} {
		if !Known("jobs", a) {
			t.Fatalf("jobs %s is not known", a)
		}
	}
	if p, ok := Plugin("jobs"); !ok || p != "images" {
		t.Fatalf("Plugin(jobs) = %q, %v", p, ok)
	}
	if Builtin("jobs") {
		t.Fatal("the kernel serves jobs")
	}
	for _, g := range []string{"harness", "session", "fanout", "stats"} {
		if !Builtin(g) {
			t.Fatalf("the kernel does not serve %s", g)
		}
		if _, ok := Plugin(g); ok {
			t.Fatalf("a plugin serves %s", g)
		}
	}
	if Builtin("images") || Known("images", "list") {
		t.Fatal("an unknown group is known")
	}
	if _, ok := Plugin("images"); ok {
		t.Fatal("an unknown group has a plugin")
	}
}

// An Error keeps its message as its text, also when wrapped.
func TestError(t *testing.T) {
	err := fmt.Errorf("wrapped: %w", &Error{Code: QueueFull, Message: "local image queue is full"})
	var e *Error
	if !errors.As(err, &e) || e.Code != QueueFull || e.Error() != "local image queue is full" {
		t.Fatalf("errors.As = %+v", e)
	}
}
