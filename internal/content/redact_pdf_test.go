package content

import (
	"strings"
	"testing"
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
		{Text: "\"3.729,88", Left: 100, Top: 200, Width: 90, Heigh: 20, Conf: 48.705715},
		{Text: "-161,00", Left: 100, Top: 240, Width: 90, Heigh: 20, Conf: 96.189606},
		{Text: "Erika", Left: 100, Top: 2200, Width: 120, Heigh: 18, Conf: 95.5},
		{Text: "Mustermann", Left: 230, Top: 2200, Width: 140, Heigh: 18, Conf: 95.1},
		{Text: "\"zitiert\"", Left: 400, Top: 2200, Width: 60, Heigh: 18, Conf: 93.0},
		{Text: "Ende", Left: 470, Top: 2200, Width: 60, Heigh: 18, Conf: 92.0},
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
