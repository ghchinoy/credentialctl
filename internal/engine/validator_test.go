// Copyright 2026 Google LLC
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package engine

import (
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"

	"github.com/ghchinoy/credentio-contributions/go"
)

func TestValidatorService(t *testing.T) {
	vs, err := NewValidatorService(credentio.WithSkipTrustChecks(true))
	if err != nil {
		t.Fatalf("failed to create validator service: %v", err)
	}
	defer vs.Close()

	tempDir := t.TempDir()

	// 1. Valid unsigned JPEG -> BadgeUnsigned (no error).
	validJPEG := filepath.Join(tempDir, "unsigned.jpg")
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			img.Set(x, y, color.RGBA{R: 100, G: 150, B: 200, A: 255})
		}
	}
	f, err := os.Create(validJPEG)
	if err != nil {
		t.Fatalf("failed to create unsigned JPEG: %v", err)
	}
	if err := jpeg.Encode(f, img, nil); err != nil {
		_ = f.Close()
		t.Fatalf("failed to encode unsigned JPEG: %v", err)
	}
	_ = f.Close()

	report, err := vs.ValidateFile(validJPEG, "image/jpeg")
	if err != nil {
		t.Fatalf("unexpected error validating unsigned JPEG: %v", err)
	}
	if report.Badge() != credentio.BadgeUnsigned {
		t.Errorf("expected badge to be unsigned, got %s", report.Badge())
	}

	// 2. Malformed/corrupt JPEG bytes -> surfaces native validation error (credentio v0.3.1+).
	corruptFile := filepath.Join(tempDir, "corrupt.jpg")
	if err := os.WriteFile(corruptFile, []byte("not a real jpeg"), 0644); err != nil {
		t.Fatalf("failed to write corrupt file: %v", err)
	}
	if _, err := vs.ValidateFile(corruptFile, "image/jpeg"); err == nil {
		t.Errorf("expected error validating malformed JPEG bytes, got nil")
	}
}
