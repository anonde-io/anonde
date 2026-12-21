package presidiocompat

import (
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestOffsets_RoundTripMultibyte(t *testing.T) {
	// 2-byte (ü, ẞ is 3), 3-byte CJK, 4-byte emoji with a 4-byte skin-tone
	// modifier (two code points), and İ, whose lower-case form is longer.
	text := "Müller STRAẞE 王小明 👍🏽 İstanbul end"
	for _, sub := range []string{"Müller", "STRAẞE", "王小明", "👍🏽", "İstanbul", "end"} {
		bs := strings.Index(text, sub)
		be := bs + len(sub)
		rs := utf8.RuneCountInString(text[:bs])
		re := rs + utf8.RuneCountInString(sub)
		if got := byteSpansToRunes(text, [][2]int{{bs, be}}); got[0] != [2]int{rs, re} {
			t.Errorf("%s: bytes [%d,%d) -> runes %v, want [%d,%d)", sub, bs, be, got[0], rs, re)
		}
		if got := runeToByteOffsets(text, []int{rs, re}); !reflect.DeepEqual(got, []int{bs, be}) {
			t.Errorf("%s: runes [%d,%d) -> bytes %v, want [%d,%d)", sub, rs, re, got, bs, be)
		}
	}
}

func TestOffsets_ManyUnsortedAtOnce(t *testing.T) {
	text := "a王b👍c"
	// Byte offsets of every boundary: a=0 王=1 b=4 👍=5 c=9 end=10.
	spans := [][2]int{{5, 9}, {0, 1}, {1, 4}, {9, 10}, {0, 10}}
	want := [][2]int{{3, 4}, {0, 1}, {1, 2}, {4, 5}, {0, 5}}
	if got := byteSpansToRunes(text, spans); !reflect.DeepEqual(got, want) {
		t.Errorf("byteSpansToRunes = %v, want %v", got, want)
	}
	if got := runeToByteOffsets(text, []int{4, 0, 2, 5, 3, 1}); !reflect.DeepEqual(got, []int{9, 0, 4, 10, 5, 1}) {
		t.Errorf("runeToByteOffsets = %v", got)
	}
}

func TestOffsets_InsideCharacterWidens(t *testing.T) {
	text := "x王y"
	// [2,3) lies inside 王 (bytes 1..4): start floors, end ceils.
	if got := byteSpansToRunes(text, [][2]int{{2, 3}}); got[0] != [2]int{1, 2} {
		t.Errorf("inside 王: %v, want [1,2)", got[0])
	}
	// Out of range clamps, as Python slicing does.
	if got := runeToByteOffsets(text, []int{99, -1}); !reflect.DeepEqual(got, []int{len(text), 0}) {
		t.Errorf("clamping: %v", got)
	}
}
