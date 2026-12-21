package recognizers

import (
	"sort"
	"strings"

	"github.com/anonde-io/anonde/analyzer"
)

// South Korean identifiers beyond the Resident Registration Number (which
// ships in kr_rrn.go). Context words cover Korean and English; Korean has no
// spaces between a noun and its particle ("여권번호는"), and the context gate's
// word-boundary check only looks at ASCII letters and digits, so a Hangul
// keyword matches inside a longer Hangul word.

// NewKRBRNRecognizer detects Korean Business Registration Numbers
// (사업자등록번호, KR_BRN): ten digits printed AAA-BB-CCCCD.
//
// Source: National Tax Service (국세청), "사업자등록번호 체계"
// (nts.go.kr, nttSn=1386): AAA is the tax-office code, assigned 101-999; BB
// is a business-type code, 01-99 (01-79 taxable individuals, 80-89
// corporations and special bodies, 90-99 tax-exempt individuals; 00 is never
// assigned); CCCC is a serial 0001-9999; D is a check digit "to verify the
// number by computer". NTS does NOT publish the check-digit algorithm.
//
// Because the check rule is unpublished, this recognizer is context-gated
// (plan §1.9) and the widely used rule (intlbKRBRNCheck) is only a score
// signal, never a filter: 0.55 (0.9 boosted) when it passes, 0.45 (0.8
// boosted) when it does not. The NTS block ranges are hard filters.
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
	r.tiers = []*validatedRecognizer{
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

// intlbKRBRNBlocks applies the NTS block ranges to a normalized ten-digit
// BRN: tax-office code 101-999, business-type code 01-99, serial 0001-9999.
func intlbKRBRNBlocks(s string) bool {
	if len(s) != 10 || !digitsOnly(s) {
		return false
	}
	return s[:3] >= "101" && s[3:5] != "00" && s[5:9] != "0000"
}

// intlbKRBRNCheck is the check-digit rule Korean business software uses
// (NTS does not publish one, so it is a score signal only). Weights
// 1,3,7,1,3,7,1,3,5 over the first nine digits; the ninth product d9*5 also
// contributes its tens digit; the tenth digit equals (10 - sum mod 10) mod 10.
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

// NewKRFRNRecognizer detects Korean Foreigner Registration Numbers
// (외국인등록번호, KR_FRN): thirteen digits YYMMDD-GNNNNNN, where G is 5-8
// (5/6 foreign male/female born 1900-1999, 7/8 born 2000 onwards).
//
// Sources: the registration number layout as described by the US Social
// Security Administration POMS RS 01742.315 ("For foreign nationals, digits
// eight through thirteen identify the year of registration and the
// Registration Office") and Wikipedia "Resident registration number" for the
// G values. No Ministry of Justice text defining an FRN check digit was
// reachable, and resident numbers issued since October 2020 end in random
// digits, so no checksum is applied (validateKRRRN's formula is the RRN's;
// the folklore FRN variant differs and is unconfirmed).
//
// Format-only (a real YYMMDD date and G in 5-8), context-gated; score 0.55
// (0.9 boosted). On a bare 13-digit run that beats the Romanian CNP shape
// recognizer's unvalidated 0.85 "ID" and stays below the 1.0 of a
// checksum-proven KR_RRN / ZA_ID_NUMBER / CREDIT_CARD finding.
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
	r.tiers = []*validatedRecognizer{
		intlbTier(r, [][2]any{
			{`\b\d{2}(?:0[1-9]|1[0-2])(?:0[1-9]|[12]\d|3[01])[ \-]?[5-8]\d{6}\b`, 0.55},
		}, intlbDigits, func(s string) (bool, float64) {
			return intlbKRFRNShape(s), 0
		}, true),
	}
	return intlbGuarded{r}
}

// intlbKRFRNShape checks a normalized 13-digit FRN: a real YYMMDD date and a
// G digit of 5-8.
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
// Korean driver's licences before the two-digit numeric region codes
// replaced them in 2014 (서울 11, 부산 12, 경기 13, 강원 14, 충북 15, 충남 16,
// 전북 17, 전남 18, 경북 19, 경남 20, 제주 21, 대구 22, 인천 23, 대전 25,
// 울산 26; 광주 shares 18). 경기북부 (code 28) and 광주 are included on
// Microsoft's code list / older usage without an official name mapping; a
// wrong extra name costs nothing because the recognizer is context-gated.
var intlbKRDriverLicenseRegionNames = []string{
	"경기북부", "강원", "경기", "경남", "경북", "광주", "대구", "대전", "부산",
	"서울", "울산", "인천", "전남", "전북", "제주", "충남", "충북",
}

// NewKRDriverLicenseRecognizer detects Korean driver's licence numbers
// (운전면허번호, KR_DRIVER_LICENSE): twelve digits printed RR-YY-NNNNNN-NN
// (region code, issue year, serial, check value), or the older ten-digit form
// after the Hangul region name ("서울 05-123456-78").
//
// Sources: Korea Road Traffic Authority (도로교통공단, KoROAD) notice relayed by
// the Ministry of Foreign Affairs (overseas.mofa.go.kr, 2014-04-24): the
// region on the licence changed from a Hangul name to a number on 1 June
// 2014, with the code table above. Microsoft Purview "South Korea driver's
// license number" allows codes 11-26 and 28 and states no checksum.
//
// The last two digits are a check value with no published algorithm, so this
// is format-only (region code in the regex) and context-gated; score 0.4
// (0.75 boosted), below PH_TIN (0.8) and PH_UMID (0.85) on a shared bare
// twelve-digit run.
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
	r.tiers = []*validatedRecognizer{
		intlbTier(r, [][2]any{
			// Numeric region code: 11-26 or 28.
			{`\b(?:1[1-9]|2[0-6]|28)[ \-]?\d{2}[ \-]?\d{6}[ \-]?\d{2}\b`, 0.4},
			// Hangul region name, then the ten remaining digits.
			{`(?:` + strings.Join(names, "|") + `) ?\d{2}[ \-]?\d{6}[ \-]?\d{2}\b`, 0.4},
		}, nil, nil, true),
	}
	return intlbGuarded{r}
}

// NewKRPassportRecognizer detects Korean passport numbers (여권번호,
// KR_PASSPORT).
//
// Sources: next-generation passports issued from 21 December 2021 changed
// the number from "M12345678" to "M123A4567" (one letter added), per the
// Ministry of Foreign Affairs (외교부) notice "여권번호 체계 변경" and the
// Gangnam-gu passport office table; Microsoft Purview "South Korea passport
// number" gives the leading type letters (M, S, R, O, D) and no checksum.
// Current format: type letter, three digits, one letter, four digits. Older
// format: type letter and eight digits.
//
// Format-only, context-gated. Scores keep the existing US_PASSPORT finding
// (0.5, boosted to 0.85 by "passport") the winner on the shared older surface
// [A-Z]\d{8}: the older form scores 0.4 (0.75 boosted) and the current form,
// which no other recognizer matches, 0.5 (0.85 boosted).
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
	r.tiers = []*validatedRecognizer{
		intlbTier(r, [][2]any{
			{`\b[MSRODmsrod]\d{3}[A-Za-z]\d{4}\b`, 0.5},
			{`\b[MSRODmsrod]\d{8}\b`, 0.4},
		}, nil, nil, true),
	}
	return intlbGuarded{r}
}
