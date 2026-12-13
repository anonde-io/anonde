package content

import (
	"image"
	"image/color"
	"image/draw"
	"testing"
)

func TestIsPrintedText(t *testing.T) {
	cases := []struct {
		text string
		conf float64
		want bool
	}{
		{"Hausmeister", 96, true},
		{"Hausmeister", 30, false},
		{"1.667,56", 0, true},
		{"-1.667,56", 10, true},
		{"\"3.729,88", 41.8, true},
		{"(1,035.72)", 12, true},
		{"€1.035,72", 20, true},
		{"370,99", 25.1, true},
		{"72,1800", 20, false},
		{"7731.20488", 20, false},
		{"1.667", 20, false},
		{"Unterschrift", 20, false},
		{"~~", 5, false},
	}
	for _, c := range cases {
		w := OCRWord{Text: c.text, Conf: c.conf}
		if got := isPrintedText(w, 55); got != c.want {
			t.Errorf("isPrintedText(%q, conf %.1f) = %v, want %v", c.text, c.conf, got, c.want)
		}
	}
}

// A dense block of ink under a low-confidence OCR word is boxed as a
// possible signature or stamp, unless the word reads as an amount.
func TestDetectVisualPIIHeuristic_LowConfidenceAmount(t *testing.T) {
	img := image.NewGray(image.Rect(0, 0, 480, 480))
	draw.Draw(img, img.Bounds(), &image.Uniform{C: color.White}, image.Point{}, draw.Src)
	ink := image.Rect(96, 96, 192, 144)
	draw.Draw(img, ink, &image.Uniform{C: color.Black}, image.Point{}, draw.Src)

	word := func(text string) []OCRWord {
		return []OCRWord{{Text: text, Left: ink.Min.X, Top: ink.Min.Y, Width: ink.Dx(), Heigh: ink.Dy(), Conf: 12}}
	}
	if boxes := detectVisualPIIHeuristic(img, word("1.667,56"), defaultVisualOpts()); len(boxes) != 0 {
		t.Errorf("amount read with low confidence: got boxes %v, want none", boxes)
	}
	if boxes := detectVisualPIIHeuristic(img, word("Mxk"), defaultVisualOpts()); len(boxes) == 0 {
		t.Error("unreadable ink read with low confidence: got no box, want one")
	}
}
