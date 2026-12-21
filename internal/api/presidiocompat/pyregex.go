package presidiocompat

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp/syntax"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// Request-supplied regexes (ad-hoc patterns, deny lists, the regex allow
// list) are written for Python's `regex` module, which Presidio uses.
// They run here on Go's regexp/syntax programs with a small matcher of
// our own (pyRegex.find), so that the parts of Python's semantics RE2
// would silently change are kept:
//
//   - \w \W \d \D \s \S are Unicode classes (ASCII ones under the ASCII
//     flag), where RE2's are always ASCII;
//   - \b and \B are Unicode word boundaries, where RE2's are ASCII;
//   - {,n} means {0,n}, where RE2 reads it as literal text;
//   - \Z is the end of the text, \uXXXX and \UXXXXXXXX are code points;
//   - case-insensitive matching follows Python's case pairs (pyfold.go),
//     not RE2's: the Turkish dotted and dotless i, a few Greek letters,
//     and ASCII-only folding under the ASCII flag.
//
// Syntax with no RE2 equivalent (lookarounds, backreferences, atomic
// groups, possessive quantifiers, VERBOSE, POSIX classes, \Q…\E) is
// refused with 400, never dropped. The matcher checks the request's
// context and time budget as it goes, so a slow regex cannot outlive the
// request.

// Python regex flag bits as Presidio passes them (Presidio compiles with
// the third-party `regex` module, whose ASCII bit is 128, not the stdlib
// re's 256).
const (
	pyIgnoreCase = 2
	pyMultiline  = 8
	pyDotAll     = 16
	pyUnicode    = 32   // the default for str patterns
	pyASCII      = 128  // ASCII-only \w \d \s \b and case folding
	pyVersion0   = 8192 // the `regex` module's default behaviour; no-op

	// defaultRegexFlags is Presidio's default for ad-hoc patterns, deny
	// lists and allow-list regexes: DOTALL | MULTILINE | IGNORECASE.
	defaultRegexFlags = pyDotAll | pyMultiline | pyIgnoreCase
)

// validateRegexFlags rejects flags anonde cannot honour (VERBOSE, LOCALE,
// VERSION1, fuzzy matching, …) rather than dropping them.
func validateRegexFlags(flags int) error {
	const supported = pyIgnoreCase | pyMultiline | pyDotAll | pyUnicode | pyASCII | pyVersion0
	if flags < 0 || flags&^supported != 0 {
		return fmt.Errorf("regex flags %d are not supported: anonde accepts IGNORECASE (2), MULTILINE (8), DOTALL (16), UNICODE (32), ASCII (128) and VERSION0 (8192)", flags)
	}
	if flags&pyUnicode != 0 && flags&pyASCII != 0 {
		return fmt.Errorf("regex flags %d: ASCII and UNICODE are mutually exclusive", flags)
	}
	return nil
}

// flagPrefix is the RE2 inline flag group for a validated flag set.
// IGNORECASE is not among them: the translator spells case folding out
// itself (pyfold.go).
func flagPrefix(flags int) string {
	var b strings.Builder
	if flags&pyMultiline != 0 {
		b.WriteByte('m')
	}
	if flags&pyDotAll != 0 {
		b.WriteByte('s')
	}
	if b.Len() == 0 {
		return ""
	}
	return "(?" + b.String() + ")"
}

// Python's character classes, as unicode range tables. Python's \w is
// Alphabetic + Mark + Decimal_Number + Connector_Punctuation +
// Join_Control (UTS #18); Alphabetic is the letters, Nl and
// Other_Alphabetic. \s is White_Space, \d is Nd. Checked rune by rune
// against the `regex` module (see TestPyClasses_MatchPython).
var (
	pyWordTables = []*unicode.RangeTable{
		unicode.L, unicode.M, unicode.Nd, unicode.Nl, unicode.Pc,
		unicode.Join_Control, unicode.Other_Alphabetic,
	}
	asciiWord  = &unicode.RangeTable{R16: []unicode.Range16{{'0', '9', 1}, {'A', 'Z', 1}, {'_', '_', 1}, {'a', 'z', 1}}, LatinOffset: 4}
	asciiDigit = &unicode.RangeTable{R16: []unicode.Range16{{'0', '9', 1}}, LatinOffset: 1}
	asciiSpace = &unicode.RangeTable{R16: []unicode.Range16{{'\t', '\r', 1}, {' ', ' ', 1}}, LatinOffset: 2}
)

// isPyWord reports whether r is a Python word character (\w).
func isPyWord(r rune, ascii bool) bool {
	if r < 0 {
		return false
	}
	if ascii {
		return unicode.Is(asciiWord, r)
	}
	return unicode.In(r, pyWordTables...)
}

// pyClassSet is the class body (without brackets) of one Python class
// and of its complement, in RE2 syntax.
type pyClassSet struct{ pos, neg string }

var (
	pyClassOnce sync.Once
	pyClasses   map[string]pyClassSet // key: "w", "d", "s", "aw", "ad", "as"
)

// classBodies builds the RE2 class bodies once. The positive forms are
// compact (\p{L} and friends plus a few explicit ranges); the
// complements are explicit range lists, because RE2 cannot complement a
// union inside a class.
func classBodies() map[string]pyClassSet {
	pyClassOnce.Do(func() {
		word := func(r rune) bool { return isPyWord(r, false) }
		// Word characters outside the five categories: Join_Control and
		// the Other_Alphabetic symbols (circled letters, …).
		var extra strings.Builder
		for _, rg := range runeRanges(func(r rune) bool {
			return word(r) && !unicode.In(r, unicode.L, unicode.M, unicode.Nd, unicode.Nl, unicode.Pc)
		}) {
			extra.WriteString(rangeSyntax(rg))
		}
		pyClasses = map[string]pyClassSet{
			"w":  {pos: `\p{L}\p{M}\p{Nd}\p{Nl}\p{Pc}` + extra.String(), neg: rangesSyntax(runeRanges(func(r rune) bool { return !word(r) }))},
			"d":  {pos: `\p{Nd}`, neg: `\P{Nd}`},
			"s":  {pos: rangesSyntax(runeRanges(func(r rune) bool { return unicode.Is(unicode.White_Space, r) })), neg: rangesSyntax(runeRanges(func(r rune) bool { return !unicode.Is(unicode.White_Space, r) }))},
			"aw": {pos: `0-9A-Z_a-z`, neg: rangesSyntax(runeRanges(func(r rune) bool { return !unicode.Is(asciiWord, r) }))},
			"ad": {pos: `0-9`, neg: rangesSyntax(runeRanges(func(r rune) bool { return !unicode.Is(asciiDigit, r) }))},
			"as": {pos: `\t-\r `, neg: rangesSyntax(runeRanges(func(r rune) bool { return !unicode.Is(asciiSpace, r) }))},
		}
	})
	return pyClasses
}

// runeRanges returns the maximal ranges of valid code points satisfying in.
func runeRanges(in func(rune) bool) [][2]rune {
	var out [][2]rune
	for r := rune(0); r <= unicode.MaxRune; r++ {
		if r >= 0xD800 && r <= 0xDFFF {
			continue // surrogates are not valid in UTF-8 text
		}
		if !in(r) {
			continue
		}
		if n := len(out); n > 0 && (out[n-1][1] == r-1 || (out[n-1][1] == 0xD7FF && r == 0xE000)) {
			out[n-1][1] = r
		} else {
			out = append(out, [2]rune{r, r})
		}
	}
	return out
}

func rangeSyntax(rg [2]rune) string {
	if rg[0] == rg[1] {
		return fmt.Sprintf(`\x{%X}`, rg[0])
	}
	return fmt.Sprintf(`\x{%X}-\x{%X}`, rg[0], rg[1])
}

func rangesSyntax(rs [][2]rune) string {
	var b strings.Builder
	for _, rg := range rs {
		b.WriteString(rangeSyntax(rg))
	}
	return b.String()
}

// maxTranslatedBytes caps the RE2 text a request regex expands to
// (\W inside a set expands to a long range list).
const maxTranslatedBytes = 1 << 20

// translatePython rewrites a Python `regex` pattern into RE2 syntax with
// the same meaning, or explains why it cannot. The result is meant to be
// compiled without RE2's case folding: under IGNORECASE every literal and
// set comes out as an explicit class of the cases Python matches.
func translatePython(expr string, flags int) (string, error) {
	return translate(expr, flags, false)
}

// translate is translatePython; narrowDollar spells Python's $ without
// MULTILINE as the end of the text (see compileAllowRegex).
func translate(expr string, flags int, narrowDollar bool) (string, error) {
	if !utf8.ValidString(expr) {
		return "", errors.New("regex is not valid UTF-8")
	}
	t := &translator{
		narrowDollar: narrowDollar,
		expr:         expr,
		ascii:        flags&pyASCII != 0,
		cur:          flagState{fold: flags&pyIgnoreCase != 0, multi: flags&pyMultiline != 0},
		classes:      classBodies(),
	}
	if err := t.run(); err != nil {
		return "", err
	}
	return t.b.String(), nil
}

// flagState is the part of the inline flags the translator acts on. As
// in RE2, an inline flag group lasts to the end of the enclosing group.
type flagState struct{ fold, multi bool }

type translator struct {
	narrowDollar       bool
	expr               string
	ascii              bool
	cur                flagState
	stack              []flagState // one entry per open group
	classes            map[string]pyClassSet
	b                  bytes.Buffer
	inClass, classOpen bool
	classStart         int  // offset of the open set's "[" in b
	afterClass         bool // the last set item was a class escape
	// The open set's items: class escapes (\w, \p{…}) and everything
	// else; whether one is a case category (\p{Lu}, \p{Ll}, \p{Lt}); and
	// how its one class escape matches on its own (closeClass).
	classEscapes, classOthers int
	classCaseCat              bool
	standalone                string
}

func (t *translator) classKey(c byte) string {
	k := string(c | 0x20) // lower-case letter
	if t.ascii {
		k = "a" + k
	}
	return k
}

// closeClass ends the open set. Under IGNORECASE the set is replaced by
// the explicit class Python matches: a character matches the set when one
// of its cases is in it, a negated set when none is. See caseProperty for
// the Unicode properties.
func (t *translator) closeClass() error {
	single := t.classEscapes == 1 && t.classOthers == 0
	caseCat := t.classCaseCat
	t.inClass, t.classOpen, t.afterClass, t.classCaseCat = false, false, false, false
	t.classEscapes, t.classOthers = 0, 0
	t.b.WriteByte(']')
	if !t.cur.fold {
		return nil
	}
	set := t.b.String()[t.classStart:]
	neg := strings.HasPrefix(set, "[^")
	if neg {
		if caseCat {
			return errCaseCategory
		}
		set = "[" + set[2:]
	}
	var cls []rune
	if neg && single {
		// [^\p{Greek}] matches what \P{Greek} does on its own, the wider
		// of Python's two readings.
		var err error
		if cls, err = parseClass("[" + t.standalone + "]"); err != nil {
			return err
		}
		cls = complementPairs(cls)
	} else {
		items, err := parseClass(set)
		if err != nil {
			return err
		}
		cls = foldClosure(items, t.ascii)
		if caseCat {
			cls = normalizePairs(append(slices.Clone(cls), casedLetters()...))
		}
		if neg {
			cls = complementPairs(cls)
		}
	}
	t.b.Truncate(t.classStart)
	t.b.WriteString(classSyntax(cls))
	return nil
}

// errCaseCategory refuses a negated case category under IGNORECASE.
var errCaseCategory = errors.New(`under IGNORECASE, \P{Lu}, \P{Ll}, \P{Lt} and negated sets holding \p{Lu}, \p{Ll} or \p{Lt} are not supported: Python's regex module matches them differently depending on the pattern around them`)

var (
	casedOnce sync.Once
	cased     []rune
)

// casedLetters is Lu + Ll + Lt as flat range pairs.
func casedLetters() []rune {
	casedOnce.Do(func() {
		cased, _ = parseClass(`[\p{Lu}\p{Ll}\p{Lt}]`)
	})
	return cased
}

// caseProperty writes a Unicode property under IGNORECASE. Python's
// `regex` module reads one two ways, depending on the pattern around it:
// on its own, \p{Greek} is the script and \p{Lu} any cased letter; inside
// a set, or merged into one by its optimiser (a|\p{Lu}, x*?\p{Lu}), a
// character matches when one of its cases has the property. anonde takes
// the union of the two, a superset of either: at most a few more
// characters (µ for \p{Greek}, ΐ for \p{Lu}). For the negated case
// categories the two readings are far apart (\P{Ll} alone matches no
// cased letter, in a set nearly every one), so they are refused.
func (t *translator) caseProperty(raw, name string, negated bool) error {
	caseCat := name == "Lu" || name == "Ll" || name == "Lt"
	if negated && caseCat {
		return errCaseCategory
	}
	if t.inClass {
		t.classCaseCat = t.classCaseCat || caseCat
		t.classItem(raw, "", raw)
		return nil
	}
	cls, err := parseClass("[" + raw + "]")
	if err != nil {
		return err
	}
	cls = foldClosure(cls, false)
	if caseCat {
		cls = normalizePairs(append(slices.Clone(cls), casedLetters()...))
	}
	t.b.WriteString(classSyntax(cls))
	return nil
}

// classItem writes a class escape: inSet inside a set, outside as given.
// standalone is how the escape matches on its own under IGNORECASE.
func (t *translator) classItem(inSet, outside, standalone string) {
	if !t.inClass {
		t.b.WriteString(outside)
		return
	}
	t.afterClass = true
	t.classEscapes++
	t.classOthers--
	t.standalone = standalone
	t.b.WriteString(inSet)
}

// parseClass returns the code points of an RE2 class as flat range pairs.
func parseClass(set string) ([]rune, error) {
	re, err := syntax.Parse(set, syntax.Perl)
	if err != nil {
		return nil, err
	}
	switch re.Op {
	case syntax.OpCharClass:
		return re.Rune, nil
	case syntax.OpLiteral:
		if len(re.Rune) == 1 {
			return []rune{re.Rune[0], re.Rune[0]}, nil
		}
	case syntax.OpAnyChar:
		return []rune{0, unicode.MaxRune}, nil
	}
	return nil, fmt.Errorf("unexpected set %s", set)
}

// literal writes a literal character outside a set; text is how the
// pattern spelled it.
func (t *translator) literal(r rune, text string) {
	if t.cur.fold {
		if cs := pyAllCases(r, t.ascii); len(cs) > 1 {
			t.b.WriteString(foldLiteral(r, t.ascii))
			return
		}
	}
	t.b.WriteString(text)
}

// copyBraced copies expr[i:] through the next "}" and returns the index
// after it.
func (t *translator) copyBraced(i int) (int, error) {
	j := strings.IndexByte(t.expr[i:], '}')
	if j < 0 {
		return 0, errors.New("unterminated {…} in an escape")
	}
	t.b.WriteString(t.expr[i : i+j+1])
	return i + j + 1, nil
}

func (t *translator) run() error {
	expr := t.expr
	for i := 0; i < len(expr); {
		if t.b.Len() > maxTranslatedBytes {
			return fmt.Errorf("regex expands to more than %d bytes", maxTranslatedBytes)
		}
		c := expr[i]
		if c == '\\' {
			next, err := t.escape(i)
			if err != nil {
				return err
			}
			i = next
			continue
		}
		if t.inClass {
			switch {
			case c == '[' && i+1 < len(expr) && (expr[i+1] == ':' || expr[i+1] == '=' || expr[i+1] == '.'):
				return errors.New("POSIX classes such as [:alpha:] are not supported")
			case c == '^' && t.classOpen && expr[i-1] == '[':
				t.b.WriteByte(c)
				i++
				continue // a "]" right after "[^" is still literal
			case c == ']' && !t.classOpen:
				if err := t.closeClass(); err != nil {
					return err
				}
				i++
				continue
			case c == ']' || c == '[' || c == '-' && t.afterClass:
				// A "]" first in a set and a "[" anywhere in it are literal
				// in Python's default (VERSION0) syntax, and so is a "-"
				// after a class escape ([\w-z]).
				t.b.WriteString(`\` + string(c))
				t.classOpen, t.afterClass = false, false
				t.classOthers++
				i++
				continue
			}
			_, size := utf8.DecodeRuneInString(expr[i:])
			t.b.WriteString(expr[i : i+size])
			t.classOpen, t.afterClass = false, false
			t.classOthers++
			i += size
			continue
		}
		switch c {
		case '[':
			t.classStart = t.b.Len()
			t.b.WriteByte(c)
			t.inClass, t.classOpen = true, true
			i++
			continue
		case '{':
			// Python reads {,n} as {0,n}; RE2 reads it as literal text.
			if j := strings.IndexByte(expr[i:], '}'); j > 1 && expr[i+1] == ',' && isDigits(expr[i+2:i+j]) {
				t.b.WriteString("{0," + expr[i+2:i+j] + "}")
				i += j + 1
				continue
			}
		case '$':
			if !t.cur.multi {
				// Python's $ without MULTILINE matches at the end and before
				// a final newline. RE2 has no lookahead to say "final", so
				// for detection match before any newline (wider), and for
				// the allow list only at the end (narrower): either way a
				// finding is never let through that Python would catch.
				if t.narrowDollar {
					t.b.WriteString(`\z`)
				} else {
					t.b.WriteString(`(?m:$)`)
				}
				i++
				continue
			}
		case '(':
			next, err := t.group(i)
			if err != nil {
				return err
			}
			i = next
			continue
		case ')':
			if n := len(t.stack); n > 0 {
				t.cur, t.stack = t.stack[n-1], t.stack[:n-1]
			}
		}
		r, size := utf8.DecodeRuneInString(expr[i:])
		t.literal(r, expr[i:i+size])
		i += size
	}
	if t.inClass {
		return errors.New("unterminated set")
	}
	return nil
}

// escape translates the escape sequence at expr[i] and returns the index
// after it.
func (t *translator) escape(i int) (int, error) {
	expr := t.expr
	if i+1 >= len(expr) {
		return 0, errors.New("regex ends with a backslash")
	}
	n := expr[i+1]
	if t.inClass {
		t.classOpen, t.afterClass = false, false
		t.classOthers++ // undone by classItem for a class escape
	}
	switch n {
	case 'w', 'd', 's':
		// Python's classes are closed under its case pairs, so folding
		// leaves them as they are.
		cls := t.classes[t.classKey(n)]
		t.classItem(cls.pos, "["+cls.pos+"]", cls.pos)
		return i + 2, nil
	case 'W', 'D', 'S':
		cls := t.classes[t.classKey(n|0x20)]
		t.classItem(cls.neg, "[^"+cls.pos+"]", cls.neg)
		return i + 2, nil
	case 'b':
		if t.inClass {
			t.b.WriteString(`\x08`) // backspace inside a set, as in Python
		} else {
			t.b.WriteString(`\b`)
		}
		return i + 2, nil
	case 'B', 'Z', 'A':
		if t.inClass {
			return 0, fmt.Errorf(`\%c inside a set is not supported`, n)
		}
		if n == 'Z' {
			t.b.WriteString(`\z`) // Python's \Z is the end of the text
		} else {
			t.b.WriteString(expr[i : i+2])
		}
		return i + 2, nil
	case 'u', 'U':
		digits := 4
		if n == 'U' {
			digits = 8
		}
		if i+2+digits > len(expr) || !isHex(expr[i+2:i+2+digits]) {
			return 0, fmt.Errorf(`\%c needs %d hex digits`, n, digits)
		}
		hex := expr[i+2 : i+2+digits]
		v, err := strconv.ParseUint(hex, 16, 32)
		if err != nil || v > unicode.MaxRune {
			return 0, fmt.Errorf(`\%c%s is not a code point`, n, hex)
		}
		t.escapedLiteral(rune(v), `\x{`+hex+`}`)
		return i + 2 + digits, nil
	case 'x':
		if i+2 < len(expr) && expr[i+2] == '{' {
			j := strings.IndexByte(expr[i:], '}')
			if j < 0 || !isHex(expr[i+3:i+j]) {
				return 0, errors.New(`\x{…} needs hex digits`)
			}
			v, err := strconv.ParseUint(expr[i+3:i+j], 16, 32)
			if err != nil || v > unicode.MaxRune {
				return 0, fmt.Errorf(`%s is not a code point`, expr[i:i+j+1])
			}
			t.escapedLiteral(rune(v), expr[i:i+j+1])
			return i + j + 1, nil
		}
		if i+4 <= len(expr) && isHex(expr[i+2:i+4]) {
			v, _ := strconv.ParseUint(expr[i+2:i+4], 16, 8)
			t.escapedLiteral(rune(v), expr[i:i+4])
			return i + 4, nil
		}
		return 0, errors.New(`\x needs two hex digits`)
	case 'p', 'P':
		end := i + 3 // \pL
		if i+2 < len(expr) && expr[i+2] == '{' {
			j := strings.IndexByte(expr[i:], '}')
			if j < 0 {
				return 0, errors.New(`unterminated \p{…}`)
			}
			end = i + j + 1
		}
		if end > len(expr) {
			return 0, errors.New(`\p needs a property name`)
		}
		if t.ascii {
			// Python then limits most properties to ASCII, but not all
			// of them under IGNORECASE; refuse rather than guess.
			return 0, errors.New(`\p{…} and \P{…} are not supported with the ASCII flag`)
		}
		name := strings.Trim(expr[i+2:end], "{}")
		if strings.HasPrefix(name, "^") { // \p{^X} is \P{X}
			name = name[1:]
			n ^= 'p' ^ 'P'
		}
		raw := `\p{` + name + `}`
		if n == 'P' {
			raw = `\P{` + name + `}`
		}
		if !t.cur.fold {
			t.classItem(raw, raw, raw)
			return end, nil
		}
		return end, t.caseProperty(raw, name, n == 'P')
	case '1', '2', '3', '4', '5', '6', '7', '8', '9', 'g':
		return 0, errors.New("backreferences are not supported")
	case 'Q', 'E', 'C', 'X', 'K', 'G', 'R', 'N', 'L', 'l':
		return 0, fmt.Errorf(`\%c is not supported`, n)
	}
	// Everything else (\. \t \- …) means the same in both engines, or RE2
	// refuses it at compile time. An escaped punctuation character is the
	// character itself.
	r, size := utf8.DecodeRuneInString(expr[i+1:])
	text := expr[i : i+1+size]
	if !t.inClass && r < utf8.RuneSelf && !isAlnum(byte(r)) {
		t.literal(r, text)
	} else {
		t.b.WriteString(text)
	}
	return i + 1 + size, nil
}

// escapedLiteral writes a character given by code point (\x41, \u0130):
// inside a set as itself (closeClass folds the set), outside as a literal.
func (t *translator) escapedLiteral(r rune, text string) {
	if t.inClass {
		t.b.WriteString(text)
		return
	}
	t.literal(r, text)
}

// group translates the header of a group at expr[i] ("(", "(?:", "(?P<n>",
// "(?i)", "(?i:", …), refusing the kinds RE2 cannot run, and returns the
// index after the header. IGNORECASE never reaches RE2: the translator
// tracks it and folds by itself; MULTILINE and DOTALL pass through.
func (t *translator) group(i int) (int, error) {
	expr := t.expr
	if i+1 >= len(expr) || expr[i+1] != '?' {
		t.stack = append(t.stack, t.cur)
		t.b.WriteByte('(')
		return i + 1, nil
	}
	rest := expr[i+2:]
	switch {
	case strings.HasPrefix(rest, "="), strings.HasPrefix(rest, "!"),
		strings.HasPrefix(rest, "<="), strings.HasPrefix(rest, "<!"):
		return 0, errors.New("lookahead and lookbehind assertions are not supported")
	case strings.HasPrefix(rest, ">"):
		return 0, errors.New("atomic groups are not supported")
	case strings.HasPrefix(rest, "P="), strings.HasPrefix(rest, "P>"), strings.HasPrefix(rest, "&"):
		return 0, errors.New("backreferences and group calls are not supported")
	case strings.HasPrefix(rest, "("), strings.HasPrefix(rest, "|"), strings.HasPrefix(rest, "#"):
		return 0, errors.New("conditionals, branch resets and comments are not supported")
	case strings.HasPrefix(rest, "P<"), strings.HasPrefix(rest, "<"):
		// Named group: copy the name untouched.
		j := strings.IndexByte(rest, '>')
		if j < 0 {
			return 0, errors.New("unterminated group name")
		}
		t.stack = append(t.stack, t.cur)
		t.b.WriteString(expr[i : i+2+j+1])
		return i + 2 + j + 1, nil
	}
	j := strings.IndexAny(rest, ":)")
	if j < 0 {
		return 0, errors.New("unterminated group")
	}
	scoped := rest[j] == ':'
	next := t.cur
	var on, off strings.Builder
	neg := false
	for _, f := range rest[:j] {
		switch f {
		case '-':
			if neg {
				return 0, errors.New("bad inline flags")
			}
			neg = true
		case 'i':
			next.fold = !neg
		case 'm', 's':
			if f == 'm' {
				next.multi = !neg
			}
			if neg {
				off.WriteRune(f)
			} else {
				on.WriteRune(f)
			}
		default:
			return 0, fmt.Errorf("inline flag %q is not supported (anonde accepts i, m and s)", f)
		}
	}
	flags := on.String()
	if off.Len() > 0 {
		flags += "-" + off.String()
	}
	if scoped {
		t.stack = append(t.stack, t.cur)
		t.cur = next
		t.b.WriteString("(?" + flags + ":")
		return i + 2 + j + 1, nil
	}
	t.cur = next
	if flags != "" {
		t.b.WriteString("(?" + flags + ")")
	}
	return i + 2 + j + 1, nil
}

func isAlnum(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func isHex(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i] | 0x20
		if !(s[i] >= '0' && s[i] <= '9') && !(c >= 'a' && c <= 'f') {
			return false
		}
	}
	return s != ""
}

func isDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return s != ""
}

// pyRegex is a compiled request regex.
type pyRegex struct {
	prog  *syntax.Prog
	ascii bool
	m     *matcher // search's matcher, made on first use
}

// maxProgInsts caps the size of a compiled request regex. The matcher's
// work per text position grows with it; counted repetition makes a
// short pattern a large program ((?:a?){1000} is thousands of
// instructions).
const maxProgInsts = 100_000

// compilePy compiles RE2 syntax (already translated, or built by anonde
// with case folding spelled out) under Python flags.
func compilePy(re2 string, flags int) (*pyRegex, error) {
	tree, err := syntax.Parse(flagPrefix(flags)+re2, syntax.Perl)
	if err != nil {
		return nil, err
	}
	prog, err := syntax.Compile(tree.Simplify())
	if err != nil {
		return nil, err
	}
	if len(prog.Inst) > maxProgInsts {
		return nil, fmt.Errorf("regex compiles to %d instructions, more than the %d allowed; use fewer or smaller counted repetitions", len(prog.Inst), maxProgInsts)
	}
	return &pyRegex{prog: prog, ascii: flags&pyASCII != 0}, nil
}

// compileRequestRegex validates, translates and compiles a request regex
// written for Python's `regex` module.
func compileRequestRegex(expr string, flags int, where string, maxLen int) (*pyRegex, *apiError) {
	return compileRegex(expr, flags, where, maxLen, false)
}

// compileAllowRegex is compileRequestRegex for the regex allow list,
// where matching more would redact less: $ without MULTILINE matches only
// at the end of the finding's text, never before a newline inside it.
func compileAllowRegex(expr string, flags int, where string, maxLen int) (*pyRegex, *apiError) {
	return compileRegex(expr, flags, where, maxLen, true)
}

func compileRegex(expr string, flags int, where string, maxLen int, narrowDollar bool) (*pyRegex, *apiError) {
	if len(expr) > maxLen {
		return nil, newAPIError(http.StatusBadRequest, fmt.Sprintf("%s: regex longer than %d bytes", where, maxLen))
	}
	if err := validateRegexFlags(flags); err != nil {
		return nil, newAPIError(http.StatusBadRequest, where+": "+err.Error())
	}
	re2, err := translate(expr, flags, narrowDollar)
	if err == nil {
		var re *pyRegex
		if re, err = compilePy(re2, flags); err == nil {
			return re, nil
		}
	}
	return nil, newAPIError(http.StatusBadRequest, fmt.Sprintf(
		"%s: regex not supported (anonde runs Presidio's regex syntax without lookarounds, backreferences and other backtracking-only features): %v",
		where, err))
}

// matchBudget bounds the work request regexes may do for one request:
// the request's context (a client that hangs up stops the matching) and
// a deadline. Work is counted in units (matcher threads stepped and
// added, findings merged) across every call, and checked against both
// every budgetUnits units, so no single regex call, however many there
// are, can outlast the budget by more than a few milliseconds.
type matchBudget struct {
	ctx      context.Context
	deadline time.Time
	work     int // units spent since the last check
}

// budgetUnits is how much work runs between two checks.
const budgetUnits = 1 << 16

// spend records n units of work and checks the budget when enough has
// accumulated.
func (b *matchBudget) spend(n int) error {
	if b == nil {
		return nil
	}
	b.work += n
	if b.work < budgetUnits {
		return nil
	}
	b.work = 0
	return b.check()
}

// errRegexBudget is returned when request regexes run past the deadline.
var errRegexBudget = errors.New("regex matching exceeded its time budget")

func (b *matchBudget) check() error {
	if b == nil {
		return nil
	}
	if b.ctx == nil {
		b.ctx = context.Background()
	}
	if err := b.ctx.Err(); err != nil {
		return err
	}
	if !b.deadline.IsZero() && time.Now().After(b.deadline) {
		return errRegexBudget
	}
	return nil
}

// vmEntry is one thread of the matcher: a program counter and the capture
// slots for the whole match (0, 1) and group 1 (2, 3).
type vmEntry struct {
	pc  uint32
	cap [4]int
}

type vmQueue struct {
	sparse []uint32
	dense  []vmEntry
}

func newVMQueue(n int) *vmQueue {
	return &vmQueue{sparse: make([]uint32, n), dense: make([]vmEntry, 0, n)}
}

func (q *vmQueue) has(pc uint32) bool {
	j := q.sparse[pc]
	return int(j) < len(q.dense) && q.dense[j].pc == pc
}

// matcher runs one pyRegex. It is a Pike VM in leftmost-first mode (the
// order Python's backtracking engine prefers alternatives in), as Go's
// own regexp NFA, with Python's word boundaries for \b and \B.
type matcher struct {
	re        *pyRegex
	q0, q1    *vmQueue
	matched   bool
	matchCap  [4]int
	noEmptyAt int
}

func (re *pyRegex) matcher() *matcher {
	n := len(re.prog.Inst)
	return &matcher{re: re, q0: newVMQueue(n), q1: newVMQueue(n), noEmptyAt: -1}
}

// emptyFlags is the set of zero-width assertions true between before and
// after (-1 at the edges of the text).
func (m *matcher) emptyFlags(before, after rune) syntax.EmptyOp {
	var f syntax.EmptyOp
	if before < 0 {
		f |= syntax.EmptyBeginText | syntax.EmptyBeginLine
	} else if before == '\n' {
		f |= syntax.EmptyBeginLine
	}
	if after < 0 {
		f |= syntax.EmptyEndText | syntax.EmptyEndLine
	} else if after == '\n' {
		f |= syntax.EmptyEndLine
	}
	if isPyWord(before, m.re.ascii) != isPyWord(after, m.re.ascii) {
		f |= syntax.EmptyWordBoundary
	} else {
		f |= syntax.EmptyNoWordBoundary
	}
	return f
}

func (m *matcher) add(q *vmQueue, pc uint32, pos int, cap [4]int, flag syntax.EmptyOp) {
	if pc == 0 || q.has(pc) {
		return // pc 0 is the program's fail instruction
	}
	j := len(q.dense)
	q.dense = q.dense[:j+1]
	q.dense[j] = vmEntry{pc: pc}
	q.sparse[pc] = uint32(j)
	i := &m.re.prog.Inst[pc]
	switch i.Op {
	case syntax.InstAlt, syntax.InstAltMatch:
		m.add(q, i.Out, pos, cap, flag)
		m.add(q, i.Arg, pos, cap, flag)
	case syntax.InstEmptyWidth:
		if syntax.EmptyOp(i.Arg)&^flag == 0 {
			m.add(q, i.Out, pos, cap, flag)
		}
	case syntax.InstNop:
		m.add(q, i.Out, pos, cap, flag)
	case syntax.InstCapture:
		if int(i.Arg) < len(cap) {
			cap[i.Arg] = pos
		}
		m.add(q, i.Out, pos, cap, flag)
	case syntax.InstMatch, syntax.InstRune, syntax.InstRune1, syntax.InstRuneAny, syntax.InstRuneAnyNotNL:
		q.dense[j].cap = cap
	}
}

// step advances every thread of clist over rune r at pos.
func (m *matcher) step(clist, nlist *vmQueue, pos, nextPos int, r rune, nextFlag syntax.EmptyOp) {
	for j := 0; j < len(clist.dense); j++ {
		e := &clist.dense[j]
		i := &m.re.prog.Inst[e.pc]
		ok := false
		switch i.Op {
		case syntax.InstMatch:
			if e.cap[0] == pos && pos == m.noEmptyAt {
				continue // Python's finditer: no second empty match here
			}
			m.matched = true
			m.matchCap = e.cap
			m.matchCap[1] = pos
			// Leftmost-first: every later thread has lower priority.
			clist.dense = clist.dense[:j]
			return
		case syntax.InstRune:
			ok = r >= 0 && i.MatchRune(r)
		case syntax.InstRune1:
			ok = r >= 0 && r == i.Rune[0]
		case syntax.InstRuneAny:
			ok = r >= 0
		case syntax.InstRuneAnyNotNL:
			ok = r >= 0 && r != '\n'
		}
		if ok {
			m.add(nlist, i.Out, nextPos, e.cap, nextFlag)
		}
	}
}

// find returns the leftmost-first match starting at or after from, with
// the text before from as context for ^ and \b. caps holds the match
// (0, 1) and group 1 (2, 3; -1 when the group did not take part).
func (m *matcher) find(text string, from int, b *matchBudget) (caps [4]int, ok bool, err error) {
	clist, nlist := m.q0, m.q1
	clist.dense, nlist.dense = clist.dense[:0], nlist.dense[:0]
	m.matched = false
	prev := rune(-1)
	if from > 0 {
		prev, _ = utf8.DecodeLastRuneInString(text[:from])
	}
	pos := from
	r, w := decodeAt(text, pos)
	flag := m.emptyFlags(prev, r)
	if err := b.spend(1); err != nil {
		return caps, false, err
	}
	for {
		if len(clist.dense) == 0 && m.matched {
			break
		}
		if !m.matched {
			m.add(clist, uint32(m.re.prog.Start), pos, [4]int{pos, -1, -1, -1}, flag)
		}
		// The threads stepped now and added by the step are this
		// position's work.
		if err := b.spend(1 + 2*len(clist.dense)); err != nil {
			return caps, false, err
		}
		nextPos := pos + w
		r1, w1 := decodeAt(text, nextPos)
		nextFlag := m.emptyFlags(r, r1)
		if w == 0 {
			nextFlag = 0
		}
		m.step(clist, nlist, pos, nextPos, r, nextFlag)
		if w == 0 {
			break
		}
		pos, r, w, flag = nextPos, r1, w1, nextFlag
		clist, nlist = nlist, clist
		nlist.dense = nlist.dense[:0]
	}
	return m.matchCap, m.matched, nil
}

// decodeAt returns the rune at byte offset i and its width; -1 and 0 at
// the end of the text.
func decodeAt(text string, i int) (rune, int) {
	if i >= len(text) {
		return -1, 0
	}
	return utf8.DecodeRuneInString(text[i:])
}

// findAll returns every match of re in text as Python's finditer reports
// them, skipping empty matches (Presidio drops them).
func (re *pyRegex) findAll(text string, b *matchBudget) ([][2]int, error) {
	m := re.matcher()
	var out [][2]int
	pos := 0
	for pos <= len(text) {
		caps, ok, err := m.find(text, pos, b)
		if err != nil {
			return nil, err
		}
		if !ok {
			break
		}
		start, end := caps[0], caps[1]
		if end > start {
			out = append(out, [2]int{start, end})
			pos = end
			m.noEmptyAt = -1
			continue
		}
		// Empty match: search again from here, but not for another
		// empty match at this position.
		if m.noEmptyAt == end {
			_, size := decodeAt(text, end)
			if size == 0 {
				break
			}
			pos = end + size
			m.noEmptyAt = -1
			continue
		}
		pos, m.noEmptyAt = end, end
	}
	return out, nil
}

// search reports whether re matches anywhere in text (Python's search).
// It reuses one matcher across calls: a pyRegex belongs to one request,
// whose texts are analysed one after the other.
func (re *pyRegex) search(text string, b *matchBudget) (bool, error) {
	if re.m == nil {
		re.m = re.matcher()
	}
	re.m.noEmptyAt = -1
	_, ok, err := re.m.find(text, 0, b)
	return ok, err
}
