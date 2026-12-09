//go:build no_images

package main

import "errors"

// This build has no images plugin: plugins_images.go is not compiled, so
// no linker adds its loader entry, no image generator model is registered
// and no image admitter is set. Image work types load with unavailable
// models and routing stays provider-first.

// enableImages refuses: there is no image worker to register.
func enableImages(string, []string) error {
	return errors.New("enable-images is unavailable: this harness-router was built without the images plugin (-tags no_images)")
}

// imageReadiness reports no image worker ready.
func imageReadiness(string) func(model string) bool { return nil }
