package recognizers

import (
	"context"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/anonde-io/anonde/analyzer"
)

// DEClinicalIDRecognizer detects German clinical identifiers. GraSCCo shows
// three shapes that account for nearly all gold ID spans:
//
//  1. Keyword-anchored long alphanumerics:
//     Fallnummer: 23346011        FN: 445544767
//     Fall-Nr. 6733340001         E-Nr.: 17217277
//     SV Nr.: 4445311299          Patient-ID: A-202344102
//     Fallzahl: 103354008         Fall: 102341651622
//
//  2. Station / ward / room identifiers:
//     Station A33                 Onkologie-Ambulanz 3
//     chirurgischen Ambulanz CH12 Intensivstation I03
//     Station 4A                  Station O-11           OP II
//
//  3. Histology / lab specimen codes (slash-separated):
//     Histologie (H25440/51)
//
// Patterns ordered most-specific first; the analyzer's conflict resolver
// keeps higher-scored matches when they overlap. Standalone pure-numeric
// IDs without an anchoring keyword are intentionally NOT emitted; too
// many false positives on lab values, dosages, and document numbers in
// unanchored positions.

var (
	// Keyword-anchored IDs. Capturing group 1 is the value.
	// Value shape: 0-4 leading uppercase letters (+ optional hyphen) then
	// a digit, then 1-14 more alphanumeric / hyphen / slash chars. The
	// 0-4 leading-letter range covers bare numerics ("23346011"), single
	// letter ("A-202344102"), two letters ("KL699820", "HN999999"), and
	// three letters ("PAT-202344102").
	deClinicalIDKeywordRE = regexp.MustCompile(
		`\b(?:` +
			// German clinical keywords
			`Fall(?:[-\s]?(?:Nr|nummer|zahl))|` +
			`FN|` +
			`E[-\s]?Nr|` +
			`SV[-\s]?Nr|` +
			`MRN|` +
			`Versicherten(?:[-\s]?nummer|[-\s]?nr)|` +
			`Krankenversicherten(?:[-\s]?nummer|[-\s]?nr)|` +
			`Akten(?:zeichen|nummer)|` +
			`Gesch[äa]ftszeichen|` +
			`Patient(?:en)?[-\s]?(?:Nr|nummer|ID)|` +
			`Pat\.[-\s]?ID|` +
			`Aufnahme(?:[-\s]?Nr|[-\s]?nummer)|` +
			`Versicherungs(?:[-\s]?Nr|[-\s]?nummer)|` +
			`Bericht[-\s]?Nr|` +
			`Auftrag(?:s[-\s]?Nr)?|` +
			`ID(?:[-\s]?(?:Nr|nummer))?|` +
			`Fall|` +
			// German finance / banking keywords. "KD-6556039" after
			// "Kundennummer:" was a missed-ID family across finance_de.
			`Kunden(?:[-\s]?(?:nummer|Nr))|` +
			`Kontonummer|` +
			`Konto[-\s]?Nr|` +
			`Kontoauszug(?:[-\s]?Nr)?|` +
			`Vertrag(?:s[-\s]?Nr|s[-\s]?nummer)|` +
			`Rechnung(?:s[-\s]?Nr|s[-\s]?nummer)|` +
			`Bestell(?:[-\s]?(?:nummer|Nr))|` +
			// German legal IDs. "Az.:" / "Aktenzeichen" is the universal
			// abbreviation for court case numbers. "RA-NR" /
			// "Rechtsanwaltsnummer" is the German bar-registry number
			// printed on lawyer letterheads.
			`Az\.?|` +
			`RA[-\s]?NR|` +
			`Rechtsanwalt(?:s)?[-\s]?(?:nummer|Nr)|` +
			`Notar(?:s)?[-\s]?(?:nummer|Nr)|` +
			// English keywords; same shape, different vocabulary. "MRN" is
			// already covered above (universal abbreviation); these add the
			// long forms common in US/UK clinical documents.
			`Medical[ \t]+Record(?:[ \t]*(?:Number|No\.?|#))?|` +
			`Med[ \t]+Rec(?:ord)?(?:[ \t]*(?:Number|No\.?|#))?|` +
			`Account(?:[ \t]*(?:Number|No\.?|#))?|` +
			`Customer(?:[ \t]*(?:Number|No\.?|#|ID))?|` +
			`Invoice(?:[ \t]*(?:Number|No\.?|#))?|` +
			`Encounter(?:[ \t]*(?:Number|No\.?|#|ID))?` +
			`)` +
			// Any sequence of separator chars (whitespace, ., :, ;, tab)
			// order-agnostic so we match "Nr.: ", "Nr: ", " :", "\t", "-Nr.\t", etc.
			`[\s.:;,\t]*` +
			// Value: 0-4 leading letters, optional hyphen, then digit
			// + alphanumeric/hyphen tail. Slash is INTENTIONALLY excluded
			// from the tail; including it lets the match eat into an
			// adjacent date ("K46473874/26.12.2022" became
			// "K46473874/26" which then loses the conflict pass to the
			// stronger DATE_TIME finding on the date suffix). Slash-
			// containing IDs are handled by the dedicated histology
			// regex `deClinicalIDHistRE`.
			`([A-Z]{0,4}-?\d[\dA-Z-]{1,14})\b`,
	)

	// Number labels of German health and pension insurance: LANR
	// (lebenslange Arztnummer), KVNR (Krankenversichertennummer), BSNR
	// (Betriebsstättennummer), RVNR (Rentenversicherungsnummer), and the
	// long forms Arztnummer / Arzt-Nr. and Betriebsstättennummer. The
	// checksum recognizers in de_ids_*.go report a valid number under its
	// own type at a higher score, so this anchor only matters for a number
	// that fails its checksum (a typo, a pseudo-number): it is still
	// redacted, as a generic ID. Capturing group 1 is the value: the
	// grouped RVNR form "65 170892 W 538" (VKVV § 2, single blanks, as
	// deIDsRVNRRE allows) when there is a blank in it, else the value shape
	// of deClinicalIDKeywordRE. Between label and value: blanks and the
	// punctuation of "Krankenversichertennummer (KVNR): …", "KVNR = …",
	// "BSNR #…", "LANR – …" and JSON ("LANR": "…").
	deClinicalIDNumberLabelRE = regexp.MustCompile(
		`\b(?i:LANR|KVNR|BSNR|RVNR|Arzt[-\s]?(?:nummer|Nr)|Betriebsst(?:ä|ae)tten[-\s]?(?:nummer|Nr))` +
			`[\s.:;,=#"'()\[\]\-–]*` +
			`(\d{2} \d{6} ?[A-Z] ?\d{3}|\d{8} [A-Z] ?\d{3}|\d{8}[A-Z] \d{3}|[A-Z]{0,4}-?\d[\dA-Z-]{1,14})\b`,
	)

	// German court-case number shape (Aktenzeichen). Examples:
	//   "10 Ls 296/22"   "25 VIII 24/22"   "4 VII 532/21"
	// The Roman-numeral chamber notation is distinctive enough that the
	// shape itself is self-anchoring; it's vanishingly rare in clinical
	// text, lab reports, or news prose. Two variants:
	//   (a) keyword-anchored (Az / Aktenzeichen / Geschäftszeichen),
	//       highest confidence, used when the document signals "this is a
	//       case number" up front.
	//   (b) shape-only, requiring the Roman-numeral chamber form OR a
	//       1-3 letter CamelCase chamber abbreviation ("Ls", "Or", "Kls").
	//       Lower score so contradictory stronger signals can override.
	deCaseNumberAnchoredRE = regexp.MustCompile(
		`(?:Az\.?|Aktenzeichen|Gesch[äa]ftszeichen)[\s.:;,\t]*` +
			`(\d{1,4}[ \t]+(?:[A-Z][a-zA-Z]{0,5}|[IVX]{1,5})[ \t]+\d{1,5}/\d{2,4})\b`,
	)
	deCaseNumberShapeRE = regexp.MustCompile(
		`\b\d{1,4}[ \t]+(?:[A-Z][a-z]{0,3}|[IVX]{2,5})[ \t]+\d{1,5}/\d{2,4}\b`,
	)

	// Station / ward / OP / outpatient-clinic identifiers. The trigger
	// word strongly implies the next token is a room/unit code. Captures
	// short alphanumerics, optionally hyphenated (e.g. "O-11", "KJPP-2",
	// "5A", "302").
	deClinicalIDStationRE = regexp.MustCompile(
		`\b(?:` +
			// German triggers
			`Station|` +
			`Ambulanz|` +
			`Onkologie-?Ambulanz|` +
			`Onkologie|` +
			`Intensivstation|` +
			`Normalstation|` +
			`chirurgisch(?:en|er)?\s+(?:Klinik\s*-?\s*)?(?:Ambulanz|Station)|` +
			`OP|` +
			`Bett|` +
			`Zimmer|` +
			`Etage|` +
			`Gebäude|` +
			// English triggers; same intent.
			`Ward|Room|Unit|Bed|Floor|Suite|ICU|NICU|PICU|Emergency` +
			`)\s+` +
			`([A-Z]{1,4}-?\d{1,4}|\d{1,4}[A-Z]?(?:-\d{1,4})?|[IVX]{1,4})\b`,
	)

	// Histology / lab specimen codes: optional letter + digits + slash + digits.
	deClinicalIDHistRE = regexp.MustCompile(
		`\b[A-Z]\d{3,6}/\d{1,4}\b`,
	)

	// Standalone customer / contract / order identifiers; uppercase letter
	// prefix, hyphen-or-no-hyphen, 4-12 digits. Covers banking-statement
	// surfaces like "KD-6556039", "KDNR 987654321", "D17311590" where the
	// id is printed standalone in a header column without a "Kundennummer:"
	// keyword anchor nearby. Tightly bounded so it doesn't fire on every
	// "A12" or "X999" in clinical lab values: prefix is 2-5 letters and the
	// digit tail is 6-12 digits (so 4-digit doc-section markers stay safe).
	deStandaloneCustomerIDRE = regexp.MustCompile(
		`\b(?:KD|KDNR|KND|KU|KUNR|KN|VTR|VTRG|RG|BST|ORD)[-\s]?\d{6,12}\b`,
	)

	// A German compound ending in "nummer" or "-Nr." names an identifier:
	// Mieternummer, Mieter-Nr., Objektnummer, Mitgliedsnummer. The value may
	// continue after a dot in groups of three or more digits, as in
	// "7731.20488"; shorter groups would take in a date or an amount.
	// Capturing group 1 is the value.
	deCompoundNumberLabelRE = regexp.MustCompile(
		`\b[A-ZÄÖÜ][a-zäöüß]+(?:nummer|-Nr\b)[\s.:;,\t]*` +
			`([A-Z]{0,4}-?\d[\dA-Z-]{1,14}(?:\.\d{3,})*)\b`,
	)

	// A bare group of digits right after a value: the value is the first
	// group of a spaced number (a phone or account number), which other
	// recognizers cover whole. A following date is not such a group.
	deNextDigitGroupRE = regexp.MustCompile(`^[ \t]+\d+(?:\s|$)`)

	// deClinicalIDNextGroupRE: a digit group right after a value, across
	// blanks and at most one ")", "]" or "/" (used by the number-label
	// anchors, whose separator takes "(").
	deClinicalIDNextGroupRE = regexp.MustCompile(`^[)\]/]?[ \t]*\d`)

	// deClinicalIDFullShapeRE: a value that has the full shape of one of
	// the labelled numbers (LANR or BSNR: nine digits; KVNR: a letter and
	// nine digits; RVNR: 2 + 6 digits, a letter, 3 digits, compact or
	// grouped), so a digit group after it is not more of the same number.
	deClinicalIDFullShapeRE = regexp.MustCompile(`^(?:\d{9}|[A-Z]\d{9}|\d{2} ?\d{6} ?[A-Z] ?\d{3})$`)
)

// DEClinicalIDRecognizer is the concrete recognizer type.
type DEClinicalIDRecognizer struct{}

// NewDEClinicalIDRecognizer constructs the recognizer.
func NewDEClinicalIDRecognizer() *DEClinicalIDRecognizer { return &DEClinicalIDRecognizer{} }

// Name returns the recognizer name used in logs and conflict resolution.
func (r *DEClinicalIDRecognizer) Name() string { return "DEClinicalIDRecognizer" }

// SupportedEntities returns the entity types this recognizer emits.
func (r *DEClinicalIDRecognizer) SupportedEntities() []string { return []string{"ID"} }

// SupportedLanguages returns the languages this recognizer applies to.
// Both; despite the DE prefix in the name, the keyword set is bilingual:
// universal abbreviations (MRN, FN, Patient-ID, ID, histology codes) work
// in any language, and German/English long forms cover both clinical-text
// styles. Renaming would require touching every call site; kept as-is.
func (r *DEClinicalIDRecognizer) SupportedLanguages() []string { return []string{"de", "en"} }

// Analyze scans text for the three ID shapes and emits the VALUE portion
// of each (not the trigger keyword).
func (r *DEClinicalIDRecognizer) Analyze(_ context.Context, text string, _ []string, _ string) ([]analyzer.RecognizerResult, error) {
	if text == "" {
		return nil, nil
	}
	var out []analyzer.RecognizerResult

	// 1. Keyword-anchored. Submatch group 1 = value.
	for _, m := range deClinicalIDKeywordRE.FindAllStringSubmatchIndex(text, -1) {
		if len(m) < 4 || m[2] < 0 {
			continue
		}
		out = append(out, analyzer.RecognizerResult{
			Start:          m[2],
			End:            m[3],
			Score:          0.85,
			EntityType:     "ID",
			RecognizerName: r.Name(),
		})
	}

	// 1b. Health and pension insurance number labels. A value with fewer
	// than seven digits is a description of the number, not the number
	// ("LANR (9-stellig)", "KVNR (10 Stellen)"). A value followed by another
	// digit group, also across ")" or "/", is skipped, as in step 6, unless
	// it has the full shape of a labelled number: it is the first group of
	// a longer number (a phone number after the label, "BSNR (030) 1234567",
	// "LANR: 030-1234567 89"), and an ID over it would take that part of
	// the phone number under the wrong type. A full-shape value is a number on its
	// own and is kept ("KVNR: Q482073155 2 Kinder"). A value inside a URL
	// ("?kvnr=…", "#…") is skipped as the German ID recognizers skip it
	// (deIDsURLs): URLRecognizer covers the whole URL, and a higher-scored ID
	// inside it would take that part of the URL under the wrong type.
	var labelURLs deIDsURLIndex
	labelURLsDone := false
	for _, m := range deClinicalIDNumberLabelRE.FindAllStringSubmatchIndex(text, -1) {
		v := text[m[2]:m[3]]
		if deClinicalIDDigits(v) < 7 {
			continue
		}
		if deClinicalIDNextGroupRE.MatchString(text[m[3]:]) && !deClinicalIDFullShapeRE.MatchString(v) {
			continue
		}
		if !labelURLsDone {
			labelURLs, labelURLsDone = deIDsURLs(text), true
		}
		if labelURLs.contains(m[2]) {
			continue
		}
		out = append(out, analyzer.RecognizerResult{
			Start:          m[2],
			End:            m[3],
			Score:          0.85,
			EntityType:     "ID",
			RecognizerName: r.Name(),
		})
	}

	// 2. Station / ward. Submatch group 1 = value.
	for _, m := range deClinicalIDStationRE.FindAllStringSubmatchIndex(text, -1) {
		if len(m) < 4 || m[2] < 0 {
			continue
		}
		out = append(out, analyzer.RecognizerResult{
			Start:          m[2],
			End:            m[3],
			Score:          0.75,
			EntityType:     "ID",
			RecognizerName: r.Name(),
		})
	}

	// 3. Histology / lab specimen codes.
	for _, m := range deClinicalIDHistRE.FindAllStringIndex(text, -1) {
		out = append(out, analyzer.RecognizerResult{
			Start:          m[0],
			End:            m[1],
			Score:          0.80,
			EntityType:     "ID",
			RecognizerName: r.Name(),
		})
	}

	// 4a. German court-case numbers; anchored on Az/Aktenzeichen. The
	// keyword anchor disambiguates from incidental "<digit> <word> <digit>/<digit>"
	// fragments. Submatch group 1 = the case number itself.
	for _, m := range deCaseNumberAnchoredRE.FindAllStringSubmatchIndex(text, -1) {
		if len(m) < 4 || m[2] < 0 {
			continue
		}
		out = append(out, analyzer.RecognizerResult{
			Start:          m[2],
			End:            m[3],
			Score:          0.90,
			EntityType:     "ID",
			RecognizerName: r.Name(),
		})
	}

	// 4b. Shape-only case-number detection. Roman-numeral chambers
	// ("VII", "VIII", "IV") or short CamelCase chamber abbreviations
	// ("Ls", "Or", "Kls") followed by /YY are distinctively legal.
	// Lower score than the anchored variant so it loses gracefully to
	// contradictory signals.
	for _, m := range deCaseNumberShapeRE.FindAllStringIndex(text, -1) {
		out = append(out, analyzer.RecognizerResult{
			Start:          m[0],
			End:            m[1],
			Score:          0.78,
			EntityType:     "ID",
			RecognizerName: r.Name(),
		})
	}

	// 5. Standalone customer / contract / order identifiers. Shape is
	// distinctive enough (KD-prefix or similar abbreviated head, then a
	// 6-12-digit tail) to fire without a preceding keyword anchor.
	for _, m := range deStandaloneCustomerIDRE.FindAllStringIndex(text, -1) {
		out = append(out, analyzer.RecognizerResult{
			Start:          m[0],
			End:            m[1],
			Score:          0.82,
			EntityType:     "ID",
			RecognizerName: r.Name(),
		})
	}

	// 6. Value after a "-nummer" / "-Nr." compound label. A value followed
	// by another digit group is skipped: emitting only its first group
	// could win the conflict against the whole phone or account number.
	for _, m := range deCompoundNumberLabelRE.FindAllStringSubmatchIndex(text, -1) {
		if deNextDigitGroupRE.MatchString(text[m[3]:]) {
			continue
		}
		out = append(out, analyzer.RecognizerResult{
			Start:          m[2],
			End:            m[3],
			Score:          0.85,
			EntityType:     "ID",
			RecognizerName: r.Name(),
		})
	}

	// 7. Other copies of an ID found above. A letter footer or a table cell
	// repeats the number without its label ("7731.20488 Max Muster" at the
	// foot of every page); the same string is the same ID.
	out = append(out, r.otherCopies(text, out)...)

	// Within-recognizer dedupe. Pattern 1 (keyword-anchored) and pattern
	// 4 (case-number) can both fire on the same start offset; e.g.
	// "Az.: 10 Ls 296/22" produces the keyword anchor's "10" capture AND
	// the case-number's "10 Ls 296/22" capture. Keep the longer span and
	// drop the shorter overlapping one. The analyzer's RemoveConflicts
	// does this across recognizers; doing it here keeps the recognizer's
	// own output clean and makes unit tests order-stable.
	return dedupeOverlappingIDs(out), nil
}

// Values shorter than minRepeatedIDLen, or with fewer than minRepeatedIDDigits
// digits, are not searched for elsewhere: a short number such as "7731"
// recurs in a document by chance (an amount, a year, a house number).
const (
	minRepeatedIDLen    = 6
	minRepeatedIDDigits = 5
)

// otherCopies returns a finding for every other occurrence, as a whole
// token, of a value in found that is long enough to identify someone.
func (r *DEClinicalIDRecognizer) otherCopies(text string, found []analyzer.RecognizerResult) []analyzer.RecognizerResult {
	covered := make(map[int]bool, len(found))
	values := make(map[string]bool)
	for _, f := range found {
		covered[f.Start] = true
		v := text[f.Start:f.End]
		if len(v) >= minRepeatedIDLen && countDigits(v) >= minRepeatedIDDigits {
			values[v] = true
		}
	}
	var out []analyzer.RecognizerResult
	for v := range values {
		for from := 0; ; {
			i := strings.Index(text[from:], v)
			if i < 0 {
				break
			}
			start, end := from+i, from+i+len(v)
			from = end
			if covered[start] || !isWholeToken(text, start, end) {
				continue
			}
			covered[start] = true
			out = append(out, analyzer.RecognizerResult{
				Start:          start,
				End:            end,
				Score:          0.80,
				EntityType:     "ID",
				RecognizerName: r.Name(),
			})
		}
	}
	return out
}

func countDigits(s string) int {
	n := 0
	for i := 0; i < len(s); i++ {
		if s[i] >= '0' && s[i] <= '9' {
			n++
		}
	}
	return n
}

// isWholeToken reports whether text[start:end] is not part of a longer
// word or number: no letter or digit touches it, and no "." or "," joins
// it to more digits ("7731.20488" inside "7731.20488.2").
func isWholeToken(text string, start, end int) bool {
	if prev, n := utf8.DecodeLastRuneInString(text[:start]); n > 0 {
		if unicode.IsLetter(prev) || unicode.IsDigit(prev) {
			return false
		}
		if (prev == '.' || prev == ',') && start-n > 0 && isASCIIDigit(text[start-n-1]) {
			return false
		}
	}
	if next, n := utf8.DecodeRuneInString(text[end:]); n > 0 {
		if unicode.IsLetter(next) || unicode.IsDigit(next) {
			return false
		}
		if (next == '.' || next == ',') && end+n < len(text) && isASCIIDigit(text[end+n]) {
			return false
		}
	}
	return true
}

// dedupeOverlappingIDs keeps the longest finding per overlapping cluster.
// Within a single recognizer two patterns can produce overlapping spans
// for the same identifier; the keyword anchor capturing only the
// leading-digit prefix while the shape pattern captures the full
// canonical case number. Pre-dedupe so downstream conflict resolution
// doesn't have to disambiguate inside the recognizer's own output.
func dedupeOverlappingIDs(in []analyzer.RecognizerResult) []analyzer.RecognizerResult {
	if len(in) < 2 {
		return in
	}
	// Sort by start, then by end desc (longest first at each start).
	// Stable enough since we only need longest-wins ordering.
	for i := 1; i < len(in); i++ {
		for j := i; j > 0; j-- {
			a, b := in[j-1], in[j]
			if a.Start > b.Start || (a.Start == b.Start && (a.End-a.Start) < (b.End-b.Start)) {
				in[j-1], in[j] = in[j], in[j-1]
				continue
			}
			break
		}
	}
	out := in[:0]
	for _, r := range in {
		// Drop r if it's fully contained in the most recently kept span.
		if len(out) > 0 {
			last := out[len(out)-1]
			if r.Start >= last.Start && r.End <= last.End {
				continue
			}
		}
		out = append(out, r)
	}
	return out
}

// deClinicalIDDigits counts the ASCII digits in s.
func deClinicalIDDigits(s string) int {
	n := 0
	for i := 0; i < len(s); i++ {
		if s[i] >= '0' && s[i] <= '9' {
			n++
		}
	}
	return n
}
