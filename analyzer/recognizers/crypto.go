package recognizers

import (
	"context"
	"crypto/sha256"
	"regexp"
	"strings"

	"golang.org/x/crypto/blake2b"

	"github.com/anonde-io/anonde/analyzer"
)

var (
	// Bitcoin legacy (P2PKH/P2SH) addresses; base58, 25–34 chars, leading "1" or "3".
	btcRE = regexp.MustCompile(`\b[13][a-km-zA-HJ-NP-Z1-9]{25,34}\b`)
	// Bitcoin bech32 (segwit); leading "bc1" then 6–87 lowercase base32 chars.
	bech32RE = regexp.MustCompile(`\bbc1[ac-hj-np-z02-9]{6,87}\b`)
	// Ethereum addresses; fixed-length hex.
	ethRE = regexp.MustCompile(`\b0x[0-9a-fA-F]{40}\b`)
	// Nano (XNO) addresses; "nano_" (or legacy "xrb_") then 60 chars of
	// Nano's base32 alphabet (no 0, 2, l, v).
	nanoRE = regexp.MustCompile(`\b(?:nano|xrb)_[13][13-9a-km-uw-z]{59}\b`)
)

// CryptoRecognizer detects cryptocurrency wallet addresses with format-aware
// score adjustment:
//
//   - Ethereum 0x-addresses: pure-format match, no checksum (EIP-55 mixed-case
//     checksumming is non-standard for many real-world emissions). Score 0.9.
//   - Bitcoin bech32: leading "bc1" + base32 charset. Score 0.85 (no checksum
//     verification yet; pull request welcome).
//   - Bitcoin legacy (P2PKH/P2SH): Base58Check validated. Score 1.0 on pass,
//     finding dropped on fail. This eliminates the bulk of false positives,
//     the 25–34 base58 character pattern is otherwise loose enough to match
//     random hashes / IDs that aren't real Bitcoin addresses.
//   - Nano (XNO) "nano_" / "xrb_" addresses: Blake2b-40 checksum validated.
//     Score 1.0 on pass, 0.85 on fail (the prefix plus 60 base32 characters
//     is specific enough that a bad checksum is most likely a typo or OCR
//     error in a real address, so it is still redacted).
type CryptoRecognizer struct{}

func NewCryptoRecognizer() *CryptoRecognizer { return &CryptoRecognizer{} }

func (c *CryptoRecognizer) Name() string                 { return "CryptoRecognizer" }
func (c *CryptoRecognizer) SupportedEntities() []string  { return []string{"CRYPTO"} }
func (c *CryptoRecognizer) SupportedLanguages() []string { return []string{"*"} }

// ContextKeywords implements analyzer.ContextProvider.
func (c *CryptoRecognizer) ContextKeywords() map[string][]string {
	return map[string][]string{
		"CRYPTO": {"wallet", "btc", "bitcoin", "eth", "ethereum", "crypto", "address"},
	}
}

func (c *CryptoRecognizer) Analyze(_ context.Context, text string, _ []string, _ string) ([]analyzer.RecognizerResult, error) {
	var results []analyzer.RecognizerResult

	for _, m := range ethRE.FindAllStringIndex(text, -1) {
		results = append(results, analyzer.RecognizerResult{
			Start: m[0], End: m[1], Score: 0.9,
			EntityType: "CRYPTO", RecognizerName: "CryptoRecognizer",
		})
	}
	for _, m := range bech32RE.FindAllStringIndex(text, -1) {
		results = append(results, analyzer.RecognizerResult{
			Start: m[0], End: m[1], Score: 0.85,
			EntityType: "CRYPTO", RecognizerName: "CryptoRecognizer",
		})
	}
	for _, m := range btcRE.FindAllStringIndex(text, -1) {
		candidate := text[m[0]:m[1]]
		if !validateBase58Check(candidate) {
			continue
		}
		results = append(results, analyzer.RecognizerResult{
			Start: m[0], End: m[1], Score: 1.0,
			EntityType: "CRYPTO", RecognizerName: "CryptoRecognizer",
		})
	}
	for _, m := range nanoRE.FindAllStringIndex(text, -1) {
		score := 0.85
		if validateNanoChecksum(text[m[0]:m[1]]) {
			score = 1.0
		}
		results = append(results, analyzer.RecognizerResult{
			Start: m[0], End: m[1], Score: score,
			EntityType: "CRYPTO", RecognizerName: "CryptoRecognizer",
		})
	}
	return results, nil
}

// nanoAlphabet is Nano's base32 alphabet.
const nanoAlphabet = "13456789abcdefghijkmnopqrstuwxyz"

// validateNanoChecksum returns true if `s` ("nano_" or "xrb_" + 60 chars)
// carries a valid Nano checksum. The 60 characters encode 4 zero padding
// bits, the 256-bit public key and a 40-bit checksum, which is the
// Blake2b-40 digest of the public key in reversed byte order.
func validateNanoChecksum(s string) bool {
	body, ok := strings.CutPrefix(s, "nano_")
	if !ok {
		body, ok = strings.CutPrefix(s, "xrb_")
	}
	if !ok || len(body) != 60 {
		return false
	}
	// 4 padding bits + 60*5 bits = 304 bits = 38 bytes.
	var raw [38]byte
	acc, bits, n := uint32(0), uint(4), 0
	for i := 0; i < len(body); i++ {
		v := strings.IndexByte(nanoAlphabet, body[i])
		if v < 0 {
			return false
		}
		acc = acc<<5 | uint32(v)
		bits += 5
		for bits >= 8 {
			bits -= 8
			raw[n] = byte(acc >> bits)
			n++
		}
		acc &= 1<<bits - 1
	}
	if raw[0] != 0 { // padding bits must be zero
		return false
	}
	h, err := blake2b.New(5, nil)
	if err != nil {
		return false
	}
	h.Write(raw[1:33])
	sum := h.Sum(nil)
	for i := 0; i < 5; i++ {
		if raw[33+i] != sum[4-i] {
			return false
		}
	}
	return true
}

// validateBase58Check returns true if `s` is a valid base58-encoded payload
// whose final 4 bytes equal SHA-256(SHA-256(prefix)); Bitcoin's legacy
// address checksum. Used to reject random base58-shaped strings that aren't
// real wallet addresses.
func validateBase58Check(s string) bool {
	decoded, ok := base58Decode(s)
	if !ok || len(decoded) < 5 {
		return false
	}
	payload := decoded[:len(decoded)-4]
	check := decoded[len(decoded)-4:]
	first := sha256.Sum256(payload)
	second := sha256.Sum256(first[:])
	return string(check) == string(second[:4])
}

// base58 alphabet (Bitcoin variant; no 0/O/I/l).
const base58Alphabet = "123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz"

var base58Index [128]int8

func init() {
	for i := range base58Index {
		base58Index[i] = -1
	}
	for i := 0; i < len(base58Alphabet); i++ {
		base58Index[base58Alphabet[i]] = int8(i)
	}
}

// base58Decode decodes Bitcoin-style base58 into bytes. Returns (nil, false)
// for any input outside the alphabet.
//
// Standard formulation: count leading '1's (representing leading zero
// bytes), then accumulate the remaining digits as a base-58 big integer
// and convert to base-256.
func base58Decode(s string) ([]byte, bool) {
	if len(s) == 0 {
		return nil, false
	}
	leadingZeros := 0
	for leadingZeros < len(s) && s[leadingZeros] == '1' {
		leadingZeros++
	}
	// Big-endian base-256 accumulator. Allocate generously: a base-58
	// digit contributes ~log256(58) ≈ 0.733 bytes per char.
	size := (len(s)-leadingZeros)*733/1000 + 1
	buf := make([]byte, size)
	for i := leadingZeros; i < len(s); i++ {
		c := s[i]
		if c >= 128 || base58Index[c] < 0 {
			return nil, false
		}
		carry := int(base58Index[c])
		for j := size - 1; j >= 0; j-- {
			carry += 58 * int(buf[j])
			buf[j] = byte(carry % 256)
			carry /= 256
		}
		if carry != 0 {
			return nil, false
		}
	}
	// Strip leading bytes that ended up zero (unused capacity).
	first := 0
	for first < len(buf) && buf[first] == 0 {
		first++
	}
	out := make([]byte, leadingZeros+(len(buf)-first))
	// Each leading '1' encodes one leading zero byte.
	for i := 0; i < leadingZeros; i++ {
		out[i] = 0
	}
	copy(out[leadingZeros:], buf[first:])
	return out, true
}
