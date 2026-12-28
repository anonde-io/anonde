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
// would let a low-precision pattern steal a real NER span and raise leak. A
// finding from a listed recognizer also wins over a URL or EMAIL_ADDRESS
// finding it partly overlaps (beatsLink).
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
	// Presidio-parity recognizers: each emits a finding only when its
	// checksum passes (the guard test proves it).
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

// neverEvictEntities never displace an overlapping finding in
// RemoveConflicts: UUID is detect-only (operator Keep), and both score at the
// server threshold, so they could win ties or, at a lower threshold, more.
var neverEvictEntities = map[string]bool{
	"UUID":            true,
	"GEO_COORDINATES": true,
}

// neverEvicts reports whether r's type never displaces another finding.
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
// then by length descending, then validated-structured first, EntityType and
// RecognizerName ascending, so the order is deterministic.
//
// The length tiebreaker is what lets RemoveConflicts merge a full date
// like "12.08.2025" with two same-score partials emitted on overlapping
// offsets ("12.08." + "2025"); the longer span sorts first and the
// shorter overlapping ones get dropped.
//
// The last three keys only break ties between identical spans. Recognizers
// run concurrently, so without them an exact tie would get a different label
// from run to run.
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

// RemoveConflicts removes overlapping results without uncovering any byte an
// input finding covered.
//
// Resolution:
//  1. For nerPreferredEntities types, an NER finding beats an overlapping
//     pattern finding regardless of score (heuristic pattern scores are constants).
//  2. Otherwise the higher score wins, keeping regex+checksum precision.
//  3. A UUID or GEO_COORDINATES finding never displaces another (neverEvicts).
//  4. A finding from a checksum-validated recognizer
//     (validatedStructuredRecognizers) over part of a URL or EMAIL_ADDRESS
//     finding beats it regardless of score (beatsLink); in the rest of its
//     span the link still beats what it would otherwise beat.
//
// A loser is not dropped whole: stretches no kept finding covers come back with
// the loser's type, score and recognizer (deny-list "Anna" must not expose
// "Schulz" of PERSON "Anna Schulz"). The scan is O(n log n); in the sweep a
// validated finding ranks first inside a link loser it beats, and a kept UUID
// or GEO_COORDINATES finding ranks last. Without text every stretch is
// returned; see RemoveConflictsInText.
func RemoveConflicts(results []RecognizerResult) []RecognizerResult {
	return removeConflicts(results, nil, "", false)
}

// RemoveConflictsWithCallback is RemoveConflicts with an optional observer
// called with (winner, loser) per overlapping pair, not for the leftover sweep.
// A nil cb is identical to RemoveConflicts.
func RemoveConflictsWithCallback(results []RecognizerResult, cb func(winner, loser RecognizerResult)) []RecognizerResult {
	return removeConflicts(results, cb, "", false)
}

// RemoveConflictsInText is RemoveConflicts for findings on text. A leftover
// stretch with nothing to hide (leftoverHides) is dropped, and white space at a piece's
// edge that holds a line break is trimmed (trimLineBreakEdges), so layout
// stays in the text. Every letter and digit an input finding covered stays
// covered.
func RemoveConflictsInText(text string, results []RecognizerResult) []RecognizerResult {
	return removeConflicts(results, nil, text, true)
}

// RemoveConflictsInTextWithCallback is RemoveConflictsInText with the observer
// of RemoveConflictsWithCallback.
func RemoveConflictsInTextWithCallback(text string, results []RecognizerResult, cb func(winner, loser RecognizerResult)) []RecognizerResult {
	return removeConflicts(results, cb, text, true)
}

// removeConflicts implements the RemoveConflicts family. With haveText, a
// leftover stretch is dropped when it has nothing to hide (leftoverHides).
func removeConflicts(results []RecognizerResult, cb func(winner, loser RecognizerResult), text string, haveText bool) []RecognizerResult {
	if len(results) == 0 {
		return results
	}
	SortResults(results)
	kept, losers := resolveScan(results, cb)
	if len(losers) == 0 {
		return kept
	}
	// Kept UUID/GEO findings compete in the sweep rather than count as coverage.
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

// resolveScan splits sorted findings into non-overlapping kept ones and
// losers, comparing each finding with the last kept one only (not an optimal
// cover). A URL or EMAIL_ADDRESS finding that lost to a finding inside it only
// through beatsLink still beats, for the rest of its span, the findings it
// would beat as the last kept one, so a weaker finding there does not take
// bytes the link keeps in the sweep.
func resolveScan(sorted []RecognizerResult, cb func(winner, loser RecognizerResult)) (kept, losers []RecognizerResult) {
	kept = make([]RecognizerResult, 0, len(sorted))
	kept = append(kept, sorted[0])
	var link RecognizerResult // the last link that lost only through beatsLink
	hasLink := false
	for _, r := range sorted[1:] {
		if hasLink && r.Overlaps(link) && !shouldReplace(link, r) {
			if cb != nil {
				cb(link, r)
			}
			losers = append(losers, r)
			continue
		}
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
			if !shouldReplaceBase(last, r) { // r won through beatsLink alone
				link, hasLink = last, true
			}
		} else {
			if cb != nil {
				cb(last, r)
			}
			losers = append(losers, r)
			if shouldReplaceBase(last, r) { // last won through beatsLink alone
				link, hasLink = r, true
			}
		}
	}
	return kept, losers
}

// leftover is the stretch [start, end) of loser number id, ranked by tier: 0
// inside a link loser the loser beats (beatsLink), so the link never takes a
// validated ID's bytes; 2 for UUID/GEO, last as in shouldReplace; 1 otherwise.
type leftover struct {
	RecognizerResult
	start, end, id, tier int
}

// leftoverPieces returns the non-empty losers, each validated one cut where it
// enters or leaves a link loser it beats.
func leftoverPieces(losers []RecognizerResult) []leftover {
	var links [][2]int
	for _, l := range losers {
		if isLink(l) && l.Start < l.End {
			links = append(links, [2]int{l.Start, l.End})
		}
	}
	sort.Slice(links, func(i, j int) bool { return links[i][0] < links[j][0] })
	reach := make([]int, len(links)) // largest end among links[:i+1]
	for i, l := range links {
		reach[i] = l[1]
		if i > 0 {
			reach[i] = max(reach[i], reach[i-1])
		}
	}
	out := make([]leftover, 0, len(losers))
	for id, l := range losers {
		if l.Start >= l.End {
			continue
		}
		tier := 1
		if neverEvicts(l) {
			tier = 2
		}
		// A beaten link either starts before l, covering a head of it, or
		// starts in l and ends after it, covering a tail; [a, b) is the rest.
		a, b := l.Start, l.End
		if len(links) > 0 && isValidatedStructured(l) {
			i := sort.Search(len(links), func(i int) bool { return links[i][0] >= l.Start })
			if i > 0 {
				a = max(a, min(reach[i-1], l.End))
			}
			for ; i < len(links) && links[i][0] < l.End; i++ {
				if links[i][1] > l.End {
					b = links[i][0]
					break
				}
			}
		}
		add := func(s, e, tier int) {
			if s < e {
				out = append(out, leftover{l, s, e, id, tier})
			}
		}
		if a >= b {
			add(l.Start, l.End, 0)
			continue
		}
		add(l.Start, a, 0)
		add(a, b, tier)
		add(b, l.End, 0)
	}
	return out
}

// leftoverLess orders stretches strongest first: by tier, then by the loser's
// score, length and SortResults keys. It is total, so input order does not
// matter.
func leftoverLess(a, b leftover) bool {
	if a.tier != b.tier {
		return a.tier < b.tier
	}
	if a.Score != b.Score {
		return a.Score > b.Score
	}
	if la, lb := spanLen(a.RecognizerResult), spanLen(b.RecognizerResult); la != lb {
		return la > lb
	}
	if va, vb := isValidatedStructured(a.RecognizerResult), isValidatedStructured(b.RecognizerResult); va != vb {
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
	if a.End != b.End {
		return a.End < b.End
	}
	return a.start < b.start
}

// rankHeap is a min-heap of indexes into stretches sorted by leftoverLess; the
// top is the strongest.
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

// leftoverStretches returns the stretches some loser covers and no kept
// finding covers, each owned by the strongest loser over it. One sweep over
// span boundaries with a heap of open losers. With haveText, a stretch with
// nothing to hide (leftoverHides) is dropped.
func leftoverStretches(kept, losers []RecognizerResult, text string, haveText bool) []RecognizerResult {
	ls := leftoverPieces(losers)
	if len(ls) == 0 {
		return nil
	}
	sort.Slice(ls, func(i, j int) bool { return leftoverLess(ls[i], ls[j]) })
	byStart := make([]int, len(ls)) // ranks, by start
	for i := range byStart {
		byStart[i] = i
	}
	sort.Slice(byStart, func(i, j int) bool { return ls[byStart[i]].start < ls[byStart[j]].start })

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
		points = append(points, l.start, l.end)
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
			if s >= e || !leftoverHides(text, s, e) {
				return
			}
		}
		piece := ls[rank].RecognizerResult
		piece.Start, piece.End = s, e
		out = append(out, piece)
	}

	// Between consecutive points each loser and covered interval spans the
	// whole stretch or none of it.
	open := &rankHeap{}
	next, ci := 0, 0
	run, runStart, runEnd := -1, 0, 0
	for k := 0; k+1 < len(points); k++ {
		lo, hi := points[k], points[k+1]
		for next < len(byStart) && ls[byStart[next]].start <= lo {
			heap.Push(open, byStart[next])
			next++
		}
		for open.Len() > 0 && ls[(*open)[0]].end <= lo {
			heap.Pop(open)
		}
		for ci < len(covered) && covered[ci][1] <= lo {
			ci++
		}
		owner := -1
		if open.Len() > 0 && !(ci < len(covered) && covered[ci][0] <= lo) {
			owner = (*open)[0]
		}
		if owner >= 0 && run >= 0 && ls[owner].id == ls[run].id && runEnd == lo {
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

// trimLineBreakEdges narrows [start, end) past edge white space that holds a
// line break: a line break between findings is layout, and covering it would
// make the anonymized text lose the line. Edge white space without a line
// break stays covered.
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

// isLineBreak reports whether r ends a line.
func isLineBreak(r rune) bool {
	switch r {
	case '\n', '\r', '\v', '\f', 0x85, 0x2028, 0x2029:
		return true
	}
	return false
}

// leftoverHides reports whether a leftover stretch text[start:end] can hold
// something to hide: a letter or digit, or two or more other visible
// characters (the "!#%&*$" tail of a password). A lone space, line break or
// "." cannot. Out-of-range spans and undecodable bytes count as holding
// something, so they are never dropped.
func leftoverHides(text string, start, end int) bool {
	if start < 0 || end > len(text) || start > end {
		return true
	}
	visible := 0
	for s := text[start:end]; s != ""; {
		r, n := utf8.DecodeRuneInString(s)
		if r == utf8.RuneError && n == 1 {
			return true
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return true
		}
		if unicode.IsGraphic(r) && !unicode.IsSpace(r) {
			if visible++; visible > 1 {
				return true
			}
		}
		s = s[n:]
	}
	return false
}

// shouldReplace decides whether `candidate` should displace `kept` when they
// overlap: a validated finding over part of a link wins it (beatsLink), and
// shouldReplaceBase decides the rest.
func shouldReplace(kept, candidate RecognizerResult) bool {
	if beatsLink(candidate, kept) {
		return true
	}
	if beatsLink(kept, candidate) {
		return false
	}
	return shouldReplaceBase(kept, candidate)
}

// shouldReplaceBase is shouldReplace without the link rule. Implements the
// NER-preference rule from RemoveConflicts.
func shouldReplaceBase(kept, candidate RecognizerResult) bool {
	// UUID defaults to operator Keep, so winning an overlap would leave the
	// bytes it took in clear text; GEO must not win either. They keep only
	// what the other finding does not cover (coverage rule).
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

	// A wallet address inside a URL or SECRET wins, and RemoveConflicts adds
	// back the rest of the outer span, so a mark-only URL still redacts it.
	if isCryptoInside(candidate, kept) {
		return true
	}
	if isCryptoInside(kept, candidate) {
		return false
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

// isCryptoInside reports whether inner is a CRYPTO span strictly inside a
// URL or SECRET span.
func isCryptoInside(inner, outer RecognizerResult) bool {
	return inner.EntityType == "CRYPTO" &&
		(outer.EntityType == "URL" || outer.EntityType == "SECRET") &&
		inner.ContainedIn(outer) && spanLen(outer) > spanLen(inner)
}

// beatsLink reports whether inner, a finding from a recognizer that drops a
// candidate failing its checksum (validatedStructuredRecognizers), overlaps
// link, a URL or EMAIL_ADDRESS finding, without covering all of it. Such an ID
// wins at any score, so a link kept in clear never shows it; any other
// finding in a link competes with it by the rules of shouldReplaceBase. An
// overlap counts, not only containment: an e-mail match can start inside a
// spaced ID ("046 454 286anna@example.ca").
func beatsLink(inner, link RecognizerResult) bool {
	return isLink(link) && isValidatedStructured(inner) && inner.Overlaps(link) && !link.ContainedIn(inner)
}

func isLink(r RecognizerResult) bool {
	return r.EntityType == "URL" || r.EntityType == "EMAIL_ADDRESS"
}

func spanLen(r RecognizerResult) int { return r.End - r.Start }
