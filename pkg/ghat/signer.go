package ghat

import (
	"context"

	"github.com/yagihash/ghat/v2/internal/kms"
)

// Signer signs data using a Google Cloud KMS asymmetric key.
// It wraps the internal KMS implementation and is the entry point for
// requirement 1 (KMS access) and requirement 2 (JWT signing).
type Signer struct {
	inner *kms.Signer
}

// NewSigner creates a Signer backed by Google Cloud KMS.
// projectID, location, keyRingID, keyID, and version identify the CryptoKeyVersion.
// If version is empty, the latest enabled key version is detected automatically;
// this requires the SA to have cloudkms.cryptoKeyVersions.list (e.g. roles/cloudkms.viewer).
// If the SA lacks that permission, version "1" is used as a fallback, and
// KeyVersionDetectionErr says so. Any other failure of the detection is
// returned as an error.
func NewSigner(ctx context.Context, projectID, location, keyRingID, keyID, version string) (*Signer, error) {
	s, err := kms.NewSigner(ctx, projectID, location, keyRingID, keyID, version)
	if err != nil {
		return nil, err
	}
	return &Signer{inner: s}, nil
}

// KeyVersionInfo returns the KMS key version the Signer signs with, and whether
// it was detected automatically (NewSigner was given an empty version).
func (s *Signer) KeyVersionInfo() (version string, autoDetected bool) {
	return s.inner.KeyVersionInfo()
}

// KeyVersionDetectionErr returns why the automatic detection could not list the
// versions of the key, in which case the Signer uses version "1". It returns
// nil when a version was given, or when the detection succeeded. A caller that
// relies on the detection should log it.
func (s *Signer) KeyVersionDetectionErr() error {
	return s.inner.KeyVersionDetectionErr()
}

// Close releases the underlying KMS client connection.
func (s *Signer) Close() error {
	return s.inner.Close()
}
