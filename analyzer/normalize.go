package analyzer

import (
	"log"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/anonde-io/anonde/internal/textscan"
)

// Text normalization: Analyze runs recognizers on a copy with zero-width
// characters removed and full-width forms folded to ASCII, then maps findings
// back to the caller's bytes. Deliberately narrow (no NFKC) so it is safe for
// any language. U+200C/U+200D are removed only between ASCII neighbours.
//
// Presidio deviations: it keeps U+200C/U+200D everywhere, and folds symbols
// only between letters or digits (missing "＋" leads and "（０３０）").
//
// Pattern recognizers read the normalized text with one more rule
// (patternText): a no-break space (U+00A0, U+202F) between two digits reads
// as a space, so an ID pattern that allows spaces matches "046\u00A0454".
// NER does not: any change to its input can move model scores elsewhere in
// the text.

// normRun maps normalized bytes [norm, norm+n) to source bytes
// [src, src+n*width): width 1 for copied bytes, 3 for folded full-width
// characters, 2 or 3 for a no-break space read as a space (patternText).
// Source bytes between two runs were removed.
type normRun struct {
	norm, src, n, width int
}

// normalizedText is a normalized text and its alignment with the source.
type normalizedText struct {
	src  string // text before normalization
	text string // text the recognizers see
	// changed reports text != src. When false, runs is nil.
	changed bool
	// runs covers text contiguously, in order.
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
	ncFullSymbol                  // other full-width ASCII form: folded conditionally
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
// U+FF01..U+FF5E with 0xEF. Continuation bytes are 0x80..0xBF, so the scan
// never lands inside a rune.
func isNormLeadByte(b byte) bool {
	return b == 0xC2 || b == 0xE2 || b == 0xEF
}

// mayNeedNormalization is a no-allocation byte-scan fast path: false means src
// has no character the normalizer touches.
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
		// full-width symbols; its symbols form one run, invisibles ignored.
		// The rune before i is visible, since clusters are maximal.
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
		// symbolFolds reports whether the k-th symbol of the cluster folds.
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

// isASCIIAfterFold: ASCII, or a full-width letter or digit. Callers pass only
// visible characters outside a cluster, never a full-width symbol.
func isASCIIAfterFold(r rune) bool {
	return r < utf8.RuneSelf || classifyNormRune(r) == ncFullAlnum
}

// patternText derives the pattern recognizers' text from normalized text src:
// a maximal stretch of no-break spaces and joiners holding exactly one
// no-break space, between two ASCII digits, becomes one space. Its joiners go
// with it, since a space is ASCII (as between ASCII neighbours above).
// Pattern findings map back to src with findingsToSource.
func patternText(src string) normalizedText {
	if !strings.Contains(src, "\u00A0") && !strings.Contains(src, "\u202F") {
		return identityNormalization(src)
	}
	nb := normBuilder{src: src}
	for i := 0; i < len(src); {
		if src[i] != 0xC2 && src[i] != 0xE2 { // lead bytes of U+00A0, U+200C/D, U+202F
			i++
			continue
		}
		end, spaces, at, size := i, 0, 0, 0
		for end < len(src) {
			r, n := utf8.DecodeRuneInString(src[end:])
			if r == 0x00A0 || r == 0x202F {
				spaces++
				at, size = end, n
			} else if r != 0x200C && r != 0x200D {
				break
			}
			end += n
		}
		if end == i {
			_, n := utf8.DecodeRuneInString(src[i:])
			i += n
			continue
		}
		if spaces == 1 && i > 0 && end < len(src) && isASCIIDigit(src[i-1]) && isASCIIDigit(src[end]) {
			for j := i; j < end; {
				_, n := utf8.DecodeRuneInString(src[j:])
				if j == at {
					nb.space(at, size)
				} else {
					nb.remove(j, n)
				}
				j += n
			}
		}
		i = end
	}
	return nb.finish()
}

func isASCIIDigit(b byte) bool { return b >= '0' && b <= '9' }

// normBuilder accumulates the normalized text and runs. Edits arrive in source
// order; unchanged source is copied lazily.
type normBuilder struct {
	src     string
	out     strings.Builder
	runs    []normRun
	flushed int // source bytes before this offset are accounted for
	changed bool
}

// emit appends n normalized bytes from source bytes at srcPos, extending the
// last run when contiguous.
func (b *normBuilder) emit(srcPos, n, width int) {
	norm := b.out.Len() - n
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

// space replaces the no-break space of size bytes at srcPos with ' '.
func (b *normBuilder) space(srcPos, size int) {
	b.copyTo(srcPos)
	b.out.WriteByte(' ')
	b.emit(srcPos, 1, size)
	b.flushed = srcPos + size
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

// toSource maps a normalized span [start, end) to the source span, covering
// removed characters inside it so redaction removes them too. ok is false for
// an empty or out-of-range span.
func (nt *normalizedText) toSource(start, end int) (int, int, bool) {
	if !nt.changed {
		return start, end, 0 <= start && start < end && end <= len(nt.text)
	}
	if start < 0 || start >= end || end > len(nt.text) {
		return 0, 0, false
	}
	return nt.srcStart(start), nt.srcEnd(end - 1), true
}

// findingsToSource rewrites findings from normalized to source offsets in
// place. An End past the text is clamped (over-redact rather than drop); an
// unmappable span is dropped. Spans widen to UTF-8 boundaries so a mid-rune
// offset never leaves part of a character behind.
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

// clampSpans clamps each End to src and drops the spans that still do not
// fit, so a recognizer's span is never sliced out of range.
func clampSpans(src string, findings []RecognizerResult) []RecognizerResult {
	out := findings[:0]
	for _, r := range findings {
		r.End = min(r.End, len(src))
		if r.Start < 0 || r.Start >= r.End {
			continue
		}
		out = append(out, r)
	}
	return out
}

// backfillFindings adds to kept whatever the shadow findings cover and kept
// does not (both in cleanText offsets). With resolved, the result must stay
// overlap-free, so each shadow finding adds only its stretches outside every
// kept span; a kept UUID or GEO_COORDINATES finding does not count as
// covering. Without it, shadow findings are added whole unless identical.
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

	// UUID and GEO_COORDINATES findings are detect-only (the server leaves
	// them verbatim), so they are not coverage: place other findings first,
	// then these fill what is left.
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

// appendUncovered appends r's stretches outside the covered intervals (sorted,
// disjoint). As in the resolver, a stretch with nothing to hide is skipped
// and edge white space with a line break is trimmed.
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
		if ps, pe := textscan.TrimLineBreakEdges(src, pos, gapEnd); ps < pe && leftoverHides(src, ps, pe) {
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

// normalizeTerms normalizes allow- and deny-list entries for comparison with
// the normalized text. An edge symbol may fold in the text but not alone
// ("！１２" is "!12" after a letter, "！12" after a space), so each changed term
// yields two forms: alone, and between ASCII digits.
func normalizeTerms(terms []string) []string {
	var out []string
	for i, t := range terms {
		alone := normalizeText(t).text
		// The ASCII '0' brackets are never rewritten, so trimming one byte at
		// each end removes exactly them.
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
