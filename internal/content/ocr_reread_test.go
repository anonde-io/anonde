package content

import (
	"image"
	"image/color"
	"image/draw"
	"reflect"
	"testing"
)

func fillGray(img *image.Gray, r image.Rectangle, y uint8) {
	draw.Draw(img, r, &image.Uniform{C: color.Gray{Y: y}}, image.Point{}, draw.Src)
}

// On a shaded bar the threshold falls between text and shading, so the
// text stays black and the bar turns white; on plain paper it splits text
// from paper.
func TestBinarizeRegion(t *testing.T) {
	img := image.NewGray(image.Rect(0, 0, 200, 100))
	fillGray(img, img.Bounds(), 250)
	fillGray(img, image.Rect(0, 20, 200, 80), 145) // shaded bar
	fillGray(img, image.Rect(20, 40, 60, 60), 50)  // text on the bar
	fillGray(img, image.Rect(120, 5, 150, 15), 50) // text on paper

	bar, tBar := binarizeRegion(img, image.Rect(0, 20, 200, 80))
	if tBar < 50 || tBar >= 145 {
		t.Errorf("bar threshold %d, want between text (50) and shading (145)", tBar)
	}
	if got := bar.GrayAt(30, 30).Y; got != 0 {
		t.Errorf("text on the bar: got %d, want black", got)
	}
	if got := bar.GrayAt(100, 10).Y; got != 255 {
		t.Errorf("shading: got %d, want white", got)
	}

	paper, _ := binarizeRegion(img, image.Rect(100, 0, 200, 20))
	if got := paper.GrayAt(30, 10).Y; got != 0 {
		t.Errorf("text on paper: got %d, want black", got)
	}
	if got := paper.GrayAt(5, 2).Y; got != 255 {
		t.Errorf("paper: got %d, want white", got)
	}
}

func TestPlausibleWordShape(t *testing.T) {
	cases := []struct {
		w    OCRWord
		want bool
	}{
		{OCRWord{Text: "Gesamt", Width: 90, Heigh: 35}, true},
		{OCRWord{Text: "1.570,99", Width: 95, Heigh: 22}, true},
		{OCRWord{Text: "m", Width: 136, Heigh: 28}, false}, // the edge of a bar
	}
	for _, tc := range cases {
		if got := plausibleWordShape(tc.w); got != tc.want {
			t.Errorf("plausibleWordShape(%q %dx%d) = %v, want %v", tc.w.Text, tc.w.Width, tc.w.Heigh, got, tc.want)
		}
	}
}

func TestNewRereadWords(t *testing.T) {
	page := []OCRWord{
		{Text: "Kosten", Left: 100, Top: 10, Width: 60, Heigh: 20, Conf: 95},
		{Text: "-", Left: 400, Top: 12, Width: 10, Heigh: 20, Conf: 89},
		{Text: "eee", Left: 0, Top: 50, Width: 500, Heigh: 30, Conf: 8},
	}
	reread := []OCRWord{
		{Text: "Kosten", Left: 101, Top: 11, Width: 59, Heigh: 19, Conf: 96},            // copy of a clear word
		{Text: "Terminabsprache-", Left: 240, Top: 10, Width: 175, Heigh: 24, Conf: 90}, // holds the clear "-"
		{Text: "Gesamt", Left: 10, Top: 55, Width: 80, Heigh: 22, Conf: 96},             // under the unclear "eee"
	}
	var got []string
	for _, w := range newRereadWords(page, reread, 55) {
		got = append(got, w.Text)
	}
	if want := []string{"Terminabsprache-", "Gesamt"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

// Unclear words inside the crop give way to the re-read words, in their
// place in reading order; clear words and words outside the crop stay.
func TestMergeRereadWords(t *testing.T) {
	words := []OCRWord{
		{Text: "Summe", Left: 10, Top: 10, Width: 60, Heigh: 20, Conf: 95},
		{Text: "eee", Left: 10, Top: 50, Width: 300, Heigh: 30, Conf: 8},
		{Text: "ETRO]", Left: 320, Top: 50, Width: 200, Heigh: 30, Conf: 0},
		{Text: "Seite", Left: 10, Top: 300, Width: 60, Heigh: 20, Conf: 20},
	}
	fresh := []OCRWord{
		{Text: "Gesamt", Left: 12, Top: 55, Width: 80, Heigh: 22, Conf: 96},
		{Text: "30,92", Left: 450, Top: 56, Width: 60, Heigh: 22, Conf: 97},
	}
	var got []string
	for _, w := range mergeRereadWords(words, image.Rect(0, 40, 540, 90), fresh, 55) {
		got = append(got, w.Text)
	}
	if want := []string{"Summe", "Gesamt", "30,92", "Seite"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}
