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

// MinHashSaltBytes is the shortest salt Hash accepts (128 bits), the same
// floor Presidio's hash operator enforces on a caller-supplied salt.
const MinHashSaltBytes = 16

// Hash replaces PII with the hex digest of its hash.
//
// Without a salt the digest is a pure function of the text, so it is
// reversible by brute force whenever the input space is small: an attacker
// who sees an unsalted SHA-256 of a phone number, a date of birth, a postal
// code, a national ID or any other low-entropy identifier can hash every
// candidate value and look the digest up. Hashing alone is not anonymization
// for such values. Set Salt to a secret, per-deployment value, and keep it
// away from the hashed output: a salt stored next to the data it protects
// does not stop that attack.
//
// The zero value (nil Salt) keeps the original unsalted output byte for
// byte; existing callers depend on it. Adding a salt changes every digest.
type Hash struct {
	// HashType is the algorithm to use (default: sha256).
	HashType HashType

	// Salt, when non-nil, is appended to the UTF-8 bytes of the text before
	// hashing: hex(H(text || Salt)). This is the construction Presidio's hash
	// operator uses with a caller-supplied salt, so for the same text, salt
	// and hash type both tools return the same digest. The same salt always
	// gives the same digest for the same text, so values stay joinable across
	// documents and runs (Presidio's default instead draws a random salt per
	// entity, which makes the output unlinkable and not reproducible).
	//
	// Only a nil Salt selects the unsalted digest. A non-nil Salt shorter
	// than MinHashSaltBytes is rejected, including an empty one, so a salt
	// read from an unset environment variable fails loudly instead of
	// silently producing unsalted, brute-forceable digests.
	Salt []byte
}

func (h *Hash) Name() string { return "hash" }

// Validate reports a configuration Anonymize would reject: an unknown
// HashType, or a non-nil Salt shorter than MinHashSaltBytes. Call it when the
// operator is configured, to fail before any text is processed.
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
