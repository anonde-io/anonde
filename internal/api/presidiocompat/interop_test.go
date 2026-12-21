package presidiocompat

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"reflect"
	"testing"
)

// testdata/presidio_vectors.json was generated once by running real
// presidio-anonymizer (version and inputs in its "generator" block) in a
// throwaway virtualenv outside the repo; only the vectors are committed.
// IVs and salts in the deterministic cases came from detStream, which
// replaced os.urandom inside Presidio's aes_cipher and hash modules.

type presidioVectors struct {
	EncryptFixedIV []struct {
		Key        string `json:"key"`
		IVHex      string `json:"iv_hex"`
		Plaintext  string `json:"plaintext"`
		Ciphertext string `json:"ciphertext"`
	} `json:"encrypt_fixed_iv"`
	PresidioCiphertexts []struct {
		Key, Plaintext, Ciphertext string
	} `json:"presidio_ciphertexts"`
	HashSalted []struct {
		Text     string `json:"text"`
		HashType string `json:"hash_type"`
		Salt     string `json:"salt"`
		Hash     string `json:"hash"`
	} `json:"hash_salted"`
	HashRandomSalt []struct {
		Text     string `json:"text"`
		HashType string `json:"hash_type"`
		SaltHex  string `json:"salt_hex"`
		Hash     string `json:"hash"`
	} `json:"hash_random_salt"`
	AnonymizeREST   []restCase `json:"anonymize_rest"`
	DeanonymizeREST []restCase `json:"deanonymize_rest"`
	DenyList        []struct {
		Text  string   `json:"text"`
		Terms []string `json:"terms"`
		Flags int      `json:"flags"`
		Spans [][2]int `json:"spans"`
	} `json:"deny_list"`
}

type restCase struct {
	Name       string          `json:"name"`
	Path       string          `json:"path"`
	Status     int             `json:"status"`
	Request    json.RawMessage `json:"request"`
	RawRequest *string         `json:"raw_request"`
	Response   json.RawMessage `json:"response"`
}

func loadVectors(t *testing.T) presidioVectors {
	t.Helper()
	raw, err := os.ReadFile("testdata/presidio_vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var v presidioVectors
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

// detStream is the generator's os.urandom stand-in: byte i of the stream
// is (31*i + 7) mod 256.
type detStream struct{ pos int }

func (d *detStream) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = byte((d.pos*31 + 7) & 0xFF)
		d.pos++
	}
	return len(p), nil
}

func TestEncrypt_ByteForByteWithPresidio(t *testing.T) {
	v := loadVectors(t)
	if len(v.EncryptFixedIV) == 0 {
		t.Fatal("no encrypt vectors")
	}
	for _, c := range v.EncryptFixedIV {
		iv, err := hex.DecodeString(c.IVHex)
		if err != nil {
			t.Fatal(err)
		}
		got, err := aesCBCEncrypt([]byte(c.Key), c.Plaintext, bytes.NewReader(iv))
		if err != nil {
			t.Fatalf("encrypt %q: %v", c.Plaintext, err)
		}
		if got != c.Ciphertext {
			t.Errorf("encrypt key=%d bytes %q:\n got %s\nwant %s", len(c.Key), c.Plaintext, got, c.Ciphertext)
		}
	}
}

func TestDecrypt_PresidioCiphertexts(t *testing.T) {
	v := loadVectors(t)
	if len(v.PresidioCiphertexts) == 0 {
		t.Fatal("no ciphertext vectors")
	}
	for _, c := range v.PresidioCiphertexts {
		got, err := aesCBCDecrypt([]byte(c.Key), c.Ciphertext)
		if err != nil {
			t.Fatalf("decrypt %q: %v", c.Ciphertext, err)
		}
		if got != c.Plaintext {
			t.Errorf("decrypt key=%d bytes: got %q, want %q", len(c.Key), got, c.Plaintext)
		}
	}
	for _, c := range v.EncryptFixedIV {
		got, err := aesCBCDecrypt([]byte(c.Key), c.Ciphertext)
		if err != nil || got != c.Plaintext {
			t.Errorf("decrypt fixed-IV %q: got %q, %v", c.Plaintext, got, err)
		}
	}
}

func TestHash_ByteForByteWithPresidio(t *testing.T) {
	v := loadVectors(t)
	s := newServer(Deps{})
	for _, c := range v.HashSalted {
		op, aerr := s.newHash(params{"hash_type": jsonString(c.HashType), "salt": jsonString(c.Salt)})
		if aerr != nil {
			t.Fatal(aerr)
		}
		got, aerr := op.apply(c.Text, "X")
		if aerr != nil || got != c.Hash {
			t.Errorf("hash %s salt=%q %q: got %s (%v), want %s", c.HashType, c.Salt, c.Text, got, aerr, c.Hash)
		}
	}
	for _, c := range v.HashRandomSalt {
		salt, _ := hex.DecodeString(c.SaltHex)
		s.rand = bytes.NewReader(salt)
		op, aerr := s.newHash(params{"hash_type": jsonString(c.HashType)})
		if aerr != nil {
			t.Fatal(aerr)
		}
		got, aerr := op.apply(c.Text, "X")
		if aerr != nil || got != c.Hash {
			t.Errorf("hash %s random salt %q: got %s (%v), want %s", c.HashType, c.Text, got, aerr, c.Hash)
		}
	}
}

func jsonString(s string) json.RawMessage {
	b, _ := json.Marshal(s)
	return b
}

// restDeviations lists the golden cases where anonde deliberately answers
// differently from Presidio (documented in docs/PRESIDIO_COMPAT.md):
// Presidio answers 500 "Internal server error" for input that cannot be
// decrypted or has no deanonymizer, anonde 422 with the reason; Flask's
// wording for a non-JSON body differs from anonde's.
var restDeviations = map[string]struct {
	status       int
	checkMessage bool
}{
	"err_not_json":        {http.StatusBadRequest, false},
	"err_wrong_key":       {http.StatusUnprocessableEntity, false},
	"err_no_deanonymizer": {http.StatusUnprocessableEntity, false},
}

// TestREST_GoldensFromPresidio replays every request Presidio's own Flask
// app answered and compares status and body. Successful bodies must match
// exactly, including item offsets (code points) and encrypt / hash output
// under the generator's deterministic IV and salt stream.
func TestREST_GoldensFromPresidio(t *testing.T) {
	v := loadVectors(t)
	cases := append(append([]restCase(nil), v.AnonymizeREST...), v.DeanonymizeREST...)
	if len(cases) < 20 {
		t.Fatalf("only %d REST goldens", len(cases))
	}
	for _, c := range cases {
		t.Run(c.Path+"/"+c.Name, func(t *testing.T) {
			s := newServer(Deps{})
			s.rand = &detStream{}
			body := string(c.Request)
			if c.RawRequest != nil {
				body = *c.RawRequest
			}
			rec := serve(t, s, http.MethodPost, c.Path, body)
			wantStatus, checkMsg := c.Status, true
			if d, ok := restDeviations[c.Name]; ok {
				wantStatus, checkMsg = d.status, d.checkMessage
			}
			if rec.Code != wantStatus {
				t.Fatalf("status %d, want %d; body %s", rec.Code, wantStatus, rec.Body.String())
			}
			var got, want any
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatalf("body is not JSON: %v: %s", err, rec.Body.String())
			}
			if err := json.Unmarshal(c.Response, &want); err != nil {
				t.Fatal(err)
			}
			if rec.Code >= 400 {
				msg, _ := got.(map[string]any)["error"].(string)
				if msg == "" {
					t.Fatalf("error body without message: %s", rec.Body.String())
				}
				if checkMsg && !reflect.DeepEqual(got, want) {
					t.Errorf("error body\n got %v\nwant %v", got, want)
				}
				return
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("body mismatch\n got %s\nwant %s", rec.Body.String(), string(c.Response))
			}
		})
	}
}

// TestDenyList_MatchesPresidioRegex compares the RE2 deny-list matcher
// with spans Presidio's own deny-list regex produced (Python `regex`
// module), in code points: Unicode word boundaries, case folding of ẞ, ſ,
// the Kelvin sign, the Turkish dotted and dotless i, and Greek final
// sigma.
func TestDenyList_MatchesPresidioRegex(t *testing.T) {
	v := loadVectors(t)
	if len(v.DenyList) == 0 {
		t.Fatal("no deny-list vectors")
	}
	for _, c := range v.DenyList {
		p, aerr := compileDenyList(c.Terms, c.Flags, "test", &sourceBudget{})
		if aerr != nil {
			t.Fatalf("%v: %v", c.Terms, aerr)
		}
		spans, err := denyListMatches(p.re, c.Text, nil)
		if err != nil {
			t.Fatal(err)
		}
		got := byteSpansToRunes(c.Text, spans)
		if len(got) == 0 && len(c.Spans) == 0 {
			continue
		}
		if !reflect.DeepEqual(got, c.Spans) {
			t.Errorf("text %q terms %v flags %d:\n got %v\nwant %v", c.Text, c.Terms, c.Flags, got, c.Spans)
		}
	}
}
