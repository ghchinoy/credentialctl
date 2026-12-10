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

package cmd

import (
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ghchinoy/credentio-contributions/go"
	"github.com/spf13/cobra"
)

func resetTrustFlags() {
	skipTrustChecks = true
	claimSignerTrustPath = ""
	tsaTrustPath = ""
	if f := rootCmd.PersistentFlags().Lookup("skip-trust-checks"); f != nil {
		f.Changed = false
		_ = f.Value.Set("true")
	}
	if f := rootCmd.PersistentFlags().Lookup("claim-signer-trust"); f != nil {
		f.Changed = false
		_ = f.Value.Set("")
	}
	if f := rootCmd.PersistentFlags().Lookup("tsa-trust"); f != nil {
		f.Changed = false
		_ = f.Value.Set("")
	}
}

func makeTestPNG(t *testing.T, dir, name string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			img.Set(x, y, color.RGBA{R: 80, G: 120, B: 220, A: 255})
		}
	}
	f, err := os.Create(p)
	if err != nil {
		t.Fatalf("failed to create PNG: %v", err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatalf("failed to encode PNG: %v", err)
	}
	return p
}

func TestReadTrustAnchorPEM_ErrorsExitCode3(t *testing.T) {
	tmpDir := t.TempDir()

	emptyFile := filepath.Join(tmpDir, "empty.pem")
	if err := os.WriteFile(emptyFile, []byte("   \n\t "), 0600); err != nil {
		t.Fatalf("failed to write empty file: %v", err)
	}

	garbageFile := filepath.Join(tmpDir, "garbage.pem")
	if err := os.WriteFile(garbageFile, []byte("not a certificate"), 0600); err != nil {
		t.Fatalf("failed to write garbage file: %v", err)
	}

	cases := []struct {
		name string
		path string
	}{
		{name: "missing file", path: filepath.Join(tmpDir, "does-not-exist.pem")},
		{name: "directory path", path: tmpDir},
		{name: "empty file", path: emptyFile},
		{name: "non-PEM content", path: garbageFile},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := readTrustAnchorPEM("--claim-signer-trust", tc.path)
			if err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
			var exitErr *exitCodeError
			if !errors.As(err, &exitErr) {
				t.Fatalf("expected *exitCodeError, got %T: %v", err, err)
			}
			if exitErr.code != 3 {
				t.Errorf("expected exit code 3, got %d", exitErr.code)
			}
			if !strings.Contains(err.Error(), "Hint:") {
				t.Errorf("expected actionable Hint in error message, got: %v", err)
			}
		})
	}
}

func TestBuildValidatorOptions_SkipTrustAutoDisableAndOverride(t *testing.T) {
	defer resetTrustFlags()

	tmpDir := t.TempDir()
	pki, err := credentio.GenerateTestPKI("Trust Auto Test")
	if err != nil {
		t.Fatalf("GenerateTestPKI failed: %v", err)
	}
	if err := pki.WriteToDir(tmpDir); err != nil {
		t.Fatalf("WriteToDir failed: %v", err)
	}
	rootCAPath := filepath.Join(tmpDir, "root_ca_cert.pem")

	// 1. Default without trust anchors: skipTrustChecks stays true.
	resetTrustFlags()
	_, effectiveSkip, err := buildValidatorOptions(&cobra.Command{})
	if err != nil {
		t.Fatalf("default buildValidatorOptions failed: %v", err)
	}
	if !effectiveSkip {
		t.Errorf("expected default effectiveSkip=true when no trust PEMs are provided")
	}

	// 2. With --claim-signer-trust and untouched --skip-trust-checks: auto-disabled.
	resetTrustFlags()
	claimSignerTrustPath = rootCAPath
	_, effectiveSkip, err = buildValidatorOptions(&cobra.Command{})
	if err != nil {
		t.Fatalf("buildValidatorOptions with claim signer trust failed: %v", err)
	}
	if effectiveSkip {
		t.Errorf("expected effectiveSkip=false automatically when --claim-signer-trust is set")
	}

	// 3. With --tsa-trust and untouched --skip-trust-checks: auto-disabled.
	resetTrustFlags()
	tsaTrustPath = rootCAPath
	_, effectiveSkip, err = buildValidatorOptions(&cobra.Command{})
	if err != nil {
		t.Fatalf("buildValidatorOptions with TSA trust failed: %v", err)
	}
	if effectiveSkip {
		t.Errorf("expected effectiveSkip=false automatically when --tsa-trust is set")
	}

	// 4. Explicit --skip-trust-checks=true overrides auto-disable.
	resetTrustFlags()
	claimSignerTrustPath = rootCAPath
	overrideCmd := &cobra.Command{Use: "test"}
	overrideCmd.Flags().BoolVar(&skipTrustChecks, "skip-trust-checks", true, "")
	if err := overrideCmd.Flags().Set("skip-trust-checks", "true"); err != nil {
		t.Fatalf("failed to mark flag changed: %v", err)
	}
	_, effectiveSkip, err = buildValidatorOptions(overrideCmd)
	if err != nil {
		t.Fatalf("buildValidatorOptions with explicit skip override failed: %v", err)
	}
	if !effectiveSkip {
		t.Errorf("expected explicit --skip-trust-checks=true to override auto-disable")
	}
}

func TestTrustAnchors_ValidatorAcceptsTrustedAndRejectsUntrusted(t *testing.T) {
	defer resetTrustFlags()

	tmpDir := t.TempDir()
	pkiADir := filepath.Join(tmpDir, "pki_a")
	pkiBDir := filepath.Join(tmpDir, "pki_b")

	pkiA, err := credentio.GenerateTestPKI("Trusted Org A")
	if err != nil {
		t.Fatalf("GenerateTestPKI A failed: %v", err)
	}
	if err := pkiA.WriteToDir(pkiADir); err != nil {
		t.Fatalf("WriteToDir A failed: %v", err)
	}

	pkiB, err := credentio.GenerateTestPKI("Untrusted Org B")
	if err != nil {
		t.Fatalf("GenerateTestPKI B failed: %v", err)
	}
	if err := pkiB.WriteToDir(pkiBDir); err != nil {
		t.Fatalf("WriteToDir B failed: %v", err)
	}

	inPNG := makeTestPNG(t, tmpDir, "input.png")
	signedPNG := filepath.Join(tmpDir, "signed.png")

	signer, err := credentio.NewSigner(
		pkiA.ClaimSignerKeyPEM,
		pkiA.ClaimSignerCertPEM,
		credentio.WithTSACredentials(pkiA.TSAKeyPEM, pkiA.TSACertPEM),
	)
	if err != nil {
		t.Fatalf("NewSigner failed: %v", err)
	}
	defer signer.Close()

	if _, err := signer.SignFile(inPNG, signedPNG, &credentio.SignParams{MediaType: "image/png"}); err != nil {
		t.Fatalf("SignFile failed: %v", err)
	}

	// Matching trust anchors -> SIGNED
	resetTrustFlags()
	claimSignerTrustPath = filepath.Join(pkiADir, "root_ca_cert.pem")
	tsaTrustPath = filepath.Join(pkiADir, "root_ca_cert.pem")
	vTrusted, err := newValidatorFromFlags(&cobra.Command{})
	if err != nil {
		t.Fatalf("newValidatorFromFlags (trusted) failed: %v", err)
	}
	defer vTrusted.Close()

	repTrusted, err := vTrusted.ValidateFile(signedPNG, "image/png")
	if err != nil {
		t.Fatalf("ValidateFile (trusted) failed: %v", err)
	}
	if repTrusted.Badge() != credentio.BadgeSigned {
		t.Errorf("expected BadgeSigned with matching trust anchors, got %q (raw=%s)", repTrusted.Badge(), repTrusted.RawJSON)
	}

	// Mismatched trust anchors -> INVALID (untrusted)
	resetTrustFlags()
	claimSignerTrustPath = filepath.Join(pkiBDir, "root_ca_cert.pem")
	tsaTrustPath = filepath.Join(pkiBDir, "root_ca_cert.pem")
	vUntrusted, err := newValidatorFromFlags(&cobra.Command{})
	if err != nil {
		t.Fatalf("newValidatorFromFlags (untrusted) failed: %v", err)
	}
	defer vUntrusted.Close()

	repUntrusted, err := vUntrusted.ValidateFile(signedPNG, "image/png")
	if err != nil {
		t.Fatalf("ValidateFile (untrusted) failed: %v", err)
	}
	if repUntrusted.Badge() != credentio.BadgeInvalid {
		t.Errorf("expected BadgeInvalid with mismatched trust anchors, got %q (raw=%s)", repUntrusted.Badge(), repUntrusted.RawJSON)
	}
}
