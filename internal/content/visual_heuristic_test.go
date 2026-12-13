package content

import (
	"image"
	"image/color"
	"image/draw"
	"reflect"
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

// A visual-detector box is dropped only when all of its ink is printed text
// or table rules; any other ink, faint boxes and empty boxes keep it.
func TestIsPrintedTextBox(t *testing.T) {
	box := image.Rect(100, 100, 300, 200)
	printed := []OCRWord{
		{Text: "62,55", Left: 110, Top: 110, Width: 80, Heigh: 30, Conf: 96},
		{Text: "EUR", Left: 200, Top: 110, Width: 60, Heigh: 30, Conf: 96},
	}
	page := func(marks ...func(*image.Gray)) *image.Gray {
		img := image.NewGray(image.Rect(0, 0, 400, 300))
		draw.Draw(img, img.Bounds(), &image.Uniform{C: color.White}, image.Point{}, draw.Src)
		for _, m := range marks {
			m(img)
		}
		return img
	}
	fill := func(r image.Rectangle, c uint8) func(*image.Gray) {
		return func(img *image.Gray) {
			draw.Draw(img, r, &image.Uniform{C: color.Gray{Y: c}}, image.Point{}, draw.Src)
		}
	}
	glyphs := func(img *image.Gray) { // ink inside both printed words
		fill(image.Rect(115, 115, 185, 135), 0)(img)
		fill(image.Rect(205, 115, 255, 135), 0)(img)
	}
	// A table rule across the box, skewed one pixel every 40.
	skewedRule := func(img *image.Gray) {
		for x := 100; x < 300; x++ {
			y := 160 + (x-100)/40
			fill(image.Rect(x, y, x+1, y+2), 0)(img)
		}
	}
	// The same rule broken by the scan into pieces 8 to 10 pixels apart.
	brokenRule := func(img *image.Gray) {
		for _, seg := range [][2]int{{100, 109}, {117, 162}, {172, 230}, {240, 300}} {
			fill(image.Rect(seg[0], 185, seg[1], 188), 0)(img)
		}
	}
	// A flat signature across the box: one stroke swinging 16 pixels up
	// and down every 6 pixels.
	flatSignature := func(img *image.Gray) {
		for x := 110; x < 290; x++ {
			y := 160 + (x/6%2)*16
			fill(image.Rect(x, y, x+2, y+3), 0)(img)
			if x%6 == 0 {
				fill(image.Rect(x, 160, x+2, 179), 0)(img)
			}
		}
	}
	// A scribble no OCR word covers: short strokes up and down.
	initial := func(img *image.Gray) {
		for x := 120; x < 170; x++ {
			y := 165 + (x%10)*2
			fill(image.Rect(x, y, x+2, y+3), 0)(img)
		}
	}

	cases := []struct {
		name  string
		img   *image.Gray
		words []OCRWord
		want  bool
	}{
		{"printed words and a rule", page(glyphs, skewedRule), printed, true},
		{"printed words and a broken rule", page(glyphs, brokenRule), printed, true},
		{"printed words and an initial", page(glyphs, skewedRule, initial), printed, false},
		{"printed words and a flat signature", page(glyphs, flatSignature), printed, false},
		{"ink no word covers", page(glyphs), nil, false},
		{"words read with low confidence", page(glyphs), []OCRWord{
			{Text: "Mxk", Left: 110, Top: 110, Width: 150, Heigh: 30, Conf: 20},
		}, false},
		{"faint ink only", page(fill(image.Rect(120, 120, 280, 180), 200)), nil, false},
		{"empty box", page(), printed, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isPrintedTextBox(tc.img, box, tc.words, defaultVisualOpts()); got != tc.want {
				t.Errorf("isPrintedTextBox = %v, want %v", got, tc.want)
			}
		})
	}
}

// With more candidate blobs than MaxBoxes and equal areas, the cap keeps
// the first ones in scan order, on every run.
func TestDetectVisualPIIHeuristic_CapIsDeterministic(t *testing.T) {
	img := image.NewGray(image.Rect(0, 0, 960, 960))
	draw.Draw(img, img.Bounds(), &image.Uniform{C: color.White}, image.Point{}, draw.Src)
	var want []image.Rectangle
	for i := 0; i < 9; i++ {
		blob := image.Rect(48+(i%3)*288, 48+(i/3)*288, 48+(i%3)*288+72, 48+(i/3)*288+24)
		draw.Draw(img, blob, &image.Uniform{C: color.Black}, image.Point{}, draw.Src)
		if i < defaultVisualOpts().MaxBoxes {
			want = append(want, blob)
		}
	}
	for run := 0; run < 20; run++ {
		if got := detectVisualPIIHeuristic(img, nil, defaultVisualOpts()); !reflect.DeepEqual(got, want) {
			t.Fatalf("run %d: got %v, want %v", run, got, want)
		}
	}
}
