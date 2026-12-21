package recognizers

import (
	"context"
	"fmt"
	"math/rand"
	"reflect"
	"strings"
	"testing"

	"github.com/anonde-io/anonde/analyzer"
)

// All UUIDs here are generated: random hex with the version and variant
// digits set per RFC 9562 §4.1 / §4.2. None identifies anything.

const genTestHex = "0123456789abcdef"

// genTestUUID returns a random 8-4-4-4-12 string with the given version digit
// (index 14) and variant digit (index 19).
func genTestUUID(rng *rand.Rand, version, variant byte) string {
	b := make([]byte, 32)
	for i := range b {
		b[i] = genTestHex[rng.Intn(16)]
	}
	b[12] = version
	b[16] = variant
	s := string(b)
	return s[0:8] + "-" + s[8:12] + "-" + s[12:16] + "-" + s[16:20] + "-" + s[20:32]
}

func genTestUUIDSpans(t *testing.T, text string) []string {
	t.Helper()
	res, err := NewUUIDRecognizer().Analyze(context.Background(), text, nil, "en")
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	var out []string
	for _, r := range res {
		if r.EntityType != "UUID" || r.RecognizerName != "UUIDRecognizer" || r.Score != genUUIDScore {
			t.Fatalf("unexpected result %+v", r)
		}
		out = append(out, text[r.Start:r.End])
	}
	return out
}

func TestUUID_AllVersionsAndVariants(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	for _, v := range []byte("12345678") {
		for _, variant := range []byte("89abAB") {
			u := genTestUUID(rng, v, variant)
			for _, form := range []string{u, strings.ToUpper(u)} {
				got := genTestUUIDSpans(t, "id "+form+" end")
				if len(got) != 1 || got[0] != form {
					t.Errorf("version %c variant %c: got %v, want [%s]", v, variant, got, form)
				}
			}
		}
	}
}

func TestUUID_RejectsWrongVersionOrVariant(t *testing.T) {
	rng := rand.New(rand.NewSource(2))
	for _, v := range []byte("09abcdefABCDEF") {
		u := genTestUUID(rng, v, '8')
		if got := genTestUUIDSpans(t, "id "+u); len(got) != 0 {
			t.Errorf("version %c accepted: %v", v, got)
		}
	}
	// NCS (0-7), Microsoft (c-d) and reserved (e-f) variants.
	for _, variant := range []byte("01234567cdefCDEF") {
		u := genTestUUID(rng, '4', variant)
		if got := genTestUUIDSpans(t, "id "+u); len(got) != 0 {
			t.Errorf("variant %c accepted: %v", variant, got)
		}
	}
}

func TestUUID_RejectsSentinelsAndWrongShapes(t *testing.T) {
	for _, text := range []string{
		"00000000-0000-0000-0000-000000000000",           // Nil UUID, RFC 9562 §5.9
		"ffffffff-ffff-ffff-ffff-ffffffffffff",           // Max UUID, RFC 9562 §5.10
		"FFFFFFFF-FFFF-FFFF-FFFF-FFFFFFFFFFFF",           // Max UUID, upper case
		"3f2b8c1e9d4a4f6b8e2a1c5d7f9a0b3e",               // 32 hex, no hyphens (MD5 shape)
		"3f2b8c1-9d4a-4f6b-8e2a-1c5d7f9a0b3e",            // 7-4-4-4-12
		"3f2b8c1e-9d4-4f6b-8e2a-1c5d7f9a0b3e",            // 8-3-4-4-12
		"3f2b8c1e-9d4a-4f6b-8e2a-1c5d7f9a0b3",            // last group 11
		"3f2b8c1e-9d4a-4f6b-8e2a-1c5d7f9a0b3ef",          // last group 13
		"a3f2b8c1e-9d4a-4f6b-8e2a-1c5d7f9a0b3e",          // first group 9
		"x3f2b8c1e-9d4a-4f6b-8e2a-1c5d7f9a0b3e",          // glued to a letter
		"3f2b8c1e-9d4a-4f6b-8e2a-1c5d7f9a0b3ex",          // glued to a letter
		"3g2b8c1e-9d4a-4f6b-8e2a-1c5d7f9a0b3e",           // non-hex digit
		"3f2b8c1e 9d4a 4f6b 8e2a 1c5d7f9a0b3e",           // spaces, not hyphens
		"Order 2026-12-21-0001-000000000042 shipped",     // date-ish hyphen run
		"ISBN 978-3-16-148410-0 and phone 030-1234-5678", // other hyphenated numbers
	} {
		if got := genTestUUIDSpans(t, text); len(got) != 0 {
			t.Errorf("%q: got %v, want none", text, got)
		}
	}
}

func TestUUID_Boundaries(t *testing.T) {
	const u = "3f2b8c1e-9d4a-4f6b-8e2a-1c5d7f9a0b3e"
	for _, tpl := range []string{
		"%s",
		"uuid: %s.",
		"{%s}",
		"urn:uuid:%s",
		`{"user_id":"%s"}`,
		"GET /users/%s/orders",
		"pvc-%s",
		"%s-backup.tar",
		"file_%s.log",
		"session=%s;",
		"(%s)",
		"'%s'",
		"\t%s\n",
	} {
		text := fmt.Sprintf(tpl, u)
		got := genTestUUIDSpans(t, text)
		if len(got) != 1 || got[0] != u {
			t.Errorf("%q: got %v, want [%s]", text, got, u)
		}
	}
}

func TestUUID_AdjacentAndRepeated(t *testing.T) {
	rng := rand.New(rand.NewSource(3))
	a, b := genTestUUID(rng, '4', 'a'), genTestUUID(rng, '7', '9')
	for _, text := range []string{a + "," + b, a + " " + b, a + "\n" + b, "[" + a + "][" + b + "]"} {
		got := genTestUUIDSpans(t, text)
		if len(got) != 2 || got[0] != a || got[1] != b {
			t.Errorf("%q: got %v, want [%s %s]", text, got, a, b)
		}
	}
}

// TestUUID_MultibyteOffsets checks byte offsets after multibyte runes, so a
// span always lands on the UUID and on UTF-8 boundaries.
func TestUUID_MultibyteOffsets(t *testing.T) {
	const u = "A7C3E0D2-51B4-4E8F-9A61-2C0B7D5E3F18"
	for _, prefix := range []string{"Müller → ", "日本語のID：", "🙂 ", "Größe_"} {
		text := prefix + u + " ✓"
		res, _ := NewUUIDRecognizer().Analyze(context.Background(), text, nil, "de")
		if len(res) != 1 {
			t.Fatalf("%q: %d results", text, len(res))
		}
		if res[0].Start != len(prefix) || text[res[0].Start:res[0].End] != u {
			t.Errorf("%q: span [%d,%d) = %q", text, res[0].Start, res[0].End, text[res[0].Start:res[0].End])
		}
	}
}

func TestUUID_ShortOrEmptyInput(t *testing.T) {
	for _, text := range []string{"", "-", strings.Repeat("a", 35)} {
		if got := genTestUUIDSpans(t, text); len(got) != 0 {
			t.Errorf("%q: %v", text, got)
		}
	}
}

// TestUUID_NoContextBoost pins the no-context-words decision: the engine's
// context enhancer must never lift a UUID above the wider spans it can sit in
// (see genUUIDScore).
func TestUUID_NoContextBoost(t *testing.T) {
	var rec analyzer.EntityRecognizer = NewUUIDRecognizer()
	if _, ok := rec.(analyzer.ContextProvider); ok {
		t.Fatal("UUIDRecognizer implements ContextProvider; a boosted UUID can evict a containing URL / NER span")
	}
	if rec.Name() != "UUIDRecognizer" || len(rec.SupportedEntities()) != 1 || rec.SupportedEntities()[0] != "UUID" {
		t.Fatalf("name/entity: %s %v", rec.Name(), rec.SupportedEntities())
	}
	if l := rec.SupportedLanguages(); len(l) != 1 || l[0] != "*" {
		t.Fatalf("languages: %v", l)
	}
}

// TestUUID_LosesToContainingSpans checks the score choice with the conflict
// resolver directly: a UUID never evicts a span that contains it, whether a
// pattern URL / EMAIL / SECRET or a GLiNER span at the shipped threshold.
// TestUUID_NeverOutscoresAThresholdSpan: GLiNER's per-class floors let ID
// and ORGANIZATION spans through at 0.30 and PERSON lower. A UUID that
// outscored one of them would drop it whole: the "jsmith-" of a wider PERSON
// span, or an ID span on exactly the UUID that a detect-only operator would
// then leave visible. The UUID never wins (RemoveConflicts' rule for UUID),
// and keeps only the stretch the other span does not cover.
func TestUUID_NeverOutscoresAThresholdSpan(t *testing.T) {
	const text = "user jsmith-3f2b8c1e-9d4a-4f6b-8e2a-1c5d7f9a0b3e logged in"
	us := strings.Index(text, "3f2b")
	uuid := analyzer.RecognizerResult{Start: us, End: us + 36, Score: genUUIDScore, EntityType: "UUID", RecognizerName: "UUIDRecognizer"}
	for _, other := range []analyzer.RecognizerResult{
		{Start: 5, End: us + 36, Score: 0.31, EntityType: "PERSON", RecognizerName: "GLiNERRecognizer"},
		{Start: 5, End: us + 36, Score: 0.30, EntityType: "PERSON", RecognizerName: "GLiNERRecognizer"},
		{Start: us, End: us + 36, Score: 0.31, EntityType: "ID", RecognizerName: "GLiNERRecognizer"},
		{Start: 5, End: us + 10, Score: 0.31, EntityType: "ORGANIZATION", RecognizerName: "GLiNERRecognizer"},
	} {
		want := []analyzer.RecognizerResult{other}
		if other.End < uuid.End {
			rest := uuid
			rest.Start = other.End
			want = append(want, rest)
		}
		for _, order := range [][]analyzer.RecognizerResult{{other, uuid}, {uuid, other}} {
			got := analyzer.RemoveConflicts(append([]analyzer.RecognizerResult(nil), order...))
			if !reflect.DeepEqual(got, want) {
				t.Errorf("%s %.2f [%d,%d): kept %+v, want %+v", other.EntityType, other.Score, other.Start, other.End, got, want)
			}
		}
	}
}

func TestUUID_LosesToContainingSpans(t *testing.T) {
	const text = "see api.example.com/v1/users/3f2b8c1e-9d4a-4f6b-8e2a-1c5d7f9a0b3e/orders"
	us := strings.Index(text, "3f2b")
	uuid := analyzer.RecognizerResult{Start: us, End: us + 36, Score: genUUIDScore, EntityType: "UUID", RecognizerName: "UUIDRecognizer"}
	for _, wide := range []analyzer.RecognizerResult{
		{Start: 4, End: len(text), Score: 0.40, EntityType: "URL", RecognizerName: "GLiNERRecognizer"},
		{Start: 4, End: len(text), Score: 0.40, EntityType: "ID", RecognizerName: "GLiNERPool"},
		{Start: 4, End: len(text), Score: 0.6, EntityType: "URL", RecognizerName: "URLRecognizer"},
		{Start: us, End: len(text), Score: 0.95, EntityType: "SECRET", RecognizerName: "SecretRecognizer"},
		{Start: us, End: us + 36, Score: 0.40, EntityType: "ID", RecognizerName: "GLiNERRecognizer"},
	} {
		for _, order := range [][]analyzer.RecognizerResult{{wide, uuid}, {uuid, wide}} {
			got := analyzer.RemoveConflicts(append([]analyzer.RecognizerResult(nil), order...))
			if len(got) != 1 || got[0] != wide {
				t.Errorf("wide %s/%s %.2f: kept %+v", wide.RecognizerName, wide.EntityType, wide.Score, got)
			}
		}
	}
}
