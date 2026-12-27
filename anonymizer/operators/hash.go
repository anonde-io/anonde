package operators

import (
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"fmt"
)

// HashType selects the hashing algorithm.
type HashType string

const (
	HashSHA256 HashType = "sha256"
	HashSHA512 HashType = "sha512"
)

// MinHashSaltBytes is the shortest salt Hash accepts (128 bits), matching Presidio.
const MinHashSaltBytes = 16

// Hash replaces PII with the hex digest of its hash.
//
// An unsalted digest is brute-forceable for low-entropy values (phone number,
// date of birth, postal code, national ID), so hashing alone is not
// anonymization for them. Set Salt to a secret per-deployment value kept apart
// from the hashed output.
//
// A nil Salt keeps the unsalted output byte for byte; adding a salt changes
// every digest.
type Hash struct {
	// HashType is the algorithm to use (default: sha256).
	HashType HashType

	// Salt, when non-nil, is appended to the text before hashing:
	// hex(H(text || Salt)), the same digest Presidio gives for a
	// caller-supplied salt. A fixed salt keeps values joinable across runs
	// (Presidio's default draws a random salt per entity).
	//
	// A non-nil Salt shorter than MinHashSaltBytes, including an empty one,
	// is rejected so an unset environment variable fails loudly instead of
	// silently producing unsalted digests.
	Salt []byte
}

func (h *Hash) Name() string { return "hash" }

// Validate reports a configuration Anonymize would reject: an unknown
// HashType or a too-short non-nil Salt.
func (h *Hash) Validate() error {
	switch h.HashType {
	case HashSHA256, HashSHA512, "":
	default:
		return fmt.Errorf("unsupported hash type: %s", h.HashType)
	}
	if h.Salt != nil && len(h.Salt) < MinHashSaltBytes {
		return fmt.Errorf("hash salt must be at least %d bytes, got %d", MinHashSaltBytes, len(h.Salt))
	}
	return nil
}

func (h *Hash) Anonymize(text, _ string) (string, error) {
	if err := h.Validate(); err != nil {
		return "", err
	}
	input := []byte(text)
	if h.Salt != nil {
		input = append(input, h.Salt...)
	}
	switch h.HashType {
	case HashSHA512:
		sum := sha512.Sum512(input)
		return hex.EncodeToString(sum[:]), nil
	default: // HashSHA256 or "", checked by Validate
		sum := sha256.Sum256(input)
		return hex.EncodeToString(sum[:]), nil
	}
}
