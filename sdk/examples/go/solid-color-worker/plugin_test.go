package solidcolor_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"image/png"
	"testing"

	solidcolor "github.com/ryanhelms/harness-router/sdk/examples/go/solid-color-worker"
	"github.com/ryanhelms/harness-router/sdk/go/contract/imageworkerv1"
	"github.com/ryanhelms/harness-router/sdk/go/testkit"
)

func TestConformance(t *testing.T) {
	testkit.RunConformance(t, solidcolor.New(), "imageworker.v1")
}

func TestRegisterContributesOneWorker(t *testing.T) {
	h := testkit.NewHost(t)
	if err := h.Register(solidcolor.New()); err != nil {
		t.Fatalf("Register: %v", err)
	}
	cs := h.Contributions()
	if len(cs) != 1 || cs[0].Slot != "images.worker" || cs[0].Contract != "imageworker.v1" {
		t.Fatalf("contributions = %+v, want one imageworker.v1 to images.worker", cs)
	}
	if len(h.Declarations()) != 0 {
		t.Errorf("declarations = %+v, want none", h.Declarations())
	}
}

func TestRenderRejectsUnsupportedSize(t *testing.T) {
	ctx := context.Background()
	w := solidcolor.Worker{}
	d, err := w.Describe(ctx, imageworkerv1.DescribeRequest{})
	if err != nil {
		t.Fatal(err)
	}
	for _, size := range []imageworkerv1.Size{63, 128, 1024} {
		if contains(d.SquareSizes, size) {
			t.Fatalf("size %d is in describe().square_sizes %v", size, d.SquareSizes)
		}
		rep, err := w.Render(ctx, imageworkerv1.RenderRequest{Prompt: "a red square", Size: size, Seed: 1})
		if err != nil {
			t.Fatalf("size %d: Render error %v, want an invalid reply", size, err)
		}
		if rep.PNG != nil || rep.Error == nil || rep.Error.Code != imageworkerv1.RenderErrorCodeInvalid {
			t.Errorf("size %d: reply = %+v, want error code invalid", size, rep)
		}
	}
}

func TestRenderSolidPNG(t *testing.T) {
	ctx := context.Background()
	w := solidcolor.Worker{}
	render := func(seed int64) []byte {
		t.Helper()
		rep, err := w.Render(ctx, imageworkerv1.RenderRequest{Prompt: "a square", Size: 64, Seed: seed})
		if err != nil || rep.PNG == nil {
			t.Fatalf("seed %d: Render = %+v, %v", seed, rep, err)
		}
		raw, err := base64.StdEncoding.DecodeString(*rep.PNG)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	raw := render(0x123456)
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("not a PNG: %v", err)
	}
	if b := img.Bounds(); b.Dx() != 64 || b.Dy() != 64 {
		t.Fatalf("bounds = %v, want 64x64", b)
	}
	first := img.At(0, 0)
	if r, g, b, a := first.RGBA(); r>>8 != 0x12 || g>>8 != 0x34 || b>>8 != 0x56 || a>>8 != 0xff {
		t.Errorf("colour = %v, want #123456", first)
	}
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			if img.At(x, y) != first {
				t.Fatalf("pixel %d,%d = %v, want %v", x, y, img.At(x, y), first)
			}
		}
	}
	if !bytes.Equal(raw, render(0x123456)) {
		t.Error("the same seed rendered different PNGs")
	}
}

func TestRenderRejectsOtherModel(t *testing.T) {
	other := imageworkerv1.ModelID("ming")
	rep, err := solidcolor.Worker{}.Render(context.Background(), imageworkerv1.RenderRequest{Prompt: "x", Size: 64, Seed: 1, Model: &other})
	if err != nil || rep.Error == nil || rep.Error.Code != imageworkerv1.RenderErrorCodeInvalid {
		t.Errorf("Render for another model = %+v, %v, want error code invalid", rep, err)
	}
}

func contains(sizes []imageworkerv1.Size, s imageworkerv1.Size) bool {
	for _, x := range sizes {
		if x == s {
			return true
		}
	}
	return false
}
