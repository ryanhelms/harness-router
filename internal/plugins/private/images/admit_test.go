package images

import (
	"context"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/ryanhelms/harness-router/internal/plugins/private/images/media"
	"github.com/ryanhelms/harness-router/sdk/go/contract/generatev1"
)

const (
	bigID   = "test/admit-big"   // 1024 and 2048
	smallID = "test/admit-small" // 512 only
	thirdID = "test/admit-third" // 512 and 1024
)

type noBackend struct{}

func (noBackend) Ready(string) bool { return true }
func (noBackend) Render(context.Context, string, media.Request, io.Writer) error {
	return nil
}

var registerWorkers sync.Once

func testWorkers(t *testing.T) {
	t.Helper()
	registerWorkers.Do(func() {
		for _, w := range []media.WorkerCapability{
			{Version: 1, ID: bigID, Protocol: "admittest", WireModel: "test/big", SquareSizes: []int{1024, 2048}},
			{Version: 1, ID: smallID, Protocol: "admittest", WireModel: "test/small", SquareSizes: []int{512}},
			{Version: 1, ID: thirdID, Protocol: "admittest", WireModel: "test/third", SquareSizes: []int{512, 1024}},
		} {
			if err := media.RegisterWorker(w, noBackend{}); err != nil {
				t.Fatal(err)
			}
		}
	})
}

func admitRequest(prompt string, preview, matchedRule bool, candidates ...string) generatev1.AdmitRequest {
	req := generatev1.AdmitRequest{
		Facts:      generatev1.PromptFacts{Prompt: prompt, Preview: preview, MatchedRule: matchedRule},
		WorkType:   generatev1.WorkType{ID: "art", Capability: Capability},
		Candidates: []generatev1.ModelID{},
	}
	for _, c := range candidates {
		req.Candidates = append(req.Candidates, generatev1.ModelID(c))
	}
	return req
}

func ids(reply generatev1.AdmitReply) []string {
	var out []string
	for _, c := range reply.Candidates {
		out = append(out, string(c))
	}
	return out
}

func admit(t *testing.T, a Admitter, req generatev1.AdmitRequest) generatev1.AdmitReply {
	t.Helper()
	if err := req.Validate(); err != nil {
		t.Fatal(err)
	}
	reply, err := a.Admit(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if err := reply.Validate(); err != nil {
		t.Fatalf("invalid reply %+v: %v", reply, err)
	}
	return reply
}

func declined(r generatev1.AdmitReply) bool { return r.DeclineTurn != nil && *r.DeclineTurn }

// The size, preview and voter-gating cases of C2 Phase 1 and of the router
// tests this logic left (TestImageWorkTypesRejectUnsupportedAndMetaTasksBeforeVoting,
// TestWorkerPreviewRegistryAndOutputIntent).
func TestImagesAdmit(t *testing.T) {
	testWorkers(t)
	ready := Admitter{Ready: func(string) bool { return true }}

	t.Run("meta and unsupported prompts are never admitted", func(t *testing.T) {
		for _, prompt := range []string{"Write me a prompt to generate an image of a snowy cabin.", "Give me code to draw a fox.", "Explain how to create a poster.", "Implement a plotting library.", "Please draw a landscape-format poster in 16:9.", "Edit this image to make a poster.", "Draw a fox at 512x512.", "Render a fox with width 768.", "Generate an image with a transparent background.", "Draw a fox as an SVG.", "Make me three separate posters.", "Draw a fox at 2048x1024.", "Make a poster in Photoshop; use Photoshop to edit this file.", "Draw a fox at 1024x1024 then upscale to 2048x2048.", "Write code to generate thumbnails.", "Explain how image generation works.", "What is image generation?", "Write a Python script that generates thumbnail images.", "Draw a widescreen 16:9 landscape."} {
			if r := admit(t, ready, admitRequest(prompt, false, false, media.MingModelID)); len(r.Candidates) != 0 {
				t.Errorf("%q admitted: %+v", prompt, r)
			}
		}
	})

	t.Run("sizes", func(t *testing.T) {
		for _, tc := range []struct {
			prompt string
			size   int
		}{{"Draw a fox.", 1024}, {"Generate an image of a snowy cabin.", 1024}, {"Make me a logo.", 1024}, {"Paint a blue fox at 2048×2048.", 2048}, {"Illustrate a children's story.", 1024}, {"Draw a 2048 px fox.", 2048}} {
			r := admit(t, ready, admitRequest(tc.prompt, false, false, media.MingModelID))
			if !slices.Equal(ids(r), []string{media.MingModelID}) || r.Readiness == nil || *r.Readiness != generatev1.ReadinessReady || string(r.Extension) != `{"size":`+strconv.Itoa(tc.size)+`}` {
				t.Errorf("%q: %+v %s", tc.prompt, r, r.Extension)
			}
		}
	})

	t.Run("a size no candidate supports keeps none", func(t *testing.T) {
		if r := admit(t, ready, admitRequest("Draw a 2048 px fox.", false, false, smallID)); len(r.Candidates) != 0 || declined(r) {
			t.Fatalf("%+v", r)
		}
		r := admit(t, ready, admitRequest("Draw a 2048 px fox.", false, false, smallID, bigID))
		if !slices.Equal(ids(r), []string{bigID}) || string(r.Extension) != `{"size":2048}` {
			t.Fatalf("%+v %s", r, r.Extension)
		}
	})

	t.Run("the default size comes from the first candidate", func(t *testing.T) {
		r := admit(t, ready, admitRequest("Draw a fox.", false, false, smallID, bigID, thirdID))
		if !slices.Equal(ids(r), []string{smallID, thirdID}) || string(r.Extension) != `{"size":512}` {
			t.Fatalf("small first: %+v %s", r, r.Extension)
		}
		r = admit(t, ready, admitRequest("Draw a fox.", false, false, bigID, smallID, thirdID))
		if !slices.Equal(ids(r), []string{bigID, thirdID}) || string(r.Extension) != `{"size":1024}` {
			t.Fatalf("big first: %+v %s", r, r.Extension)
		}
		// Alone, each candidate supports its own default.
		for _, id := range []string{smallID, bigID, thirdID} {
			if r := admit(t, ready, admitRequest("Draw a fox.", false, false, id)); !slices.Equal(ids(r), []string{id}) {
				t.Fatalf("%s alone: %+v", id, r)
			}
		}
	})

	t.Run("readiness", func(t *testing.T) {
		notReady := Admitter{Ready: func(string) bool { return false }}
		for _, a := range []Admitter{notReady, {}} {
			if r := admit(t, a, admitRequest("Draw a blue fox.", false, false, media.MingModelID)); len(r.Candidates) != 0 || declined(r) || r.Extension != nil {
				t.Fatalf("unready worker admitted: %+v", r)
			}
		}
		only := Admitter{Ready: func(id string) bool { return id == thirdID }}
		if r := admit(t, only, admitRequest("Draw a 1024 px fox.", false, false, bigID, thirdID)); !slices.Equal(ids(r), []string{thirdID}) {
			t.Fatalf("%+v", r)
		}
	})

	t.Run("preview keeps candidates with unknown readiness", func(t *testing.T) {
		// A preview never checks workers, so a nil Ready is fine.
		r := admit(t, Admitter{}, admitRequest("Draw a blue fox.", true, false, media.MingModelID))
		if !slices.Equal(ids(r), []string{media.MingModelID}) || r.Readiness == nil || *r.Readiness != generatev1.ReadinessUnknown || string(r.Extension) != `{"worker_readiness":"unknown"}` {
			t.Fatalf("%+v %s", r, r.Extension)
		}
		if r := admit(t, Admitter{}, admitRequest("Write code to generate thumbnails.", true, false, media.MingModelID)); len(r.Candidates) != 0 || r.Extension != nil {
			t.Fatalf("coding preview admitted: %+v", r)
		}
		// Unregistered models are never admitted.
		if r := admit(t, Admitter{}, admitRequest("Draw a blue fox.", true, false, "test/unregistered")); len(r.Candidates) != 0 {
			t.Fatalf("unregistered model admitted: %+v", r)
		}
	})

	t.Run("a third-party worker with a rule", func(t *testing.T) {
		for _, tc := range []struct {
			p string
			n int
		}{{"Make a 1024 px logo legible at 32 px", 1024}, {"Design a 512 px logo", 512}, {"Draw a logo", 1024}} {
			p := admit(t, Admitter{}, admitRequest(tc.p, true, true, thirdID))
			if !slices.Equal(ids(p), []string{thirdID}) || *p.Readiness != generatev1.ReadinessUnknown {
				t.Errorf("preview %q: %+v", tc.p, p)
			}
			r := admit(t, ready, admitRequest(tc.p, false, true, thirdID))
			if !slices.Equal(ids(r), []string{thirdID}) || string(r.Extension) != `{"size":`+strconv.Itoa(tc.n)+`}` {
				t.Errorf("%q: %+v %s", tc.p, r, r.Extension)
			}
		}
		if r := admit(t, Admitter{}, admitRequest("Design a logo at 2048 px", true, true, thirdID)); len(r.Candidates) != 0 {
			t.Fatalf("unsupported worker size: %+v", r)
		}
	})

	t.Run("gating", func(t *testing.T) {
		// No image words: admitted only when a rule matched or the prompt is
		// one of the work type's examples.
		const prompt = "A fox in the snow"
		if r := admit(t, ready, admitRequest(prompt, false, false, media.MingModelID)); len(r.Candidates) != 0 {
			t.Fatalf("ungated prompt admitted: %+v", r)
		}
		if r := admit(t, ready, admitRequest(prompt, false, true, media.MingModelID)); len(r.Candidates) != 1 {
			t.Fatalf("rule-matched prompt refused: %+v", r)
		}
		req := admitRequest("  a FOX in the snow ", false, false, media.MingModelID)
		req.WorkType.PositiveExamples = []string{prompt}
		if r := admit(t, ready, req); len(r.Candidates) != 1 {
			t.Fatalf("example prompt refused: %+v", r)
		}
		// A meta prompt is refused even when a rule matched.
		if r := admit(t, ready, admitRequest("Explain how to draw a fox.", false, true, media.MingModelID)); len(r.Candidates) != 0 {
			t.Fatalf("meta prompt admitted: %+v", r)
		}
	})

	t.Run("declines", func(t *testing.T) {
		for _, prompt := range []string{"Draw a fox. " + strings.Repeat("x", maxPromptBytes), "Draw a fox.\x00", "Draw a fox at 2048x1024.", "Draw a fox as an SVG."} {
			// Declined even with no candidates left.
			if r := admit(t, ready, admitRequest(prompt, false, false)); !declined(r) || len(r.Candidates) != 0 {
				t.Errorf("%.40q not declined: %+v", prompt, r)
			}
		}
		// The gate comes first: a long coding prompt is not declined.
		if r := admit(t, ready, admitRequest("Explain this. "+strings.Repeat("x", maxPromptBytes), false, false)); declined(r) {
			t.Fatal("meta prompt declined")
		}
	})
}

func TestImagesVoterHint(t *testing.T) {
	h := VoterHint()
	// egress TestVoterPromptUnchanged pins the voter prompt with this text.
	if h.Yes != "The user wants a newly rendered image as the answer." || h.No != "Discussing a design, writing a prompt or caption, analyzing or editing an existing image, or using external tools." {
		t.Fatalf("hint %+v", h)
	}
	if err := h.Validate(); err != nil {
		t.Fatal(err)
	}
}
