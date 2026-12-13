package content

import (
	"context"
	"strings"
	"testing"

	"github.com/anonde-io/anonde/analyzer/recognizers"
)

// tsvHeader is the first line tesseract writes in TSV mode.
const tsvHeader = "level\tpage_num\tblock_num\tpar_num\tline_num\tword_num\tleft\ttop\twidth\theight\tconf\ttext"

func tsv(rows ...string) []byte {
	return []byte(tsvHeader + "\n" + strings.Join(rows, "\n") + "\n")
}

func TestParseTesseractTSV_WordStartingWithQuote(t *testing.T) {
	// OCR read a table amount with a stray leading quote. encoding/csv
	// opened a quoted field there and read every following row, up to the
	// next quote, as part of that one word.
	out := tsv(
		"1\t1\t0\t0\t0\t0\t0\t0\t1654\t2339\t-1\t",
		"4\t1\t3\t1\t1\t0\t100\t200\t400\t20\t-1\t",
		"5\t1\t3\t1\t1\t1\t100\t200\t90\t20\t48.705715\t\"3.729,88",
		"5\t1\t3\t1\t2\t1\t100\t240\t90\t20\t96.189606\t-161,00",
		"5\t1\t9\t1\t1\t1\t100\t2200\t120\t18\t95.5\tErika",
		"5\t1\t9\t1\t1\t2\t230\t2200\t140\t18\t95.1\tMustermann",
		"5\t1\t9\t1\t1\t3\t400\t2200\t60\t18\t93.0\t\"zitiert\"",
		"5\t1\t9\t1\t1\t4\t470\t2200\t60\t18\t92.0\tEnde",
	)
	got := parseTesseractTSV(out)

	want := []OCRWord{
		{Text: "\"3.729,88", Left: 100, Top: 200, Width: 90, Heigh: 20, Conf: 48.705715, Block: 3, Par: 1, Line: 1},
		{Text: "-161,00", Left: 100, Top: 240, Width: 90, Heigh: 20, Conf: 96.189606, Block: 3, Par: 1, Line: 2},
		{Text: "Erika", Left: 100, Top: 2200, Width: 120, Heigh: 18, Conf: 95.5, Block: 9, Par: 1, Line: 1},
		{Text: "Mustermann", Left: 230, Top: 2200, Width: 140, Heigh: 18, Conf: 95.1, Block: 9, Par: 1, Line: 1},
		{Text: "\"zitiert\"", Left: 400, Top: 2200, Width: 60, Heigh: 18, Conf: 93.0, Block: 9, Par: 1, Line: 1},
		{Text: "Ende", Left: 470, Top: 2200, Width: 60, Heigh: 18, Conf: 92.0, Block: 9, Par: 1, Line: 1},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d words, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("word %d: got %+v, want %+v", i, got[i], want[i])
		}
		if strings.ContainsAny(got[i].Text, "\t\n") {
			t.Errorf("word %d text %q contains a tab or newline: rows were merged", i, got[i].Text)
		}
	}
}

func TestParseTesseractTSV_SkipsNonWordRows(t *testing.T) {
	out := tsv(
		"1\t1\t0\t0\t0\t0\t0\t0\t1654\t2339\t-1\t",
		"2\t1\t1\t0\t0\t0\t10\t10\t500\t40\t-1\t",
		"3\t1\t1\t1\t0\t0\t10\t10\t500\t40\t-1\t",
		"4\t1\t1\t1\t1\t0\t10\t10\t500\t40\t-1\t",
		"5\t1\t1\t1\t1\t1\t10\t10\t50\t40\t95.0\t ",
		"5\t1\t1\t1\t1\t2\t70\t10\t50\t40\t95.0\t",
		"5\t1\t1\t1\t1\t3\t130\t10\t50\t40",
		"5\t1\t1\t1\t1\t4\t190\t10\t50\t40\t91.0\tWort",
	)
	got := parseTesseractTSV(out)
	if len(got) != 1 || got[0].Text != "Wort" || got[0].Left != 190 {
		t.Fatalf("got %+v, want only the word \"Wort\" at left 190", got)
	}
}

func TestParseTesseractTSV_CRLFAndEmpty(t *testing.T) {
	out := []byte(tsvHeader + "\r\n5\t1\t1\t1\t1\t1\t10\t10\t50\t40\t95.0\tWort\r\n")
	got := parseTesseractTSV(out)
	if len(got) != 1 || got[0].Text != "Wort" {
		t.Fatalf("CRLF input: got %+v, want one word \"Wort\"", got)
	}
	for _, in := range [][]byte{nil, []byte(""), []byte(tsvHeader + "\n")} {
		if got := parseTesseractTSV(in); len(got) != 0 {
			t.Errorf("input %q: got %+v, want no words", in, got)
		}
	}
}

// word places an OCR word of height 20 at (left, top) on the given
// tesseract block / line, with a width of 10 px per character.
func word(text string, block, line, left, top int) OCRWord {
	return OCRWord{Text: text, Left: left, Top: top, Width: 10 * len([]rune(text)), Heigh: 20, Block: block, Par: 1, Line: line}
}

func TestOCRWordSeparator(t *testing.T) {
	cases := []struct {
		name      string
		prev, cur OCRWord
		want      byte
	}{
		{"word gap on one line", word("Erika", 1, 1, 100, 10), word("Mustermann", 1, 1, 158, 10), ' '},
		{"gap of exactly 1.5 heights", word("Erika", 1, 1, 100, 10), word("Mustermann", 1, 1, 180, 10), ' '},
		{"column gap on one line", word("Gesamtkosten", 1, 1, 100, 10), word("Kosten", 1, 1, 260, 10), '\n'},
		{"next line", word("Umlagefähige", 1, 1, 100, 10), word("Kosten", 1, 2, 100, 40), '\n'},
		{"next block", word("Hamburg", 1, 1, 100, 10), word("Einheit:", 2, 1, 100, 40), '\n'},
		{"next paragraph", word("Ende.", 1, 1, 100, 10), word("Neu", 1, 1, 100, 40), '\n'},
		{"label colon across a column gap", word("Kontoinhaber:", 1, 1, 100, 10), word("Erika", 1, 1, 600, 10), ' '},
		{"label colon at end of line", word("Kontoinhaber:", 1, 1, 100, 10), word("Erika", 1, 2, 100, 40), '\n'},
		{"zero height", OCRWord{Text: "a", Left: 0, Width: 1}, OCRWord{Text: "b", Left: 500, Width: 1}, ' '},
	}
	cases[5].cur.Par = 2
	for _, c := range cases {
		if got := ocrWordSeparator(c.prev, c.cur); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

// ocrPages lays out a small rent statement the way tesseract reports it:
// an address block, a table header whose cells share one OCR line, and a
// form label with its value at the far right.
func ocrPages() []PageRaster {
	return []PageRaster{
		{Words: []OCRWord{
			word("Herr", 1, 1, 100, 10), word("Erika", 1, 1, 148, 10), word("Mustermann", 1, 1, 206, 10),
			word("Beispielweg", 1, 2, 100, 40), word("12", 1, 2, 218, 40),
			word("12345", 1, 3, 100, 70), word("Hamburg", 1, 3, 158, 70), word("Einheit:", 1, 3, 900, 70), word("7", 1, 3, 988, 70),
			word("Abrechnungsposten", 2, 1, 100, 200), word("Gesamtkosten", 2, 1, 400, 200), word("Kosten", 2, 1, 600, 200),
			word("Gesamt", 2, 1, 720, 200), word("Anteilig", 2, 1, 840, 200),
			word("Umlagefähige", 2, 2, 100, 230), word("Kosten", 2, 2, 228, 230),
		}},
		{Words: []OCRWord{
			word("Kontoinhaber:", 1, 1, 100, 10), word("Erika", 1, 1, 600, 10), word("Mustermann", 1, 1, 658, 10),
		}},
	}
}

func TestOCRText(t *testing.T) {
	pages := ocrPages()
	text, spans := ocrText(pages)

	want := "Herr Erika Mustermann\nBeispielweg 12\n12345 Hamburg\nEinheit: 7\n" +
		"Abrechnungsposten\nGesamtkosten\nKosten\nGesamt\nAnteilig\nUmlagefähige Kosten" +
		"\fKontoinhaber: Erika Mustermann"
	if text != want {
		t.Fatalf("text:\n got %q\nwant %q", text, want)
	}
	if n := len(pages[0].Words) + len(pages[1].Words); len(spans) != n {
		t.Fatalf("got %d spans, want one per word (%d)", len(spans), n)
	}
	for _, s := range spans {
		if got := text[s.StartChar:s.EndChar]; got != s.Word.Text {
			t.Errorf("span [%d,%d) reads %q, want the word %q", s.StartChar, s.EndChar, got, s.Word.Text)
		}
	}
}

// The German recognizers bound their matches at line breaks. With every
// OCR word joined by a space, the table header above came back as one
// PERSON and the postal code took "Einheit" as part of the city. A label
// of two capitalised words on one line ("Umlagefähige Kosten") can still
// be read as a name; that is not a layout problem.
func TestOCRText_GermanRecognizersStopAtLayoutBreaks(t *testing.T) {
	ctx := context.Background()
	text, _ := ocrText(ocrPages())

	persons, err := recognizers.NewDEAnomalyRecognizer().Analyze(ctx, text, nil, "de")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range persons {
		for _, label := range []string{"Abrechnungsposten", "Gesamtkosten", "Gesamt", "Anteilig"} {
			if strings.Contains(text[f.Start:f.End], label) {
				t.Errorf("PERSON %q contains the table header cell %q", text[f.Start:f.End], label)
			}
		}
	}
	// The name after the salutation and the one after the form label
	// must both still be covered.
	const name = "Erika Mustermann"
	for from := 0; ; {
		i := strings.Index(text[from:], name)
		if i < 0 {
			break
		}
		start, end := from+i, from+i+len(name)
		covered := false
		for _, f := range persons {
			if f.Start <= start && f.End >= end {
				covered = true
			}
		}
		if !covered {
			t.Errorf("%q at offset %d is not covered by a PERSON finding", name, start)
		}
		from = end
	}

	codes, err := recognizers.NewDEPostalCodeRecognizer().Analyze(ctx, text, nil, "de")
	if err != nil {
		t.Fatal(err)
	}
	if len(codes) != 1 || text[codes[0].Start:codes[0].End] != "12345 Hamburg" {
		var got []string
		for _, f := range codes {
			got = append(got, text[f.Start:f.End])
		}
		t.Errorf("POSTAL_CODE spans %q, want exactly \"12345 Hamburg\"", got)
	}
}
