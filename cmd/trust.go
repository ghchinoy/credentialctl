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
	"encoding/pem"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/ghchinoy/credentio-contributions/go"
	"github.com/ghchinoy/credentialctl/internal/engine"
	"github.com/spf13/cobra"
)

var (
	claimSignerTrustPath string
	tsaTrustPath         string
)

// exitCodeError carries a specific process exit status code to Execute().
type exitCodeError struct {
	code int
	err  error
}

func (e *exitCodeError) Error() string {
	return e.err.Error()
}

func (e *exitCodeError) Unwrap() error {
	return e.err
}

func newExitCodeError(code int, err error) error {
	if err == nil {
		return nil
	}
	return &exitCodeError{code: code, err: err}
}

func flagChanged(cmd *cobra.Command, name string) bool {
	if cmd == nil {
		return false
	}
	if f := cmd.Flags().Lookup(name); f != nil && f.Changed {
		return true
	}
	if f := cmd.InheritedFlags().Lookup(name); f != nil && f.Changed {
		return true
	}
	if f := cmd.PersistentFlags().Lookup(name); f != nil && f.Changed {
		return true
	}
	return false
}

// readTrustAnchorPEM loads and validates a PEM-encoded X.509 trust anchor bundle.
// Missing, unreadable, empty, or non-PEM inputs return an exit code 3 error with actionable hints.
func readTrustAnchorPEM(flagName, rawPath string) (string, error) {
	absPath, err := filepath.Abs(rawPath)
	if err != nil {
		return "", newExitCodeError(3, fmt.Errorf("invalid %s path '%s': %w\nHint: Provide a valid path to a PEM-encoded X.509 certificate bundle.", flagName, rawPath, err))
	}

	fi, err := os.Stat(absPath)
	if err != nil {
		if os.IsNotExist(err) {
			return "", newExitCodeError(3, fmt.Errorf("%s file not found at '%s'.\nHint: Check the path to your PEM-encoded X.509 certificate bundle (for example, root_ca_cert.pem from 'credentialctl keygen').", flagName, absPath))
		}
		return "", newExitCodeError(3, fmt.Errorf("cannot access %s file '%s': %w\nHint: Verify file permissions on the trust anchor PEM file.", flagName, absPath, err))
	}

	if fi.IsDir() {
		return "", newExitCodeError(3, fmt.Errorf("%s path '%s' is a directory, not a PEM file.\nHint: Pass the path to a PEM-encoded X.509 certificate bundle file.", flagName, absPath))
	}

	data, err := os.ReadFile(absPath)
	if err != nil {
		return "", newExitCodeError(3, fmt.Errorf("cannot read %s file '%s': %w\nHint: Verify read permissions on the trust anchor PEM file.", flagName, absPath, err))
	}

	if strings.TrimSpace(string(data)) == "" {
		return "", newExitCodeError(3, fmt.Errorf("%s file '%s' is empty.\nHint: Provide one or more PEM-encoded X.509 certificates containing -----BEGIN CERTIFICATE----- blocks.", flagName, absPath))
	}

	certBlocks := 0
	rest := data
	for {
		block, remaining := pem.Decode(rest)
		if block == nil {
			break
		}
		if strings.Contains(strings.ToUpper(block.Type), "CERTIFICATE") {
			certBlocks++
		}
		rest = remaining
	}

	if certBlocks == 0 {
		return "", newExitCodeError(3, fmt.Errorf("%s file '%s' contains no valid PEM X.509 CERTIFICATE blocks.\nHint: Ensure the file contains -----BEGIN CERTIFICATE----- blocks (such as root_ca_cert.pem).", flagName, absPath))
	}

	return string(data), nil
}

// buildValidatorOptions resolves persistent trust flags into Credentio validator options.
// When either --claim-signer-trust or --tsa-trust is provided, trust checks are automatically
// enabled unless --skip-trust-checks was explicitly passed on the command line.
func buildValidatorOptions(cmd *cobra.Command) ([]credentio.Option, bool, error) {
	hasTrustAnchors := claimSignerTrustPath != "" || tsaTrustPath != ""

	var opts []credentio.Option
	if claimSignerTrustPath != "" {
		pemData, err := readTrustAnchorPEM("--claim-signer-trust", claimSignerTrustPath)
		if err != nil {
			return nil, false, err
		}
		opts = append(opts, credentio.WithClaimSignerTrust(pemData))
	}

	if tsaTrustPath != "" {
		pemData, err := readTrustAnchorPEM("--tsa-trust", tsaTrustPath)
		if err != nil {
			return nil, false, err
		}
		opts = append(opts, credentio.WithTSATrust(pemData))
	}

	effectiveSkipTrust := skipTrustChecks
	if hasTrustAnchors && !flagChanged(cmd, "skip-trust-checks") {
		effectiveSkipTrust = false
	}
	opts = append(opts, credentio.WithSkipTrustChecks(effectiveSkipTrust))

	return opts, effectiveSkipTrust, nil
}

// newValidatorFromFlags initializes a native ValidatorService from root persistent flags.
func newValidatorFromFlags(cmd *cobra.Command) (*engine.ValidatorService, error) {
	opts, _, err := buildValidatorOptions(cmd)
	if err != nil {
		return nil, err
	}

	validator, err := engine.NewValidatorService(opts...)
	if err != nil {
		if claimSignerTrustPath != "" || tsaTrustPath != "" {
			return nil, newExitCodeError(3, fmt.Errorf("failed to initialize native validator with supplied trust anchors: %w\nHint: Verify that the PEM files contain valid X.509 certificates and that libcredentio_c is accessible.", err))
		}
		return nil, fmt.Errorf("failed to initialize native validator: %w\nHint: Verify that libcredentio_c shared library is accessible in your library path.", err)
	}
	return validator, nil
}
