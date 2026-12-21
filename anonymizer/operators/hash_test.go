package operators

import (
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"math/rand"
	"strings"
	"testing"
)

// Test vectors were computed outside Go, with `printf '%s%s' TEXT SALT |
// shasum -a 256` (or -a 512), and cross-checked with Python
// hashlib.sha256(TEXT.encode() + SALT), the construction in Presidio's
// presidio_anonymizer/operators/hash.py. All values are synthetic.
const (
	hashTestSalt = "0123456789abcdef" // exactly MinHashSaltBytes
)

// TestHash_UnsaltedDefaultUnchanged pins the pre-salt output. Existing
// callers store and join on these digests, so the zero-value Hash must keep
// producing them byte for byte.
func TestHash_UnsaltedDefaultUnchanged(t *testing.T) {
	cases := []struct {
		op   Hash
		text string
		want string
	}{
		{Hash{}, "secret", "2bb80d537b1da3e38bd30361aa855686bde0eacd7162fef6a25fe97bf527a25b"},
		{Hash{HashType: HashSHA256}, "secret", "2bb80d537b1da3e38bd30361aa855686bde0eacd7162fef6a25fe97bf527a25b"},
		{Hash{HashType: HashSHA256}, "Müller", "a78429899bb825ce667d25d92e2cde488f8a7d6871bb2be7365601cad6b0a8f2"},
		{Hash{HashType: HashSHA512}, "secret", "bd2b1aaf7ef4f09be9f52ce2d8d599674d81aa9d6a4421696dc4d93dd0619d682ce56b4d64a9ef097761ced99e0f67265b5f76085e5b0ee7ca4696b2ad6fe2b2"},
	}
	for _, c := range cases {
		op := c.op
		got, err := op.Anonymize(c.text, "X")
		if err != nil {
			t.Fatalf("%s(%q): %v", c.op.HashType, c.text, err)
		}
		if got != c.want {
			t.Errorf("%s(%q) = %s, want %s", c.op.HashType, c.text, got, c.want)
		}
	}
}

// TestHash_UnsaltedMatchesPlainDigest checks the nil-salt path against a
// plain digest of the text over random inputs, including multibyte text and
// the empty string.
func TestHash_UnsaltedMatchesPlainDigest(t *testing.T) {
	rng := rand.New(rand.NewSource(9))
	pool := []rune("abcXYZ 0189-_@.äöüß日本€\t")
	for i := 0; i < 500; i++ {
		var b strings.Builder
		for n := rng.Intn(40); n > 0; n-- {
			b.WriteRune(pool[rng.Intn(len(pool))])
		}
		text := b.String()
		s256 := sha256.Sum256([]byte(text))
		s512 := sha512.Sum512([]byte(text))
		for _, c := range []struct {
			op   Hash
			want string
		}{
			{Hash{}, hex.EncodeToString(s256[:])},
			{Hash{HashType: HashSHA256}, hex.EncodeToString(s256[:])},
			{Hash{HashType: HashSHA512}, hex.EncodeToString(s512[:])},
		} {
			op := c.op
			got, err := op.Anonymize(text, "X")
			if err != nil || got != c.want {
				t.Fatalf("%q with %q: got %q, %v; want %q", text, c.op.HashType, got, err, c.want)
			}
		}
	}
}

func TestHash_SaltedVectors(t *testing.T) {
	cases := []struct {
		op   Hash
		text string
		want string
	}{
		{Hash{Salt: []byte(hashTestSalt)}, "secret", "b3a0a0fb0a0af630795840fadb081b58f8b07d6fc15c44bdeab93ba01197aa38"},
		{Hash{HashType: HashSHA256, Salt: []byte(hashTestSalt)}, "secret", "b3a0a0fb0a0af630795840fadb081b58f8b07d6fc15c44bdeab93ba01197aa38"},
		{Hash{HashType: HashSHA512, Salt: []byte(hashTestSalt)}, "secret", "bde54e0a84b018fef65e1b756882eeb03c2c4941f279f235d720bac491c11d9b2754983ab36fa845c845aff6092ec46e00cd224d5323c10a66da2ab2c489f8dc"},
		{Hash{Salt: []byte("pepper-for-tests-only")}, "Müller", "b6685bdea4abd41b9b50e0bb83793cecc70a62a7e3e9836f0289da239f68d836"},
		// Empty text: the digest is of the salt alone.
		{Hash{Salt: []byte(hashTestSalt)}, "", "9f9f5111f7b27a781f1f1ddde5ebc2dd2b796bfc7365c9c28b548e564176929f"},
	}
	for _, c := range cases {
		op := c.op
		got, err := op.Anonymize(c.text, "X")
		if err != nil {
			t.Fatalf("%q: %v", c.text, err)
		}
		if got != c.want {
			t.Errorf("%s salted(%q) = %s, want %s", c.op.HashType, c.text, got, c.want)
		}
	}
}

// TestHash_SaltChangesDigestDeterministically: a salt must change the digest
// (otherwise it protects nothing) and must keep it stable across calls (so
// values stay joinable).
func TestHash_SaltChangesDigestDeterministically(t *testing.T) {
	plain, _ := (&Hash{}).Anonymize("4111111111111111", "CREDIT_CARD")
	salted := &Hash{Salt: []byte(hashTestSalt)}
	a, err := salted.Anonymize("4111111111111111", "CREDIT_CARD")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := salted.Anonymize("4111111111111111", "CREDIT_CARD")
	if a == plain {
		t.Fatalf("salted digest equals the unsalted one: %s", a)
	}
	if a != b {
		t.Fatalf("salted digest not deterministic: %s vs %s", a, b)
	}
	other, _ := (&Hash{Salt: []byte("fedcba9876543210")}).Anonymize("4111111111111111", "CREDIT_CARD")
	if other == a {
		t.Fatalf("two different salts gave the same digest")
	}
}

func TestHash_SaltTooShortRejected(t *testing.T) {
	for _, salt := range [][]byte{
		{},                        // empty but set: must not silently fall back to unsalted
		[]byte(""),                // what []byte(os.Getenv("UNSET")) yields
		[]byte("short"),           // 5 bytes
		[]byte("0123456789abcde"), // 15 bytes, one short
	} {
		op := &Hash{Salt: salt}
		if err := op.Validate(); err == nil {
			t.Errorf("Validate accepted a %d-byte salt", len(salt))
		}
		if out, err := op.Anonymize("secret", "X"); err == nil {
			t.Errorf("Anonymize accepted a %d-byte salt, returned %q", len(salt), out)
		}
	}
	if err := (&Hash{Salt: []byte(hashTestSalt)}).Validate(); err != nil {
		t.Errorf("Validate rejected a %d-byte salt: %v", MinHashSaltBytes, err)
	}
	if err := (&Hash{}).Validate(); err != nil {
		t.Errorf("Validate rejected the zero value: %v", err)
	}
}

func TestHash_UnknownTypeRejected(t *testing.T) {
	for _, op := range []*Hash{
		{HashType: "md5"},
		{HashType: "md5", Salt: []byte(hashTestSalt)},
	} {
		if err := op.Validate(); err == nil {
			t.Errorf("Validate accepted hash type %q", op.HashType)
		}
		if _, err := op.Anonymize("secret", "X"); err == nil || !strings.Contains(err.Error(), "unsupported hash type") {
			t.Errorf("Anonymize with %q: err = %v, want unsupported hash type", op.HashType, err)
		}
	}
}

// TestHash_DoesNotMutateSalt guards against append writing into the caller's
// salt backing array.
func TestHash_DoesNotMutateSalt(t *testing.T) {
	buf := make([]byte, MinHashSaltBytes, 64)
	copy(buf, hashTestSalt)
	op := &Hash{Salt: buf}
	first, _ := op.Anonymize("alpha", "X")
	if _, err := op.Anonymize("a much longer value that would overflow a small buffer", "X"); err != nil {
		t.Fatal(err)
	}
	if string(buf) != hashTestSalt || string(buf[:cap(buf)][MinHashSaltBytes:MinHashSaltBytes+5]) != "\x00\x00\x00\x00\x00" {
		t.Fatalf("salt buffer modified")
	}
	again, _ := op.Anonymize("alpha", "X")
	if again != first {
		t.Fatalf("digest changed between calls: %s vs %s", first, again)
	}
}
