// Package solidcolor is an example Harness Router plugin. It contributes
// one imageworker.v1 worker to images.worker. The worker renders a square
// PNG of one colour, taken from the low 24 bits of the seed, and ignores
// the prompt.
//
// It uses only the public SDK module, as a third-party plugin would.
package solidcolor

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"slices"

	sdk "github.com/ryanhelms/harness-router/sdk/go"
	"github.com/ryanhelms/harness-router/sdk/go/contract/imageworkerv1"
	"github.com/ryanhelms/harness-router/sdk/go/wire"
)

// ModelID is the worker's model ID.
const ModelID imageworkerv1.ModelID = "solid-color"

// sizes are the square sizes the worker renders.
var sizes = []imageworkerv1.Size{64}

// Plugin is the solid-color plugin.
type Plugin struct{}

// New returns the plugin.
func New() Plugin { return Plugin{} }

// Manifest asks for prompt.read, because images.worker calls carry the
// prompt label, and requires images, which owns images.worker.
func (Plugin) Manifest() sdk.Manifest {
	desc := "Renders solid-colour PNGs; an example imageworker.v1 plugin."
	return sdk.Manifest{
		ID:          "solid-color",
		Version:     "0.1.0",
		Schema:      wire.SchemaVersionValue,
		Description: &desc,
		Requires:    []wire.PluginID{"images"},
		Grants:      []wire.Grant{"prompt.read"},
	}
}

// Register contributes the worker. It starts nothing.
func (Plugin) Register(r sdk.Registrar) error {
	return imageworkerv1.Slot.Contribute(r, Worker{})
}

// Worker is the imageworker.v1 implementation.
type Worker struct{}

var _ imageworkerv1.Worker = Worker{}

// Describe returns the worker's model and sizes.
func (Worker) Describe(context.Context, imageworkerv1.DescribeRequest) (imageworkerv1.DescribeReply, error) {
	return imageworkerv1.DescribeReply{
		ID:          ModelID,
		Protocol:    "solid",
		WireModel:   "solid",
		SquareSizes: slices.Clone(sizes),
	}, nil
}

// Ready reports true: the worker needs nothing installed.
func (Worker) Ready(context.Context, imageworkerv1.ReadyRequest) (imageworkerv1.ReadyReply, error) {
	return imageworkerv1.ReadyReply{Ready: true}, nil
}

// Render returns a PNG of the seed's colour. A size outside Describe's
// square sizes, or another model, gets the invalid error code.
func (Worker) Render(ctx context.Context, req imageworkerv1.RenderRequest) (imageworkerv1.RenderReply, error) {
	if req.Model != nil && *req.Model != ModelID {
		return invalid(fmt.Sprintf("this worker serves %s only", ModelID)), nil
	}
	if !slices.Contains(sizes, req.Size) {
		return invalid(fmt.Sprintf("unsupported size %d; supported sizes are %v", req.Size, sizes)), nil
	}
	if err := ctx.Err(); err != nil {
		return imageworkerv1.RenderReply{}, err
	}
	c := color.RGBA{R: uint8(req.Seed >> 16), G: uint8(req.Seed >> 8), B: uint8(req.Seed), A: 0xff}
	n := int(req.Size)
	img := image.NewPaletted(image.Rect(0, 0, n, n), color.Palette{c})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return imageworkerv1.RenderReply{}, err
	}
	s := base64.StdEncoding.EncodeToString(buf.Bytes())
	return imageworkerv1.RenderReply{PNG: &s}, nil
}

func invalid(msg string) imageworkerv1.RenderReply {
	return imageworkerv1.RenderReply{Error: &imageworkerv1.RenderError{
		Code:    imageworkerv1.RenderErrorCodeInvalid,
		Message: &msg,
	}}
}
