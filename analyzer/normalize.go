package analyzer

import (
	"log"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Text normalization: zero-width and full-width characters.
//
// Patterns and models expect ASCII. An identifier typed with a full-width
// input method ("４０００…", "jane＠example.com") or split by invisible
// characters ("DE12\u200B3456…", card digits joined by U+200D) matches
// nothing, so it is returned unredacted. Analyze therefore runs recognizers on
// a normalized copy of the text and maps every finding back to the caller's
// bytes.
//
// The transform is deliberately narrow, so it is safe for text in any
// language. There is no Unicode compatibility (NFKC) normalization, which
// would rewrite characters such as "①", "²" or half-width katakana.
//
//   - Removed: U+00AD SOFT HYPHEN, U+200B ZERO WIDTH SPACE, U+2060 WORD
//     JOINER, U+2061..U+2064 (invisible math operators), U+FEFF ZERO WIDTH
//     NO-BREAK SPACE (byte order mark).
//   - Folded to ASCII, always: full-width digits and letters (U+FF10..U+FF19,
//     U+FF21..U+FF3A, U+FF41..U+FF5A).
//   - Folded to ASCII between letters or digits: the other full-width
//     ASCII forms in U+FF01..U+FF5E (＠ ． － …). A run of them is folded when
//     the nearest visible character on each side is an ASCII or full-width
//     letter or digit, as in an e-mail address or an ID. Full-width
//     punctuation in running text ("，" after a Han character) is kept.
//   - Also folded before a letter or digit: the symbols that open or join an
//     identifier, ＋ （ ） － ． ／ ＃ ＠ ＿ ：, when the next visible
//     character is a letter or digit (after folding), whatever precedes them.
//     A full-width phone number starts with "＋" after a space or a Han
//     character ("电话：＋４４ ２０ …", "（０３０）"), and the phone patterns
//     need the "+" or "(". Only the last symbol of a run can qualify, since
//     the next visible character of any other is a symbol.
//   - Also folded after a letter or digit: a closing ）, so "（０３０） １２３"
//     reads "(030) 123". Only the first symbol of a run can qualify.
//   - U+200C ZERO WIDTH NON-JOINER and U+200D ZERO WIDTH JOINER: removed only
//     when the nearest visible character on each side is ASCII after folding.
//     Next to non-ASCII they are kept, because Persian, Urdu, Indic scripts
//     and emoji sequences need them for correct spelling.
//
// "Visible" in the neighbour tests means "not one of the removed characters
// and not a joiner", so stacked invisibles ("4000\u200D\u200D0012") cannot
// shield each other.
//
// The rules mirror Presidio's FullWidthAndInvisibleCharsNormalizer
// (docs/analyzer/text_normalization.md, data-privacy-stack/presidio), with
// two deliberate differences:
//   - Presidio keeps U+200C / U+200D everywhere, which misses a card whose
//     digits are joined by U+200D.
//   - Presidio folds symbols only between letters or digits, which misses a
//     full-width phone number led by "＋" or written "（０３０） …". The
//     before-a-letter-or-digit rule and the "）" after-rule above are both
//     deliberate deviations from Presidio; without the "）" rule "（０３０） １２３" still leaks. The normalized
//     text only feeds detection and offsets map back to the original, so
//     folding more can only change which spans are found, and the shadow
//     pass in Analyze keeps whatever the un-normalized text yields.

// normRun maps a stretch of normalized bytes back to the source text. The
// normalized bytes [norm, norm+n) come from the source bytes
// [src, src+n*width): width 1 for copied bytes, width 3 for folded
// full-width characters (every U+FF01..U+FF5E is three bytes in UTF-8 and
// folds to one ASCII byte). Source bytes that fall between two runs were
// removed.
type normRun struct {
	norm, src, n, width int
}

// normalizedText is a normalized text and its alignment with the source.
type normalizedText struct {
	src  string // text before normalization
	text string // text the recognizers see
	// changed reports text != src. When false, runs is nil and offsets are
	// identical in both texts.
	changed bool
	// runs covers text contiguously, in order. Its size grows with the number
	// of edits, not with the length of the text.
	runs []normRun
}

// identityNormalization returns src unchanged.
func identityNormalization(src string) normalizedText {
	return normalizedText{src: src, text: src}
}

const (
	fullWidthFirst  = 0xFF01 // full-width "!"
	fullWidthLast   = 0xFF5E // full-width "~"
	fullWidthOffset = 0xFEE0 // full-width rune - ASCII rune
)

type normClass uint8

const (
	ncOther      normClass = iota // copied as is
	ncRemove                      // always removed
	ncJoiner                      // U+200C / U+200D: removed between ASCII neighbours
	ncFullAlnum                   // full-width letter or digit: always folded
	ncFullSymbol                  // other full-width ASCII form: folded next to letters or digits (see above)
)

func classifyNormRune(r rune) normClass {
	switch {
	case r == 0x00AD, r == 0x200B, r == 0x2060, r >= 0x2061 && r <= 0x2064, r == 0xFEFF:
		return ncRemove
	case r == 0x200C, r == 0x200D:
		return ncJoiner
	case r >= fullWidthFirst && r <= fullWidthLast:
		if isASCIIAlnum(r - fullWidthOffset) {
			return ncFullAlnum
		}
		return ncFullSymbol
	}
	return ncOther
}

func isASCIIAlnum(r rune) bool {
	return r >= '0' && r <= '9' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z'
}

// isNormLeadByte reports whether b can start a rune that normalization may
// change: U+00AD starts with 0xC2, U+200B..U+2064 with 0xE2, U+FEFF and
// U+FF01..U+FF5E with 0xEF. UTF-8 continuation bytes are 0x80..0xBF, so a
// byte scan for these never lands inside a rune.
func isNormLeadByte(b byte) bool {
	return b == 0xC2 || b == 0xE2 || b == 0xEF
}

// mayNeedNormalization is the fast path: false means src contains none of
// the characters the normalizer touches. It is a single byte scan with no
// allocation, so ASCII and most non-ASCII text pays almost nothing.
func mayNeedNormalization(src string) bool {
	for i := 0; i < len(src); i++ {
		if !isNormLeadByte(src[i]) {
			continue
		}
		r, _ := utf8.DecodeRuneInString(src[i:])
		if classifyNormRune(r) != ncOther {
			return true
		}
	}
	return false
}

// normalizeText applies the transform described at the top of this file.
func normalizeText(src string) normalizedText {
	if !mayNeedNormalization(src) {
		return identityNormalization(src)
	}
	// Characters that stay as they are need no call: the builder copies the
	// source up to each edit, and allocates nothing before the first one.
	nb := normBuilder{src: src}
	i := 0
	for i < len(src) {
		if !isNormLeadByte(src[i]) {
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(src[i:])
		class := classifyNormRune(r)
		if class == ncOther {
			i += size
			continue
		}

		if class == ncFullAlnum {
			nb.fold(i, r)
			i += size
			continue
		}

		// A cluster is a maximal stretch of removed characters, joiners and
		// full-width symbols. Its full-width symbols form one run in the
		// visible sequence (the invisibles between them do not count): they
		// all fold when the visible neighbours just outside the cluster are
		// letters or digits; the last one also folds when it is a lead
		// symbol and the neighbour after the cluster is a letter or digit,
		// and the first one when it is "）" after a letter or digit.
		// Clusters are maximal, so the rune before i, if any, is visible.
		prev, prevSize := utf8.DecodeLastRuneInString(src[:i])
		hasPrev := prevSize > 0
		end, symbols := i, 0
		var firstSymbol, lastSymbol rune
		for end < len(src) {
			r2, s2 := utf8.DecodeRuneInString(src[end:])
			c2 := classifyNormRune(r2)
			if c2 != ncRemove && c2 != ncJoiner && c2 != ncFullSymbol {
				break
			}
			if c2 == ncFullSymbol {
				if symbols == 0 {
					firstSymbol = r2
				}
				symbols++
				lastSymbol = r2
			}
			end += s2
		}
		next, _ := utf8.DecodeRuneInString(src[end:])
		hasNext := end < len(src)

		prevAlnum := hasPrev && isAlnumAfterFold(prev)
		nextAlnum := hasNext && isAlnumAfterFold(next)
		foldRun := symbols > 0 && prevAlnum && nextAlnum
		foldLast := symbols > 0 && nextAlnum && isLeadSymbol(lastSymbol)
		foldFirst := symbols > 0 && prevAlnum && firstSymbol == fullWidthRightParen
		// symbolFolds reports whether the k-th full-width symbol of the
		// cluster (0-based) folds.
		symbolFolds := func(k int) bool {
			return foldRun || (k == symbols-1 && foldLast) || (k == 0 && foldFirst)
		}
		// A full-width symbol is ASCII after normalization only if it folds.
		prevASCII := hasPrev && isASCIIAfterFold(prev)
		nextASCII := hasNext && isASCIIAfterFold(next)

		symbolsSeen := 0
		for j := i; j < end; {
			r2, s2 := utf8.DecodeRuneInString(src[j:])
			switch classifyNormRune(r2) {
			case ncRemove:
				nb.remove(j, s2)
			case ncFullSymbol:
				if symbolFolds(symbolsSeen) {
					nb.fold(j, r2)
				}
				symbolsSeen++
			case ncJoiner:
				left := prevASCII
				if symbolsSeen > 0 {
					left = symbolFolds(symbolsSeen - 1)
				}
				right := nextASCII
				if symbolsSeen < symbols {
					right = symbolFolds(symbolsSeen)
				}
				if left && right {
					nb.remove(j, s2)
				}
			}
			j += s2
		}
		i = end
	}
	return nb.finish()
}

// fullWidthRightParen is "）", which folds after a letter or digit.
const fullWidthRightParen = 0xFF09

// isLeadSymbol reports whether r is one of the full-width symbols that fold
// before a letter or digit: ＋ （ ） － ． ／ ＃ ＠ ＿ ：.
func isLeadSymbol(r rune) bool {
	switch r {
	case 0xFF0B, 0xFF08, 0xFF09, 0xFF0D, 0xFF0E, 0xFF0F, 0xFF03, 0xFF20, 0xFF3F, 0xFF1A:
		return true
	}
	return false
}

// isAlnumAfterFold: ASCII letter or digit, or its full-width form.
func isAlnumAfterFold(r rune) bool {
	return isASCIIAlnum(r) || classifyNormRune(r) == ncFullAlnum
}

// isASCIIAfterFold: ASCII, or a full-width letter or digit (always folded).
// Callers only pass visible characters outside a cluster, so a full-width
// symbol never reaches this function.
func isASCIIAfterFold(r rune) bool {
	return r < utf8.RuneSelf || classifyNormRune(r) == ncFullAlnum
}

// normBuilder accumulates the normalized text and its runs. Edits arrive in
// source order; the unchanged source between them is copied lazily.
type normBuilder struct {
	src     string
	out     strings.Builder
	runs    []normRun
	flushed int // source bytes before this offset are accounted for
	changed bool
}

// emit appends n normalized bytes that come from source bytes starting at
// srcPos, width source bytes each, extending the last run when contiguous.
func (b *normBuilder) emit(srcPos, n, width int) {
	norm := b.out.Len() - n // bytes are already written
	if k := len(b.runs) - 1; k >= 0 {
		last := &b.runs[k]
		if last.width == width && last.norm+last.n == norm && last.src+last.n*last.width == srcPos {
			last.n += n
			return
		}
	}
	b.runs = append(b.runs, normRun{norm: norm, src: srcPos, n: n, width: width})
}

// copyTo copies the unchanged source from the last edit up to pos.
func (b *normBuilder) copyTo(pos int) {
	if !b.changed {
		b.out.Grow(len(b.src)) // first edit: the output is needed after all
		b.changed = true
	}
	if pos > b.flushed {
		b.out.WriteString(b.src[b.flushed:pos])
		b.emit(b.flushed, pos-b.flushed, 1)
	}
	b.flushed = pos
}

// fold replaces the full-width rune r at srcPos with its ASCII form.
func (b *normBuilder) fold(srcPos int, r rune) {
	b.copyTo(srcPos)
	b.out.WriteByte(byte(r - fullWidthOffset))
	size := utf8.RuneLen(r)
	b.emit(srcPos, 1, size)
	b.flushed = srcPos + size
}

// remove drops the size source bytes at srcPos.
func (b *normBuilder) remove(srcPos, size int) {
	b.copyTo(srcPos)
	b.flushed = srcPos + size
}

func (b *normBuilder) finish() normalizedText {
	if !b.changed {
		return identityNormalization(b.src)
	}
	b.copyTo(len(b.src))
	return normalizedText{src: b.src, text: b.out.String(), changed: true, runs: b.runs}
}

// runAt returns the run holding normalized byte j (0 <= j < len(text)).
func (nt *normalizedText) runAt(j int) normRun {
	k := sort.Search(len(nt.runs), func(k int) bool {
		return nt.runs[k].norm+nt.runs[k].n > j
	})
	return nt.runs[k]
}

// srcStart and srcEnd give the source byte range of normalized byte j.
func (nt *normalizedText) srcStart(j int) int {
	r := nt.runAt(j)
	return r.src + (j-r.norm)*r.width
}

func (nt *normalizedText) srcEnd(j int) int {
	r := nt.runAt(j)
	return r.src + (j-r.norm+1)*r.width
}

// toSource maps a normalized span [start, end) to the source span from the
// first source byte of its first character to the last source byte of its
// last character. Removed characters inside the span are covered, so
// redaction removes them too. ok is false for an empty or out-of-range span.
func (nt *normalizedText) toSource(start, end int) (int, int, bool) {
	if !nt.changed {
		return start, end, 0 <= start && start < end && end <= len(nt.text)
	}
	if start < 0 || start >= end || end > len(nt.text) {
		return 0, 0, false
	}
	return nt.srcStart(start), nt.srcEnd(end - 1), true
}

// findingsToSource rewrites findings from normalized offsets to source
// offsets in place. An End past the normalized text is clamped (over-redact
// rather than drop); an empty or negative span cannot be mapped and is
// dropped with a log line. Mapped spans are widened to UTF-8 boundaries of
// the source, so a recognizer that returns a mid-rune offset can never leave
// part of a character behind.
func (nt *normalizedText) findingsToSource(findings []RecognizerResult) []RecognizerResult {
	if !nt.changed {
		return findings
	}
	out := findings[:0]
	for _, r := range findings {
		if r.End > len(nt.text) {
			r.End = len(nt.text)
		}
		s, e, ok := nt.toSource(r.Start, r.End)
		if !ok {
			log.Printf("analyzer: dropping %s finding with invalid span [%d,%d) for normalized text of %d bytes",
				r.EntityType, r.Start, r.End, len(nt.text))
			continue
		}
		for s > 0 && !utf8.RuneStart(nt.src[s]) {
			s--
		}
		for e < len(nt.src) && !utf8.RuneStart(nt.src[e]) {
			e++
		}
		r.Start, r.End = s, e
		out = append(out, r)
	}
	return out
}

// backfillFindings adds to kept whatever the shadow findings cover and kept
// does not. Both are in source (cleanText) offsets; shadow is the
// un-normalized run after steps 5 to 8.
//
// With resolved (RemoveConflicts), kept and shadow are each free of overlaps
// and the result must stay so, or the anonymizer's own conflict pass would
// drop spans again. Each shadow finding therefore contributes only its
// stretches outside every kept span, as findings of its own type and score;
// a kept UUID or GEO_COORDINATES finding does not count as covering, and
// gives way to them. A stretch of whitespace and invisible characters alone
// is not added.
// Without resolved, the caller gets every finding anyway, so shadow findings
// are added whole unless an identical one (same span and type) is present.
func backfillFindings(src string, kept, shadow []RecognizerResult, resolved bool) []RecognizerResult {
	if len(shadow) == 0 {
		return kept
	}
	if !resolved {
		type key struct {
			start, end int
			entity     string
		}
		have := make(map[key]int, len(kept)+len(shadow))
		for i, r := range kept {
			k := key{r.Start, r.End, r.EntityType}
			if _, dup := have[k]; !dup {
				have[k] = i
			}
		}
		for _, r := range shadow {
			k := key{r.Start, r.End, r.EntityType}
			if i, dup := have[k]; dup {
				if r.Score > kept[i].Score {
					kept[i].Score = r.Score
				}
				continue
			}
			have[k] = len(kept)
			kept = append(kept, r)
		}
		SortResults(kept)
		return kept
	}

	// A UUID or GEO_COORDINATES finding is detect-only, so it is not
	// coverage: the server leaves a UUID verbatim, and another finding under
	// it would otherwise stay in clear text. As in RemoveConflicts, such a
	// finding keeps only the bytes no other finding covers. Kept and shadow
	// findings of other types are placed first, then the kept UUID/GEO
	// findings fill what is left, then the shadow ones.
	var hard, soft, shadowSoft []RecognizerResult
	for _, r := range kept {
		if neverEvicts(r) {
			soft = append(soft, r)
		} else {
			hard = append(hard, r)
		}
	}
	covered := coveredIntervals(hard)
	out := hard
	for _, r := range shadow {
		if neverEvicts(r) {
			shadowSoft = append(shadowSoft, r)
			continue
		}
		out = appendUncovered(src, out, r, covered)
	}
	for _, group := range [][]RecognizerResult{soft, shadowSoft} {
		if len(group) == 0 {
			continue
		}
		covered = coveredIntervals(out)
		for _, r := range group {
			out = appendUncovered(src, out, r, covered)
		}
	}
	if len(out) != len(kept) || len(soft) > 0 {
		SortResults(out)
	}
	return out
}

// appendUncovered appends to out the stretches of r outside every covered
// interval (sorted, disjoint), each as a finding of r's type and score. A
// stretch of whitespace and invisible characters alone is not added.
func appendUncovered(src string, out []RecognizerResult, r RecognizerResult, covered [][2]int) []RecognizerResult {
	pos := r.Start
	k := sort.Search(len(covered), func(i int) bool { return covered[i][1] > r.Start })
	for pos < r.End {
		if k < len(covered) && covered[k][0] <= pos {
			pos = covered[k][1] // inside a covered span: skip to its end
			k++
			continue
		}
		gapEnd := r.End
		if k < len(covered) && covered[k][0] < gapEnd {
			gapEnd = covered[k][0]
		}
		if ps, pe := trimLineBreakEdges(src, pos, gapEnd); ps < pe && hasVisibleRune(src[ps:pe]) {
			piece := r
			piece.Start, piece.End = ps, pe
			out = append(out, piece)
		}
		pos = gapEnd
	}
	return out
}

// coveredIntervals returns the union of the findings' spans as sorted,
// disjoint [start, end) pairs.
func coveredIntervals(findings []RecognizerResult) [][2]int {
	spans := make([][2]int, 0, len(findings))
	for _, r := range findings {
		if r.Start < r.End {
			spans = append(spans, [2]int{r.Start, r.End})
		}
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i][0] < spans[j][0] })
	out := spans[:0]
	for _, sp := range spans {
		if n := len(out); n > 0 && sp[0] <= out[n-1][1] {
			if sp[1] > out[n-1][1] {
				out[n-1][1] = sp[1]
			}
			continue
		}
		out = append(out, sp)
	}
	return out
}

// hasVisibleRune reports whether s holds anything but whitespace and the
// invisible characters the normalizer removes or may remove.
func hasVisibleRune(s string) bool {
	for _, r := range s {
		if unicode.IsSpace(r) {
			continue
		}
		if c := classifyNormRune(r); c == ncRemove || c == ncJoiner {
			continue
		}
		return true
	}
	return false
}

// normalizeTerms normalizes allow- and deny-list entries for comparison with
// the normalized text. A term is normalized without the text around it, so
// a full-width symbol at its edge would be kept even where the text folds
// it ("！１２" is "!12" after a letter, "！12" after a space).
// Each changed term therefore yields two forms: normalized on its own, and
// normalized between ASCII digits (as if the text folded its edges). Returns
// terms itself when no term changes.
func normalizeTerms(terms []string) []string {
	var out []string
	for i, t := range terms {
		alone := normalizeText(t).text
		// The '0' brackets are ASCII and never rewritten, so dropping one
		// byte at each end of the result removes exactly them.
		bracketed := normalizeText("0" + t + "0").text
		inText := bracketed[1 : len(bracketed)-1]
		if out == nil {
			if alone == t && inText == t {
				continue
			}
			out = make([]string, i, len(terms)+1)
			copy(out, terms[:i])
		}
		out = append(out, alone)
		if inText != alone {
			out = append(out, inText)
		}
	}
	if out == nil {
		return terms
	}
	return out
}
