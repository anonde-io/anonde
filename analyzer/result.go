package analyzer

import (
	"container/heap"
	"slices"
	"sort"
	"unicode"
	"unicode/utf8"
)

// RecognizerResult represents a detected PII entity span.
type RecognizerResult struct {
	Start          int
	End            int
	Score          float64
	EntityType     string
	RecognizerName string
}

// nerRecognizerNames is the set of recognizer names that produce
// contextual NER findings (open-set, ML-derived) as opposed to regex /
// checksum / heuristic pattern findings (or pool / ensemble wrappers
// around one of those). Used by RemoveConflicts to prefer NER for
// unstructured entity types regardless of raw score; pattern scores
// are deterministic constants (0.85 / 1.0) and would otherwise always
// beat NER's sigmoid output (typically 0.40 – 0.85), even when the
// NER span is the more accurate one. Keep in sync with the recognizers
// package; if a new NER recognizer (or a pool wrapping one) ships,
// add its Name() string here.
var nerRecognizerNames = map[string]bool{
	"GLiNERRecognizer":        true,
	"GLiNERFlatNERRecognizer": true,
	"GLiNERPool":              true,
	"GLiNERFlatPool":          true,
}

// nerPreferredEntities is the set of entity types where NER is more
// reliable than regex/heuristic patterns when both fire on the same
// span. Structured types not in this set (IBAN, PHONE_NUMBER, DATE_TIME,
// EMAIL_ADDRESS, URL, credit cards, postal codes, …) still resolve by
// score, which preserves the regex precision win on shapes patterns
// match exactly.
var nerPreferredEntities = map[string]bool{
	"PERSON":       true,
	"ORGANIZATION": true,
	"LOCATION":     true,
	"AGE":          true,
	"PROFESSION":   true,
	"NRP":          true,
}

// addressFamilyEntities are the structured pattern types whose span subsumes an
// inner location: a POSTAL_CODE / STREET_ADDRESS / ADDRESS span ("43566 Bochum")
// covers both the digits and the city. When an NER LOCATION span ("Bochum") sits
// inside one of these, the NER-preference rule would let LOCATION win and shrink
// the redaction to the city, leaking the postcode digits. The containment
// carve-out in shouldReplace keeps the wider pattern span instead.
var addressFamilyEntities = map[string]bool{
	"POSTAL_CODE":    true,
	"STREET_ADDRESS": true,
	"ADDRESS":        true,
}

// validatedStructuredRecognizers lists recognizer Name() values whose finding
// implies — via a checksum/validator that drops the candidate on failure — that
// the surface really is that structured PII entity. When GLiNER mislabels such a
// surface as a fuzzy NER type, shouldReplace's score path could otherwise let
// the NER label win and steal the correct type (a precision loss); the carve-out
// below prevents that.
//
// Membership rule: a recognizer qualifies only if it drops the finding when its
// checksum/validator fails, so a finding proves the surface passed. Keys are
// Name() values (e.g. "AUTFNRecognizer"), not entity types — an earlier revision
// keyed on entity types, making 16/17 entries dead no-ops;
// TestValidatedStructuredAllowlist_NamesMatchConstructors pins them to live
// Name() values. Excluded: recognizers that emit even on validation failure or
// have no checksum (CreditCard, IBAN, US SSN/ITIN, Crypto, BIC) — including them
// would let a low-precision pattern steal a real NER span and raise leak.
var validatedStructuredRecognizers = map[string]bool{
	"AUTFNRecognizer":                  true,
	"AUABNRecognizer":                  true,
	"AUACNRecognizer":                  true,
	"AUMedicareRecognizer":             true,
	"INAadhaarRecognizer":              true,
	"INPANRecognizer":                  true,
	"ESNIFRecognizer":                  true,
	"ESNIERecognizer":                  true,
	"ITFiscalCodeRecognizer":           true,
	"ITVATCodeRecognizer":              true,
	"PLPESELRecognizer":                true,
	"FIPersonalIdentityCodeRecognizer": true,
	"KRRRNRecognizer":                  true,
	"SGNRICRecognizer":                 true,
	"UKNHSRecognizer":                  true,
	"DESteuerIDRecognizer":             true,
	"ISINRecognizer":                   true,
	// US healthcare IDs (Tier 1): all drop the finding on checksum/format
	// failure, so a finding proves the surface passed — qualifies for the
	// carve-out (keeps a valid NPI/DEA/MBI from being restyled when GLiNER
	// mislabels its surface as a fuzzy PERSON/ORG in clinical text).
	"USNPIRecognizer": true,
	"USDEARecognizer": true,
	"USMBIRecognizer": true,
	// Recognizers added for Presidio parity. Each emits a finding only when
	// its check passes (the guard test proves that a broken check digit
	// yields no finding): Rentenversicherungsnummer,
	// KVNR and LANR check digits; the ABA routing checksum; Luhn for CA_SIN,
	// the Swedish numbers and ZA_ID (with date and citizenship) and the ZA
	// income tax number; the TCKN digits 10 and 11; the Thai TNIN mod 11;
	// the GSTIN mod 36 check character. Some of them are also context-gated;
	// that does not matter here, since the gate only removes findings.
	"DESocialSecurityRecognizer":      true,
	"DEHealthInsuranceRecognizer":     true,
	"DELANRRecognizer":                true,
	"USABARoutingRecognizer":          true,
	"CASINRecognizer":                 true,
	"SEPersonnummerRecognizer":        true,
	"SEOrganisationsnummerRecognizer": true,
	"TRNationalIDRecognizer":          true,
	"THTNINRecognizer":                true,
	"INGSTINRecognizer":               true,
	"ZAIDNumberRecognizer":            true,
	"ZAIncomeTaxNumberRecognizer":     true,
}

// isValidatedStructured reports whether r came from a checksum/validator-
// backed structured recognizer that drops on validation failure (so its
// presence implies the surface passed).
func isValidatedStructured(r RecognizerResult) bool {
	return validatedStructuredRecognizers[r.RecognizerName]
}

// IsValidatedStructuredName reports whether name (a recognizer Name()) is on the
// validated-structured allowlist. Exported for the recognizers package's
// constructor guard test (keys are Name() values, not entity types).
func IsValidatedStructuredName(name string) bool {
	return validatedStructuredRecognizers[name]
}

// ValidatedStructuredRecognizerCount returns the number of recognizers on the
// validated-structured allowlist; used by the constructor guard test to assert
// the allowlist has no stray keys beyond the constructed set.
func ValidatedStructuredRecognizerCount() int {
	return len(validatedStructuredRecognizers)
}

// neverEvictEntities are the entity types that never displace an
// overlapping finding in RemoveConflicts: UUID (detect-only, default
// operator Keep) and GEO_COORDINATES. Their recognizers score 0.30, the
// server threshold, so with the default threshold they could only win an
// exact tie; with a lower threshold (the library default is 0) they would
// also beat lower-scored findings. This rule closes both.
var neverEvictEntities = map[string]bool{
	"UUID":            true,
	"GEO_COORDINATES": true,
}

// neverEvicts reports whether r is of a type that never displaces another
// finding.
func neverEvicts(r RecognizerResult) bool {
	return neverEvictEntities[r.EntityType]
}

// isNERRecognizer reports whether r came from an NER recognizer.
func isNERRecognizer(r RecognizerResult) bool {
	return nerRecognizerNames[r.RecognizerName]
}

// isAddressFamilyPattern reports whether r is a pattern (non-NER) finding of an
// address-family type whose span can subsume an inner NER location span.
func isAddressFamilyPattern(r RecognizerResult) bool {
	return !isNERRecognizer(r) && addressFamilyEntities[r.EntityType]
}

// prefersNERFor reports whether the entity type is one where we prefer
// NER findings over pattern findings when they conflict.
func prefersNERFor(entityType string) bool {
	return nerPreferredEntities[entityType]
}

// ContainedIn returns true if r is fully contained within other.
func (r RecognizerResult) ContainedIn(other RecognizerResult) bool {
	return r.Start >= other.Start && r.End <= other.End
}

// Overlaps returns true if r overlaps with other.
func (r RecognizerResult) Overlaps(other RecognizerResult) bool {
	return r.Start < other.End && r.End > other.Start
}

// SortResults sorts results by start position, then by score descending,
// then by length descending, and breaks the remaining ties deterministically:
// a validated-structured finding (see validatedStructuredRecognizers) first,
// then EntityType, then RecognizerName, all ascending. The sort is stable, so
// findings equal in every one of these keys keep their input order.
//
// The length tiebreaker is what lets RemoveConflicts merge a full date
// like "12.08.2025" with two same-score partials emitted on overlapping
// offsets ("12.08." + "2025"); the longer span sorts first and the
// shorter overlapping ones get dropped.
//
// The last three keys only order findings with the same start, score and
// length, i.e. identical spans. Recognizers run concurrently, so their
// findings arrive in a different order on every call; without a total order
// an exact tie (a bare South African ID that is also a Luhn-valid 13-digit
// CREDIT_CARD, a number valid as both AU_ACN and AU_TFN, an NHS number shaped
// like a phone number) would get a different label from run to run.
func SortResults(results []RecognizerResult) {
	sort.SliceStable(results, func(i, j int) bool { return resultLess(results[i], results[j]) })
}

// resultLess is the SortResults order.
func resultLess(a, b RecognizerResult) bool {
	if a.Start != b.Start {
		return a.Start < b.Start
	}
	if a.Score != b.Score {
		return a.Score > b.Score
	}
	if la, lb := spanLen(a), spanLen(b); la != lb {
		return la > lb
	}
	if va, vb := isValidatedStructured(a), isValidatedStructured(b); va != vb {
		return va
	}
	if a.EntityType != b.EntityType {
		return a.EntityType < b.EntityType
	}
	return a.RecognizerName < b.RecognizerName
}

// RemoveConflicts removes overlapping results without uncovering any byte
// that an input finding covered.
//
// Resolution rule (which finding keeps an overlapped stretch):
//  1. For entity types in nerPreferredEntities (PERSON, ORGANIZATION,
//     LOCATION, AGE, PROFESSION, NRP); when an NER finding overlaps a
//     pattern finding, the NER finding wins regardless of score. Pattern
//     scores for these types come from heuristic recognizers like
//     DEAnomalyRecognizer (anomaly-based PERSON detection on German
//     clinical text) that produce deterministic constants (0.85, 1.0);
//     NER sigmoid outputs (0.40 – 0.85) would always lose under pure
//     score comparison, wasting the NER's contextual judgement.
//  2. Otherwise (structured entity types like IBAN, PHONE, DATE, …, or
//     two findings of the same recognizer class); keep the
//     higher-scoring span. This preserves the regex+checksum precision
//     win on shapes patterns match exactly.
//  3. A UUID or GEO_COORDINATES finding never displaces another finding
//     (see neverEvicts), and the carve-outs in shouldReplace apply.
//
// Coverage rule: the loser of a conflict is not dropped whole. Every stretch
// of it that no kept finding covers comes back as a finding of its own, with
// the loser's EntityType, Score and RecognizerName. Without this, a narrower,
// higher-scoring finding inside a wider one left the rest of the wider span
// in clear text: a deny-list hit "Anna" (1.0) evicted PERSON "Anna Schulz"
// (0.85) and exposed "Schulz"; DEPhoneRecognizer's "+491-558" (0.85) evicted
// PhoneRecognizer's whole number (0.75); INAadhaarRecognizer (1.0) on the
// last group of a UUID evicted the UUID. The output therefore covers exactly
// the union of the input spans, and no two output findings overlap.
//
// How: the scan compares each finding (in SortResults order) with the last
// kept one only, exactly as before the coverage rule existed, so it takes the
// same decisions. A single sweep then gives every stretch that some loser
// covers and no kept finding covers to the strongest loser over it (see
// leftoverLess); consecutive stretches of one loser join into one finding.
// The sweep is O(n log n) in the number of findings, however many losers
// overlap one stretch.
//
// A kept UUID or GEO_COORDINATES finding is not coverage for the sweep: a
// loser the scan never compared with it (one that lost to an earlier
// finding and runs into it) would otherwise give up those bytes to a
// detect-only finding. It joins the sweep instead, where leftoverLess ranks
// it last, so it keeps only the bytes no other finding covers.
//
// RemoveConflicts has no text, so it cannot tell a stretch of white space or
// punctuation from one that holds PII, and returns every stretch. Callers
// that have the text should use RemoveConflictsInText, which drops a
// returned stretch with no letter or digit in it.
func RemoveConflicts(results []RecognizerResult) []RecognizerResult {
	return removeConflicts(results, nil, "", false)
}

// RemoveConflictsWithCallback is RemoveConflicts with an optional
// per-conflict observer. The callback fires once per overlapping
// pair the resolver examines among the input findings, passing the winner
// (kept) and loser (discarded) findings in that order. It does not fire for
// the sweep that gives out the losers' leftover stretches, so the count
// means what it meant before the coverage rule. nil cb is identical to
// RemoveConflicts.
//
// Wired through the analyzer engine's metrics Recorder so
// anonde_conflicts_resolved_total tracks NER-vs-pattern arbitration
// in production; tests pass nil and ignore the surface.
func RemoveConflictsWithCallback(results []RecognizerResult, cb func(winner, loser RecognizerResult)) []RecognizerResult {
	return removeConflicts(results, cb, "", false)
}

// RemoveConflictsInText is RemoveConflicts for findings on text. It takes
// the same decisions, but a leftover stretch that holds no letter or digit
// (white space, punctuation, a lone "+" or "(") is dropped instead of
// returned as a finding of its own. Every letter and digit an input finding
// covered stays covered. A stretch that holds one keeps its white space, so
// every byte of "Gabriele Koch" stays covered when "Koch" wins, except a run
// of white space at its edge that holds a line break (trimLineBreakEdges):
// the line break stays in the text.
func RemoveConflictsInText(text string, results []RecognizerResult) []RecognizerResult {
	return removeConflicts(results, nil, text, true)
}

// RemoveConflictsInTextWithCallback is RemoveConflictsInText with the
// per-conflict observer of RemoveConflictsWithCallback.
func RemoveConflictsInTextWithCallback(text string, results []RecognizerResult, cb func(winner, loser RecognizerResult)) []RecognizerResult {
	return removeConflicts(results, cb, text, true)
}

// removeConflicts implements the RemoveConflicts family. With haveText, a
// leftover stretch is dropped when it holds no letter or digit.
func removeConflicts(results []RecognizerResult, cb func(winner, loser RecognizerResult), text string, haveText bool) []RecognizerResult {
	if len(results) == 0 {
		return results
	}
	SortResults(results)
	kept, losers := resolveScan(results, cb)
	if len(losers) == 0 {
		return kept
	}
	// A kept UUID or GEO finding competes in the sweep instead of counting
	// as coverage (see RemoveConflicts).
	if slices.ContainsFunc(kept, neverEvicts) {
		hard := make([]RecognizerResult, 0, len(kept))
		for _, k := range kept {
			if neverEvicts(k) {
				losers = append(losers, k)
			} else {
				hard = append(hard, k)
			}
		}
		kept = hard
	}
	pieces := leftoverStretches(kept, losers, text, haveText)
	if len(pieces) == 0 {
		return kept
	}
	kept = append(kept, pieces...)
	SortResults(kept)
	return kept
}

// resolveScan is the conflict scan: sorted findings in, non-overlapping kept
// findings (in start order) and the losers out. It compares each finding with
// the last kept one only; with the SortResults order that is anonde's
// documented behaviour, not an optimal cover.
func resolveScan(sorted []RecognizerResult, cb func(winner, loser RecognizerResult)) (kept, losers []RecognizerResult) {
	kept = make([]RecognizerResult, 0, len(sorted))
	kept = append(kept, sorted[0])
	for _, r := range sorted[1:] {
		last := kept[len(kept)-1]
		if !r.Overlaps(last) {
			kept = append(kept, r)
			continue
		}
		if shouldReplace(last, r) {
			if cb != nil {
				cb(r, last)
			}
			kept[len(kept)-1] = r
			losers = append(losers, last)
		} else {
			if cb != nil {
				cb(last, r)
			}
			losers = append(losers, r)
		}
	}
	return kept, losers
}

// leftoverLess orders losers for the leftover sweep, strongest first: a
// UUID or GEO_COORDINATES loser last (it never takes a stretch another loser
// covers, as in shouldReplace), then higher score, longer span,
// validated-structured, EntityType, RecognizerName, earlier start, earlier
// end. The order is total, so the result does not depend on input order.
func leftoverLess(a, b RecognizerResult) bool {
	if na, nb := neverEvicts(a), neverEvicts(b); na != nb {
		return nb
	}
	if a.Score != b.Score {
		return a.Score > b.Score
	}
	if la, lb := spanLen(a), spanLen(b); la != lb {
		return la > lb
	}
	if va, vb := isValidatedStructured(a), isValidatedStructured(b); va != vb {
		return va
	}
	if a.EntityType != b.EntityType {
		return a.EntityType < b.EntityType
	}
	if a.RecognizerName != b.RecognizerName {
		return a.RecognizerName < b.RecognizerName
	}
	if a.Start != b.Start {
		return a.Start < b.Start
	}
	return a.End < b.End
}

// rankHeap is a min-heap of loser ranks (indexes into the losers sorted by
// leftoverLess), so its top is the strongest loser.
type rankHeap []int

func (h rankHeap) Len() int           { return len(h) }
func (h rankHeap) Less(i, j int) bool { return h[i] < h[j] }
func (h rankHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *rankHeap) Push(x any)        { *h = append(*h, x.(int)) }
func (h *rankHeap) Pop() any {
	old := *h
	x := old[len(old)-1]
	*h = old[:len(old)-1]
	return x
}

// leftoverStretches returns the stretches that some loser covers and no kept
// finding covers, each as a finding with the type, score and recognizer of
// the strongest loser over it (leftoverLess). It sweeps the span boundaries
// once, with a heap of the losers open at each point: O(n log n) time and
// O(n) memory for n findings. The returned findings do not overlap each
// other or kept. With haveText, one that holds no letter or digit is
// dropped (one outside text is kept as is).
func leftoverStretches(kept, losers []RecognizerResult, text string, haveText bool) []RecognizerResult {
	ls := make([]RecognizerResult, 0, len(losers))
	for _, l := range losers {
		if l.Start < l.End {
			ls = append(ls, l)
		}
	}
	if len(ls) == 0 {
		return nil
	}
	sort.Slice(ls, func(i, j int) bool { return leftoverLess(ls[i], ls[j]) })
	byStart := make([]int, len(ls)) // ranks, by start
	for i := range byStart {
		byStart[i] = i
	}
	sort.Slice(byStart, func(i, j int) bool { return ls[byStart[i]].Start < ls[byStart[j]].Start })

	covered := make([][2]int, 0, len(kept))
	for _, k := range kept {
		if k.Start < k.End {
			covered = append(covered, [2]int{k.Start, k.End})
		}
	}
	sort.Slice(covered, func(i, j int) bool { return covered[i][0] < covered[j][0] })
	merged := covered[:0]
	for _, c := range covered {
		if n := len(merged); n > 0 && c[0] <= merged[n-1][1] {
			if c[1] > merged[n-1][1] {
				merged[n-1][1] = c[1]
			}
			continue
		}
		merged = append(merged, c)
	}
	covered = merged

	points := make([]int, 0, 2*len(ls)+2*len(covered))
	for _, l := range ls {
		points = append(points, l.Start, l.End)
	}
	for _, c := range covered {
		points = append(points, c[0], c[1])
	}
	sort.Ints(points)
	points = slices.Compact(points)

	var out []RecognizerResult
	emit := func(rank, s, e int) {
		if haveText {
			s, e = trimLineBreakEdges(text, s, e)
			if s >= e || !hasLetterOrDigit(text, s, e) {
				return
			}
		}
		piece := ls[rank]
		piece.Start, piece.End = s, e
		out = append(out, piece)
	}

	// Between two consecutive points every loser and every covered interval
	// either spans the whole stretch or none of it.
	open := &rankHeap{}
	next, ci := 0, 0
	run, runStart, runEnd := -1, 0, 0
	for k := 0; k+1 < len(points); k++ {
		lo, hi := points[k], points[k+1]
		for next < len(byStart) && ls[byStart[next]].Start <= lo {
			heap.Push(open, byStart[next])
			next++
		}
		for open.Len() > 0 && ls[(*open)[0]].End <= lo {
			heap.Pop(open)
		}
		for ci < len(covered) && covered[ci][1] <= lo {
			ci++
		}
		owner := -1
		if open.Len() > 0 && !(ci < len(covered) && covered[ci][0] <= lo) {
			owner = (*open)[0]
		}
		if owner >= 0 && owner == run && runEnd == lo {
			runEnd = hi
			continue
		}
		if run >= 0 {
			emit(run, runStart, runEnd)
		}
		run, runStart, runEnd = owner, lo, hi
	}
	if run >= 0 {
		emit(run, runStart, runEnd)
	}
	return out
}

// trimLineBreakEdges narrows [start, end) past a run of white space at
// either edge when that run holds a line break. A leftover piece is what
// remains of a losing finding beside the winner, and a line break between
// two findings is layout, not PII: kept in a piece it would go into the
// token and the anonymized text would lose the line. An edge run without a
// line break stays, so the space inside a name split by another finding
// stays covered. A span outside text is returned unchanged.
func trimLineBreakEdges(text string, start, end int) (int, int) {
	if start < 0 || end > len(text) || start >= end {
		return start, end
	}
	i, brk := start, false
	for i < end {
		r, n := utf8.DecodeRuneInString(text[i:end])
		if !unicode.IsSpace(r) {
			break
		}
		brk = brk || isLineBreak(r)
		i += n
	}
	if brk {
		start = i
	}
	j, brk := end, false
	for j > start {
		r, n := utf8.DecodeLastRuneInString(text[start:j])
		if !unicode.IsSpace(r) {
			break
		}
		brk = brk || isLineBreak(r)
		j -= n
	}
	if brk {
		end = j
	}
	return start, end
}

// isLineBreak reports whether r ends a line: LF, CR, VT, FF, NEL, and the
// Unicode line and paragraph separators.
func isLineBreak(r rune) bool {
	switch r {
	case '\n', '\r', '\v', '\f', 0x85, 0x2028, 0x2029:
		return true
	}
	return false
}

// hasLetterOrDigit reports whether text[start:end] holds a letter or a digit.
// A span outside text counts as holding one, and so does a byte that does
// not decode on its own (a span cut through a multibyte rune), so neither is
// dropped.
func hasLetterOrDigit(text string, start, end int) bool {
	if start < 0 || end > len(text) || start > end {
		return true
	}
	for s := text[start:end]; s != ""; {
		r, n := utf8.DecodeRuneInString(s)
		if r == utf8.RuneError && n == 1 {
			return true
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return true
		}
		s = s[n:]
	}
	return false
}

// shouldReplace decides whether `candidate` should displace `kept` when
// they overlap. Implements the NER-preference rule from RemoveConflicts.
func shouldReplace(kept, candidate RecognizerResult) bool {
	// Detect-only types never displace another finding. UUID's default
	// operator is Keep, so a UUID that won an overlap would leave the bytes
	// it took from a redacting finding in clear text; GEO_COORDINATES scores
	// at the server threshold and must not win either.
	// The UUID or GEO finding keeps whatever the other finding does not
	// cover, through the coverage rule in RemoveConflicts.
	if neverEvicts(candidate) != neverEvicts(kept) {
		return neverEvicts(kept)
	}

	// Validated-structured carve-out. When a fuzzy NER span overlaps a finding
	// from a checksum/validator-backed structured recognizer, the validated
	// pattern wins regardless of score, in both overlap orderings (GLiNER
	// mislabelling a checksum-valid surface as a fuzzy type is confident-but-
	// wrong, and the score path below would otherwise resolve it in NER's
	// favour — a precision loss).
	//
	// Leak-safety invariant: this only fires when the validated span fully covers
	// the NER span. RemoveConflicts replaces the loser entirely, so dropping the
	// NER span is leak-free only if the surviving validated span redacts every
	// character it would have. On partial overlap the NER overhang would be lost
	// and raise leak, so we fall through to the score path instead.
	if isValidatedStructured(kept) && isNERRecognizer(candidate) && prefersNERFor(candidate.EntityType) {
		if candidate.ContainedIn(kept) {
			return false
		}
	}
	if isNERRecognizer(kept) && prefersNERFor(kept.EntityType) && isValidatedStructured(candidate) {
		if kept.ContainedIn(candidate) {
			return true
		}
	}

	// Address-family containment carve-out. An NER span (e.g. LOCATION "Bochum")
	// contained within a wider address-family pattern span (POSTAL_CODE /
	// STREET_ADDRESS / ADDRESS, e.g. "43566 Bochum") must not evict it: the
	// NER-preference rule below would otherwise let LOCATION win and shrink the
	// redaction to the city, dropping the postcode digits — a leak. The wider
	// pattern span covers everything the NER span would plus the digits, so
	// keeping it is leak-safe (over-redaction at worst, never under). Fires only
	// on containment.
	if isAddressFamilyPattern(kept) && isNERRecognizer(candidate) && candidate.ContainedIn(kept) {
		return false
	}
	if isNERRecognizer(kept) && isAddressFamilyPattern(candidate) && kept.ContainedIn(candidate) {
		return true
	}

	// Both findings target the same entity type AND it's a type where
	// we prefer NER; NER wins over pattern, otherwise score decides.
	//
	// Leak-safety invariant, as in the carve-outs above: NER preference must
	// never shrink coverage. Same type means the NER span adds no type
	// judgement, so when the pattern span strictly contains it, letting NER
	// win drops the overhang unredacted. Length compared strictly because
	// ContainedIn is inclusive and equal spans must fall through.
	if kept.EntityType == candidate.EntityType && prefersNERFor(kept.EntityType) {
		keptNER := isNERRecognizer(kept)
		candNER := isNERRecognizer(candidate)
		if candNER && !keptNER {
			if candidate.ContainedIn(kept) && spanLen(kept) > spanLen(candidate) {
				return false
			}
			return true
		}
		if keptNER && !candNER {
			if kept.ContainedIn(candidate) && spanLen(candidate) > spanLen(kept) {
				return true
			}
			return false
		}
		// same class on both sides; fall through to score.
	}
	return candidate.Score > kept.Score
}

func spanLen(r RecognizerResult) int { return r.End - r.Start }
