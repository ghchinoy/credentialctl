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

package e2e_test

import (
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func createSamplePNG(t *testing.T, path string) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			img.Set(x, y, color.RGBA{R: 40, G: 160, B: 200, A: 255})
		}
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("failed to create PNG %s: %v", path, err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatalf("failed to encode PNG %s: %v", path, err)
	}
}

func TestTrustAnchorFlags_EndToEndCLI(t *testing.T) {
	tmpDir := t.TempDir()
	pkiADir := filepath.Join(tmpDir, "pki_a")
	pkiBDir := filepath.Join(tmpDir, "pki_b")
	mediaDir := filepath.Join(tmpDir, "media")
	if err := os.MkdirAll(mediaDir, 0755); err != nil {
		t.Fatalf("failed to create media dir: %v", err)
	}

	// 1. Generate two distinct PKI bundles via CLI.
	resA := RunCredentialctl(t, tmpDir, "keygen", "--out-dir", pkiADir, "--org", "Trusted Studio A", "--json")
	if resA.ExitCode != 0 {
		t.Fatalf("keygen A failed (exit %d): %s", resA.ExitCode, resA.Stderr)
	}
	resB := RunCredentialctl(t, tmpDir, "keygen", "--out-dir", pkiBDir, "--org", "Other Studio B", "--json")
	if resB.ExitCode != 0 {
		t.Fatalf("keygen B failed (exit %d): %s", resB.ExitCode, resB.Stderr)
	}

	var pkiA, pkiB struct {
		RootCACert      string `json:"root_ca_cert"`
		ClaimSignerKey  string `json:"claim_signer_key"`
		ClaimSignerCert string `json:"claim_signer_cert"`
		TSAKey          string `json:"tsa_key"`
		TSACert         string `json:"tsa_cert"`
	}
	if err := json.Unmarshal([]byte(resA.Stdout), &pkiA); err != nil {
		t.Fatalf("failed to parse keygen A JSON: %v", err)
	}
	if err := json.Unmarshal([]byte(resB.Stdout), &pkiB); err != nil {
		t.Fatalf("failed to parse keygen B JSON: %v", err)
	}

	// 2. Sign a sample PNG using PKI A.
	inPNG := filepath.Join(tmpDir, "input.png")
	signedPNG := filepath.Join(mediaDir, "signed.png")
	createSamplePNG(t, inPNG)

	signRes := RunCredentialctl(t, tmpDir, "sign", inPNG, "-o", signedPNG,
		"--key", pkiA.ClaimSignerKey,
		"--cert", pkiA.ClaimSignerCert,
		"--tsa-key", pkiA.TSAKey,
		"--tsa-cert", pkiA.TSACert,
		"--json",
	)
	if signRes.ExitCode != 0 {
		t.Fatalf("sign failed (exit %d): %s", signRes.ExitCode, signRes.Stderr)
	}

	// 3. validate with matching trust anchors -> exit 0, badge=signed.
	valTrusted := RunCredentialctl(t, tmpDir, "validate", signedPNG,
		"--claim-signer-trust", pkiA.RootCACert,
		"--tsa-trust", pkiA.RootCACert,
		"--json",
	)
	if valTrusted.ExitCode != 0 {
		t.Fatalf("validate with matching trust anchors failed (exit %d): stdout=%s stderr=%s", valTrusted.ExitCode, valTrusted.Stdout, valTrusted.Stderr)
	}
	var trustedOut struct {
		Badge string `json:"badge"`
	}
	if err := json.Unmarshal([]byte(valTrusted.Stdout), &trustedOut); err != nil {
		t.Fatalf("failed to parse validate trusted JSON: %v", err)
	}
	if trustedOut.Badge != "signed" {
		t.Errorf("expected badge 'signed' with matching trust anchors, got %q", trustedOut.Badge)
	}

	// 4. validate with mismatched trust anchors -> exit 2, badge=invalid.
	valUntrusted := RunCredentialctl(t, tmpDir, "validate", signedPNG,
		"--claim-signer-trust", pkiB.RootCACert,
		"--tsa-trust", pkiB.RootCACert,
		"--json",
	)
	if valUntrusted.ExitCode != 2 {
		t.Fatalf("expected exit code 2 for untrusted signer, got %d: stdout=%s stderr=%s", valUntrusted.ExitCode, valUntrusted.Stdout, valUntrusted.Stderr)
	}
	var untrustedOut struct {
		Badge string `json:"badge"`
	}
	if err := json.Unmarshal([]byte(valUntrusted.Stdout), &untrustedOut); err != nil {
		t.Fatalf("failed to parse validate untrusted JSON: %v", err)
	}
	if untrustedOut.Badge != "invalid" {
		t.Errorf("expected badge 'invalid' with mismatched trust anchors, got %q", untrustedOut.Badge)
	}

	// 5. validate --raw with mismatched trust anchors -> exit 0, crJSON shows untrusted failure.
	valRaw := RunCredentialctl(t, tmpDir, "validate", signedPNG,
		"--claim-signer-trust", pkiB.RootCACert,
		"--tsa-trust", pkiB.RootCACert,
		"--raw",
	)
	if valRaw.ExitCode != 0 {
		t.Fatalf("validate --raw failed (exit %d): %s", valRaw.ExitCode, valRaw.Stderr)
	}
	if !strings.Contains(valRaw.Stdout, "untrusted") {
		t.Errorf("expected raw crJSON to contain untrusted status, got:\n%s", valRaw.Stdout)
	}

	// 6. Explicit --skip-trust-checks=true overrides auto-disable -> exit 0, badge=signed.
	valOverride := RunCredentialctl(t, tmpDir, "validate", signedPNG,
		"--claim-signer-trust", pkiB.RootCACert,
		"--skip-trust-checks=true",
		"--json",
	)
	if valOverride.ExitCode != 0 {
		t.Fatalf("validate with explicit --skip-trust-checks=true failed (exit %d): stdout=%s stderr=%s", valOverride.ExitCode, valOverride.Stdout, valOverride.Stderr)
	}

	// 7. inspect with mismatched trust anchors -> JSON includes untrusted status.
	inspectRes := RunCredentialctl(t, tmpDir, "inspect", signedPNG,
		"--claim-signer-trust", pkiB.RootCACert,
		"--json",
	)
	if inspectRes.ExitCode != 0 {
		t.Fatalf("inspect failed (exit %d): %s", inspectRes.ExitCode, inspectRes.Stderr)
	}
	if !strings.Contains(inspectRes.Stdout, "untrusted") {
		t.Errorf("expected inspect JSON to report untrusted credential, got:\n%s", inspectRes.Stdout)
	}

	// 8. folder with mismatched trust anchors -> exit 2, invalid_count=1.
	folderRes := RunCredentialctl(t, tmpDir, "folder", mediaDir,
		"--claim-signer-trust", pkiB.RootCACert,
		"--tsa-trust", pkiB.RootCACert,
		"--json",
	)
	if folderRes.ExitCode != 2 {
		t.Fatalf("expected folder exit code 2 for untrusted asset, got %d: stdout=%s stderr=%s", folderRes.ExitCode, folderRes.Stdout, folderRes.Stderr)
	}

	// 9. Missing trust anchor PEM -> exit 3 with actionable hint.
	missingRes := RunCredentialctl(t, tmpDir, "validate", signedPNG,
		"--claim-signer-trust", filepath.Join(tmpDir, "missing.pem"),
	)
	if missingRes.ExitCode != 3 {
		t.Errorf("expected exit code 3 for missing trust PEM, got %d (stderr: %s)", missingRes.ExitCode, missingRes.Stderr)
	}
	if !strings.Contains(missingRes.Stderr, "Hint:") {
		t.Errorf("expected actionable Hint in stderr for missing trust PEM, got: %s", missingRes.Stderr)
	}

	// 10. Invalid non-PEM trust file -> exit 3 with actionable hint.
	badPEM := filepath.Join(tmpDir, "bad.pem")
	if err := os.WriteFile(badPEM, []byte("this is not a PEM certificate"), 0600); err != nil {
		t.Fatalf("failed to write bad.pem: %v", err)
	}
	badRes := RunCredentialctl(t, tmpDir, "validate", signedPNG, "--tsa-trust", badPEM)
	if badRes.ExitCode != 3 {
		t.Errorf("expected exit code 3 for non-PEM trust file, got %d (stderr: %s)", badRes.ExitCode, badRes.Stderr)
	}
	if !strings.Contains(badRes.Stderr, "Hint:") {
		t.Errorf("expected actionable Hint in stderr for invalid trust PEM, got: %s", badRes.Stderr)
	}
}
