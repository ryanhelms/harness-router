//go:build !no_images

package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/ryanhelms/harness-router/internal/config"
	"github.com/ryanhelms/harness-router/internal/egress"
	"github.com/ryanhelms/harness-router/internal/ingress"
	"github.com/ryanhelms/harness-router/internal/kernel/broker"
	"github.com/ryanhelms/harness-router/internal/kernel/host"
	"github.com/ryanhelms/harness-router/internal/kernel/kernelslots"
	"github.com/ryanhelms/harness-router/internal/kernel/loader"
	"github.com/ryanhelms/harness-router/internal/kernel/slots"
	"github.com/ryanhelms/harness-router/internal/plugins/private/images"
	"github.com/ryanhelms/harness-router/internal/plugins/private/images/media"
	"github.com/ryanhelms/harness-router/internal/router"
	"github.com/ryanhelms/harness-router/internal/ui"
	sdk "github.com/ryanhelms/harness-router/sdk/go"
	"github.com/ryanhelms/harness-router/sdk/go/contract/uipanelv1"
)

// init registers the images plugin's generator models with the kernel
// catalog and links the images plugin into the binary. It is the only
// registration of ming and flux3: a build with -tags no_images has none,
// and its image models load as unavailable. A descriptor that differs from
// a reserved one panics.
//
// CLI commands load config in their own process, without the loader, so
// init also sets the describer, admitter and voter hint they use. The
// daemon replaces all three from the loaded images plugin, or clears them
// when plugins: disables it.
func init() {
	for _, w := range media.LocalWorkers() {
		if err := config.RegisterGeneratorModel(imageGeneratorModel(w)); err != nil {
			panic(fmt.Errorf("register %s: %w", w.ID, err))
		}
	}
	config.SetImageDescriber(describeImageWorker)
	linkImagesAdmission()
	linkers = append(linkers, imagesPlugin)
}

// registerImageWorker adds a trusted image worker adapter to media and its
// model to the kernel catalog, which the images plugin's describe must
// match at startup.
func registerImageWorker(w media.WorkerCapability, backend media.WorkerBackend) error {
	if err := config.RegisterGeneratorModel(imageGeneratorModel(w)); err != nil {
		return err
	}
	return media.RegisterWorker(w, backend)
}

// imagesPlugin is the images plugin's loader entry. images is a private
// plugin, so plugins: can disable it.
//
// The grants and LocalVerified are a trust by assertion (decisions.md,
// "Images is trusted with private turns by assertion"): images is
// first-party code linked into the router, and its workers run under
// sandbox-exec. Private image turns with a local voter queue jobs today
// (C2 Phase 1), so images keeps prompt.private. Plan D replaces the
// assertion with sandbox verification. Third-party images.worker
// contributors never get it.
//
// images keeps its legacy directory <home>/media: installed workers, jobs
// and history.sqlite do not move.
func imagesPlugin(home string) linkedPlugin {
	p := images.New()
	return linkedPlugin{Entry: imagesEntry(home, p), link: func(c *composed, enabled bool) (pluginLink, error) {
		return linkImages(c, p, enabled)
	}}
}

// imagesEntry is the loader entry of p.
func imagesEntry(home string, p *images.Plugin) loader.Entry {
	return host.Entry(loader.Entry{
		ID:       images.ID,
		Tier:     slots.Private,
		Grants:   []slots.Grant{broker.PromptRead, broker.PromptPrivate, broker.WorkspaceRead},
		Locality: slots.LocalVerified,
		Dir:      filepath.Join(home, "media"),
	}, p, host.Env{Home: home})
}

var errImagesNotSelected = errors.New("images: the images plugin is not the image.generate generator")

// linkImages sets the router admitter, the voter hint and the image
// describer for image.generate from the loaded images plugin, registers
// its jobs panel with the dashboard and mints its job links there. With
// images disabled it clears all three and adds no panel, so image work
// types are ineligible, routing stays provider-first and the job URLs
// return 404. Closing the link restores what was there and stops the job
// queue.
func linkImages(c *composed, p *images.Plugin, enabled bool) (pluginLink, error) {
	if !enabled {
		restoreAdmitter := router.SetAdmitter(config.ImageGeneration, nil)
		restoreHint := egress.SetVoterHint(config.ImageGeneration, nil)
		prior := config.SetImageDescriber(nil)
		return pluginLink{close: func() {
			restoreAdmitter()
			restoreHint()
			config.SetImageDescriber(prior)
			p.Close()
		}}, nil
	}
	plugin, d, isSDK, ok := c.generators.Generator(config.ImageGeneration)
	kernel, hasKernel := c.loaded.Client(slots.Kernel)
	if !ok || !isSDK || plugin != images.ID || !hasKernel {
		return pluginLink{}, errImagesNotSelected
	}
	meta, err := describePanel(kernel, images.ID)
	if err != nil {
		return pluginLink{}, err
	}
	panel := ui.Panel{Plugin: images.ID, Meta: meta, Assets: images.PanelAssets(), Handler: p.PanelHandler()}
	// Check the panel now, so a bad one stops startup instead of serve.
	if err := ui.New(nil, nil).RegisterPanels(panel); err != nil {
		return pluginLink{}, err
	}
	restoreAdmitter := router.SetAdmitter(config.ImageGeneration, func(ready func(string) bool) router.Admitter {
		return host.CallAdmitter(kernel, images.ID, func(ctx context.Context) context.Context { return images.WithReady(ctx, ready) })
	})
	var hint *egress.VoterHint
	if d.VoterHint != nil {
		hint = &egress.VoterHint{Yes: d.VoterHint.Yes, No: d.VoterHint.No}
	}
	restoreHint := egress.SetVoterHint(config.ImageGeneration, hint)
	described := map[string]bool{}
	for _, m := range d.Models {
		described[string(m.ID)] = true
	}
	prior := config.SetImageDescriber(func(id string) (config.ImageDescription, bool) {
		if !described[id] {
			return config.ImageDescription{}, false
		}
		return describeImageWorker(id)
	})
	return pluginLink{
		serve: func(s *ingress.Server) {
			// The jobs operation and the jobs panel reach the queue in the
			// plugin; admission still takes its readiness directly.
			s.Engine.Admitters = router.Admitters(p.Manager().ReadyFor)
			// images has the dashboard's only panel. RegisterPanels replaces
			// the set, so a second plugin with a panel must register both.
			if err := s.UI.RegisterPanels(panel); err != nil {
				panic(err) // checked in linkImages
			}
			// The panel is registered first: MintReceipt refuses a plugin
			// with no receipt_read panel. The dashboard URL is read when a
			// link is minted, since serve sets it after the server exists.
			p.SetJobLinks(func() string { return s.DashboardURL }, func(workspace, resource string, ttl time.Duration) (string, error) {
				return s.UI.MintReceipt(images.ID, workspace, resource, ttl)
			})
		},
		close: func() {
			restoreAdmitter()
			restoreHint()
			config.SetImageDescriber(prior)
			p.Close()
		},
	}, nil
}

// describePanel asks plugin's kernel.ui.panel contribution for its panel.
func describePanel(kernel *broker.Client, plugin string) (uipanelv1.DescribeReply, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	r, err := kernel.CallPlugin(ctx, kernelslots.UIPanel, plugin, nil, sdk.Envelope{Method: "describe", Value: uipanelv1.DescribeRequest{}})
	if err == nil {
		err = r.Err
	}
	if err != nil {
		return uipanelv1.DescribeReply{}, fmt.Errorf("describe the panel of %s: %w", plugin, err)
	}
	switch v := r.Value.(type) {
	case uipanelv1.DescribeReply:
		return v, nil
	case *uipanelv1.DescribeReply:
		if v != nil {
			return *v, nil
		}
	}
	return uipanelv1.DescribeReply{}, fmt.Errorf("describe the panel of %s returned %T", plugin, r.Value)
}

// describeImageWorker describes a worker the images plugin can run.
func describeImageWorker(id string) (config.ImageDescription, bool) {
	w, ok := media.Worker(id)
	if !ok {
		return config.ImageDescription{}, false
	}
	return imageDescription(w), true
}

// imageDescription is the summary's image_worker for an images worker.
func imageDescription(w media.WorkerCapability) config.ImageDescription {
	return config.ImageDescription{Version: w.Version, ID: w.ID, Protocol: w.Protocol, WireModel: w.WireModel, Sizes: w.SquareSizes}
}

// linkImagesAdmission sets the images plugin's admit and voter hint for
// image.generate in a CLI process, calling the plugin's code directly
// through the kernel host's adapter. The daemon replaces both in
// linkImages.
func linkImagesAdmission() {
	router.SetAdmitter(config.ImageGeneration, func(ready func(string) bool) router.Admitter {
		return host.Admitter(images.ID, images.Admitter{Ready: ready}.Admit)
	})
	h := images.VoterHint()
	egress.SetVoterHint(config.ImageGeneration, &egress.VoterHint{Yes: h.Yes, No: h.No})
}

// imageGeneratorModel is the kernel catalog entry for an images worker.
func imageGeneratorModel(w media.WorkerCapability) config.GeneratorModel {
	return config.GeneratorModel{ID: w.ID, Protocol: w.Protocol, WireModel: w.WireModel, Capability: config.ImageGeneration}
}
