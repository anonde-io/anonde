package content

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"unicode/utf8"
)

// rereadBlock offsets the tesseract block numbers of re-read words, by a
// multiple per region, above any block a page's own OCR uses, so the OCR
// text starts a new line at each.
const rereadBlock = 10000

// rereadUnclearRegions gives OCR a second look at the regions the visual
// heuristic would box because OCR saw text there but could not read it.
// The usual case is a table row printed on a dark shaded bar ("Gesamt
// 1.570,99 1.135,72" read as "eee ETRO]"): tesseract's page-wide
// threshold turns the whole bar black, and the heuristic then hides the
// row as unexplained ink.
//
// Each such region is cut out and thresholded on its own pixels, so text
// separates from the shading, and read again. When the words read with
// confidence account for all of the region's ink (isPrintedTextBox), they
// replace the unclear words there and reach the analyzer like any other
// text, which redacts what in them is PII, and the region's box is
// dropped. A region the second read cannot explain keeps its words, and
// its box.
//
// It returns the page's words and the heuristic's boxes. The boxes are
// chosen once, from the first read, so a second read only ever removes
// one: choosing again could bring in a box the heuristic's per-page cap
// had left out.
func rereadUnclearRegions(ctx context.Context, img image.Image, words []OCRWord, dir, langs string, page int, opts VisualHeuristicOptions) ([]OCRWord, []image.Rectangle, error) {
	var boxes []image.Rectangle
	for k, region := range detectVisualPIIHeuristic(img, words, opts) {
		crop, unclear := region, false
		for _, w := range words {
			wr := wordRect(w)
			if !wr.Overlaps(region) {
				continue
			}
			crop = crop.Union(wr)
			if !isPrintedText(w, opts.TextConfFloor) {
				unclear = true
			}
		}
		if !unclear {
			boxes = append(boxes, region)
			continue
		}
		crop = crop.Inset(-opts.TileSize / 4).Intersect(img.Bounds())

		path := filepath.Join(dir, fmt.Sprintf("reread-%d-%d.png", page, k))
		bin, threshold := binarizeRegion(img, crop)
		if err := writePNG(path, bin); err != nil {
			return nil, nil, err
		}
		got, err := ocrTSV(ctx, path, langs, "6")
		if err != nil {
			return nil, nil, err
		}
		var reread []OCRWord
		for _, w := range got {
			if !isPrintedText(w, opts.TextConfFloor) || !plausibleWordShape(w) {
				continue
			}
			w.Page = page
			w.Left += crop.Min.X
			w.Top += crop.Min.Y
			w.Block += rereadBlock * (k + 1)
			reread = append(reread, w)
		}
		// The words that will be in the text are the page's printed words
		// and the re-read ones they do not already cover; only they may
		// explain the ink of the region and of the unclear words the merge
		// takes out. Ink is what the second read took for ink: on a shaded
		// bar its threshold is below the shading, whose specks would
		// otherwise count as marks.
		fresh := newRereadWords(words, reread, opts.TextConfFloor)
		explaining := fresh
		checked := region
		for _, w := range words {
			if isPrintedText(w, opts.TextConfFloor) {
				explaining = append(explaining, w)
			} else if replacedBy(w, crop) {
				checked = checked.Union(wordRect(w))
			}
		}
		inkOpts := opts
		inkOpts.DarkThreshold = uint8(min(int(opts.DarkThreshold), threshold+1))
		if len(fresh) == 0 || !isPrintedTextBox(img, checked, explaining, inkOpts) {
			boxes = append(boxes, region)
			continue
		}
		words = mergeRereadWords(words, crop, fresh, opts.TextConfFloor)
	}
	return words, boxes, nil
}

// plausibleWordShape reports whether w is no wider than two line heights
// per character. Tesseract reads the edge of a shaded bar or a rule as a
// single wide "m" or "—"; such a word explains nothing and could hide a
// mark behind its box.
func plausibleWordShape(w OCRWord) bool {
	return w.Width <= 2*w.Heigh*utf8.RuneCountInString(w.Text)
}

// newRereadWords returns the words of reread that the page's printed words
// do not already cover: a re-read word mostly inside a word OCR read
// clearly the first time is a second copy of it.
func newRereadWords(words, reread []OCRWord, confFloor float64) []OCRWord {
	var fresh []OCRWord
	for _, r := range reread {
		rr, dup := wordRect(r), false
		for _, w := range words {
			if isPrintedText(w, confFloor) && mostlyInside(rr, wordRect(w)) {
				dup = true
				break
			}
		}
		if !dup {
			fresh = append(fresh, r)
		}
	}
	return fresh
}

// replacedBy reports whether a second read of crop replaces the unclear
// word w: its centre lies in crop.
func replacedBy(w OCRWord, crop image.Rectangle) bool {
	wr := wordRect(w)
	return image.Pt((wr.Min.X+wr.Max.X)/2, (wr.Min.Y+wr.Max.Y)/2).In(crop)
}

// mergeRereadWords replaces the unclear words centred inside crop with
// fresh, at the position of the first one, so reading order holds.
func mergeRereadWords(words []OCRWord, crop image.Rectangle, fresh []OCRWord, confFloor float64) []OCRWord {
	out := make([]OCRWord, 0, len(words)+len(fresh))
	inserted := false
	for _, w := range words {
		if !isPrintedText(w, confFloor) && replacedBy(w, crop) {
			if !inserted {
				out = append(out, fresh...)
				inserted = true
			}
			continue
		}
		out = append(out, w)
	}
	if !inserted {
		out = append(out, fresh...)
	}
	return out
}

// binarizeRegion returns r of img as black text on white, and the luma
// at or below which a pixel became black. The threshold is Otsu's over the
// pixels no lighter than the region's median, which is its background: on
// white paper that splits text from paper, and on a shaded bar it splits
// text from the shading, where a page-wide threshold would make the whole
// bar black.
func binarizeRegion(img image.Image, r image.Rectangle) (*image.Gray, int) {
	luma := make([]uint8, 0, r.Dx()*r.Dy())
	var hist [256]int
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			l := lumaOf(img.At(x, y))
			luma = append(luma, l)
			hist[l]++
		}
	}
	median, seen := 0, 0
	for ; median < 255; median++ {
		seen += hist[median]
		if 2*seen >= len(luma) {
			break
		}
	}
	t := otsuThreshold(hist[:median+1])

	out := image.NewGray(image.Rect(0, 0, r.Dx(), r.Dy()))
	for i, l := range luma {
		c := uint8(255)
		if int(l) <= t {
			c = 0
		}
		out.Pix[(i/r.Dx())*out.Stride+i%r.Dx()] = c
	}
	return out, t
}

// otsuThreshold returns the level that best splits hist into two classes
// (Otsu's method): pixels at or below it are one class.
func otsuThreshold(hist []int) int {
	total, sum := 0, 0
	for level, n := range hist {
		total += n
		sum += level * n
	}
	best, bestVar := len(hist)-1, -1.0
	below, sumBelow := 0, 0
	for level, n := range hist {
		below += n
		sumBelow += level * n
		above := total - below
		if below == 0 || above == 0 {
			continue
		}
		meanBelow := float64(sumBelow) / float64(below)
		meanAbove := float64(sum-sumBelow) / float64(above)
		v := float64(below) * float64(above) * (meanBelow - meanAbove) * (meanBelow - meanAbove)
		if v > bestVar {
			best, bestVar = level, v
		}
	}
	return best
}

func lumaOf(c color.Color) uint8 {
	r, g, b, _ := c.RGBA()
	return uint8(0.299*float64(r>>8) + 0.587*float64(g>>8) + 0.114*float64(b>>8))
}

func wordRect(w OCRWord) image.Rectangle {
	return image.Rect(w.Left, w.Top, w.Left+w.Width, w.Top+w.Heigh)
}

// mostlyInside reports whether more than half of a lies inside b.
func mostlyInside(a, b image.Rectangle) bool {
	in := a.Intersect(b)
	return a.Dx()*a.Dy() > 0 && 2*in.Dx()*in.Dy() > a.Dx()*a.Dy()
}

func writePNG(path string, img image.Image) error {
	f, err := os.Create(path)
	if err != nil {
		return fmt.Errorf("reread: %w", err)
	}
	if err := png.Encode(f, img); err != nil {
		f.Close()
		return fmt.Errorf("reread: encode %s: %w", path, err)
	}
	return f.Close()
}
