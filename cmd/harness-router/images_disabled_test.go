//go:build no_images

package main

import (
	"strings"
	"testing"
)

// A build without the images plugin refuses enable-images and says why.
func TestEnableImagesDisabled(t *testing.T) {
	err := enableImages(t.TempDir(), nil)
	if err == nil || !strings.Contains(err.Error(), "without the images plugin") {
		t.Fatalf("enable-images without images: %v", err)
	}
}
