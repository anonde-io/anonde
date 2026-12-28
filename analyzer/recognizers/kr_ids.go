package recognizers

import (
	"sort"
	"strings"

	"github.com/anonde-io/anonde/analyzer"
)

// Korean has no space between a noun and its particle ("여권번호는"), and the
// context gate's word-boundary check only looks at ASCII, so a Hangul keyword
// matches inside a longer Hangul word.

// NewKRBRNRecognizer detects Korean Business Registration Numbers (KR_BRN),
// printed AAA-BB-CCCCD.
//
// Source: NTS (국세청) 사업자등록번호 체계. NTS does not publish the check-digit
// rule, so the common one only picks the score (0.55 vs 0.45); the block
// ranges are hard filters.
func NewKRBRNRecognizer() analyzer.EntityRecognizer {
	r := &intlbTieredRecognizer{
		name:      "KRBRNRecognizer",
		entity:    "KR_BRN",
		languages: []string{"*"},
		context: []string{
			"사업자등록번호", "사업자번호", "사업자 등록번호", "사업자",
			"brn", "business registration number", "business registration no",
			"business number", "korean brn",
		},
	}
	r.tiers = []intlbTierSpec{
		intlbTier(r, [][2]any{{`\b\d{3}[ \-]?\d{2}[ \-]?\d{5}\b`, 0.45}}, intlbDigits, func(s string) (bool, float64) {
			if !intlbKRBRNBlocks(s) {
				return false, 0
			}
			if intlbKRBRNCheck(s) {
				return true, 0.55
			}
			return true, 0
		}, true),
	}
	return intlbGuarded{r}
}

// intlbKRBRNBlocks applies the NTS block ranges: office 101-999, type 01-99, serial 0001-9999.
func intlbKRBRNBlocks(s string) bool {
	if len(s) != 10 || !digitsOnly(s) {
		return false
	}
	return s[:3] >= "101" && s[3:5] != "00" && s[5:9] != "0000"
}

// intlbKRBRNCheck is the unofficial check digit used by Korean business software (score signal only).
// Weights 1,3,7,1,3,7,1,3,5; the ninth product adds its tens digit too.
func intlbKRBRNCheck(s string) bool {
	if len(s) != 10 || !digitsOnly(s) {
		return false
	}
	weights := [9]int{1, 3, 7, 1, 3, 7, 1, 3, 5}
	sum := 0
	for i := 0; i < 8; i++ {
		sum += int(s[i]-'0') * weights[i]
	}
	last := int(s[8]-'0') * weights[8]
	sum += last + last/10
	return (10-sum%10)%10 == int(s[9]-'0')
}

// NewKRFRNRecognizer detects Korean Foreigner Registration Numbers (KR_FRN):
// YYMMDD-GNNNNNN with G in 5-8.
//
// Layout: SSA POMS RS 01742.315; G values: Wikipedia "Resident registration
// number". No FRN check digit is documented, so format-only.
func NewKRFRNRecognizer() analyzer.EntityRecognizer {
	r := &intlbTieredRecognizer{
		name:      "KRFRNRecognizer",
		entity:    "KR_FRN",
		languages: []string{"*"},
		context: []string{
			"외국인등록번호", "외국인번호", "외국인 등록번호", "외국인등록증",
			"frn", "foreigner registration number", "foreign registration number",
			"alien registration number", "alien registration card",
			"residence card number", "korean frn",
		},
	}
	r.tiers = []intlbTierSpec{
		intlbTier(r, [][2]any{
			{`\b\d{2}(?:0[1-9]|1[0-2])(?:0[1-9]|[12]\d|3[01])[ \-]?[5-8]\d{6}\b`, 0.55},
		}, intlbDigits, func(s string) (bool, float64) {
			return intlbKRFRNShape(s), 0
		}, true),
	}
	return intlbGuarded{r}
}

// intlbKRFRNShape checks a 13-digit FRN: a real YYMMDD date and G in 5-8.
func intlbKRFRNShape(s string) bool {
	if len(s) != 13 || !digitsOnly(s) {
		return false
	}
	if s[6] < '5' || s[6] > '8' {
		return false
	}
	return intlbValidDate(intlbAtoi2(s, 0), intlbAtoi2(s, 2), intlbAtoi2(s, 4))
}

// intlbKRDriverLicenseRegionNames are the Hangul region names printed on
// licences before numeric codes replaced them in 2014. 경기북부 and 광주 come
// from Microsoft's list; an extra name is harmless because the recognizer is
// context-gated.
var intlbKRDriverLicenseRegionNames = []string{
	"경기북부", "강원", "경기", "경남", "경북", "광주", "대구", "대전", "부산",
	"서울", "울산", "인천", "전남", "전북", "제주", "충남", "충북",
}

// NewKRDriverLicenseRecognizer detects Korean driver's licence numbers
// (KR_DRIVER_LICENSE): RR-YY-NNNNNN-NN, or the older form after a Hangul
// region name.
//
// Sources: KoROAD notice via MOFA (2014-04-24); Microsoft Purview allows
// region codes 11-26 and 28. The check value is unpublished, so format-only.
func NewKRDriverLicenseRecognizer() analyzer.EntityRecognizer {
	// Longest first, so "경기북부" is tried before "경기".
	names := append([]string(nil), intlbKRDriverLicenseRegionNames...)
	sort.SliceStable(names, func(i, j int) bool { return len(names[i]) > len(names[j]) })
	r := &intlbTieredRecognizer{
		name:      "KRDriverLicenseRecognizer",
		entity:    "KR_DRIVER_LICENSE",
		languages: []string{"*"},
		context: []string{
			"운전면허", "운전면허번호", "면허번호", "운전면허증",
			"driver's license", "driver license", "drivers license",
			"driver's licence", "driving licence", "driving license",
			"korean driver license", "korean driver's license",
		},
	}
	r.tiers = []intlbTierSpec{
		intlbTier(r, [][2]any{
			// Numeric region code: 11-26 or 28.
			{`\b(?:1[1-9]|2[0-6]|28)[ \-]?\d{2}[ \-]?\d{6}[ \-]?\d{2}\b`, 0.4},
			// Hangul region name, then the ten remaining digits.
			{`(?:` + strings.Join(names, "|") + `) ?\d{2}[ \-]?\d{6}[ \-]?\d{2}\b`, 0.4},
		}, nil, nil, true),
	}
	return intlbGuarded{r}
}

// NewKRPassportRecognizer detects Korean passport numbers (KR_PASSPORT).
//
// Sources: MOFA notice 여권번호 체계 변경 (from 2021-12-21 the number is
// M123A4567, previously M12345678); Microsoft Purview for type letters.
// Format-only. The older form scores 0.4 so US_PASSPORT still wins on the
// shared [A-Z]\d{8} surface.
func NewKRPassportRecognizer() analyzer.EntityRecognizer {
	r := &intlbTieredRecognizer{
		name:      "KRPassportRecognizer",
		entity:    "KR_PASSPORT",
		languages: []string{"*"},
		context: []string{
			"여권", "여권번호", "대한민국 여권",
			"passport", "passport number", "passport no",
			"korean passport",
		},
	}
	r.tiers = []intlbTierSpec{
		intlbTier(r, [][2]any{
			{`\b[MSRODmsrod]\d{3}[A-Za-z]\d{4}\b`, 0.5},
			{`\b[MSRODmsrod]\d{8}\b`, 0.4},
		}, nil, nil, true),
	}
	return intlbGuarded{r}
}
