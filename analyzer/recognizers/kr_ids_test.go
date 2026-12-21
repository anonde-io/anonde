package recognizers

import (
	"strings"
	"testing"
)

// Synthetic Korean identifiers (helpers in za_ids_test.go).

func TestIntlbKRBRN(t *testing.T) {
	// 123456789?: 1*1+2*3+3*7+4*1+5*3+6*7+7*1+8*3 = 120, 9*5 = 45 adds 45+4,
	// total 169, check (10-9)%10 = 1.
	if !intlbKRBRNCheck("1234567891") || intlbKRBRNCheck("1234567890") {
		t.Fatal("intlbKRBRNCheck: 1234567891 must pass and 1234567890 fail")
	}
	if !intlbKRBRNCheck("2208123455") {
		t.Fatal("intlbKRBRNCheck(2208123455) = false")
	}
	for s, want := range map[string]bool{
		"1234567891": true,
		"1014567890": true,  // lowest tax-office code
		"1004567891": false, // tax-office code below 101
		"1230067891": false, // business-type code 00
		"1234500001": false, // serial 0000
		"123456789":  false,
		"123456789X": false,
	} {
		if got := intlbKRBRNBlocks(s); got != want {
			t.Errorf("intlbKRBRNBlocks(%q) = %v, want %v", s, got, want)
		}
	}
}

func TestIntlbKRBRNRecognizer(t *testing.T) {
	r := NewKRBRNRecognizer()
	f := intlbWant(t, r, "사업자등록번호: 123-45-67891", "KR_BRN", "123-45-67891")
	intlbScore(t, f, 0.55) // common check rule passes
	f = intlbWant(t, r, "BRN 123-45-67890 on file", "KR_BRN", "123-45-67890")
	intlbScore(t, f, 0.45) // check rule fails: kept, the rule is unpublished
	intlbWant(t, r, "Business registration number 1234567891", "KR_BRN", "1234567891")
	intlbWant(t, r, "Müller 사업자번호는 220 81 23455", "KR_BRN", "220 81 23455")
	intlbNone(t, r, "Order 123-45-67891 shipped") // no context
	intlbNone(t, r, "사업자등록번호 100-45-67891")       // tax-office code < 101
	intlbNone(t, r, "사업자등록번호 123-00-67891")       // business-type code 00
	intlbNone(t, r, "BRN 123-45-6789")            // US SSN-like 3-2-4
	intlbNone(t, r, "BRN +82 2 1234 5678")        // phone
	intlbNone(t, r, "BRN DE89370400440532013000") // IBAN
}

func TestIntlbKRFRNRecognizer(t *testing.T) {
	r := NewKRFRNRecognizer()
	f := intlbWant(t, r, "외국인등록번호 900101-5123467", "KR_FRN", "900101-5123467")
	intlbScore(t, f, 0.55)
	intlbWant(t, r, "Foreigner registration number: 0503207654321", "KR_FRN", "0503207654321")
	intlbWant(t, r, "FRN 771231 8765432", "KR_FRN", "771231 8765432")
	intlbNone(t, r, "ref 900101-5123467")      // no context
	intlbNone(t, r, "외국인등록번호 900101-1234567")  // G=1 is a resident (KR_RRN)
	intlbNone(t, r, "외국인등록번호 900101-9123456")  // G=9
	intlbNone(t, r, "외국인등록번호 901301-5123456")  // month 13
	intlbNone(t, r, "외국인등록번호 010229-7123456")  // Feb 29 2001
	intlbNone(t, r, "외국인등록번호 900101-51234678") // 14 digits
	if !intlbKRFRNShape("0002297123456") {
		t.Fatal("Feb 29 2000 with G=7 should be a valid FRN shape")
	}
}

func TestIntlbKRDriverLicenseRecognizer(t *testing.T) {
	r := NewKRDriverLicenseRecognizer()
	f := intlbWant(t, r, "운전면허번호 11-20-123456-01", "KR_DRIVER_LICENSE", "11-20-123456-01")
	intlbScore(t, f, 0.4)
	intlbWant(t, r, "driver's license 28 19 654321 99", "KR_DRIVER_LICENSE", "28 19 654321 99")
	intlbWant(t, r, "운전면허: 서울 05-123456-78", "KR_DRIVER_LICENSE", "서울 05-123456-78")
	intlbWant(t, r, "운전면허 경기북부 10-654321-12", "KR_DRIVER_LICENSE", "경기북부 10-654321-12")
	intlbNone(t, r, "ref 11-20-123456-01")    // no context
	intlbNone(t, r, "운전면허번호 27-20-123456-01") // region code 27 unused
	intlbNone(t, r, "운전면허번호 10-20-123456-01") // region code 10 unused
	intlbNone(t, r, "운전면허번호 11-20-12345-01")  // serial too short
	intlbNone(t, r, "운전면허 도쿄 05-123456-78")   // not a Korean region
}

func TestIntlbKRPassportRecognizer(t *testing.T) {
	r := NewKRPassportRecognizer()
	f := intlbWant(t, r, "Korean passport M482K9031", "KR_PASSPORT", "M482K9031")
	intlbScore(t, f, 0.5)
	f = intlbWant(t, r, "여권번호 M48290317", "KR_PASSPORT", "M48290317")
	intlbScore(t, f, 0.4)
	intlbWant(t, r, "여권번호는 d123a4567 입니다", "KR_PASSPORT", "d123a4567")
	intlbNone(t, r, "ref M482K9031")       // no context
	intlbNone(t, r, "passport X48290317")  // type letter not used
	intlbNone(t, r, "passport M4829031")   // too short
	intlbNone(t, r, "passport M482K90311") // too long
}

// TestIntlbKRContextWindow: the context gate counts characters, not bytes,
// so a Korean label a short sentence away still gates (Hangul is three bytes
// a character; a 48-byte window would see only 16 of them). The reach stays
// bounded: a label more than 48 characters away does not gate.
func TestIntlbKRContextWindow(t *testing.T) {
	intlbWant(t, NewKRFRNRecognizer(), "외국인등록번호는 다음과 같습니다: 900101-5123467", "KR_FRN", "900101-5123467")
	intlbWant(t, NewKRBRNRecognizer(), "사업자등록번호는 아래와 같이 기재되어 있습니다: 123-45-67891", "KR_BRN", "123-45-67891")
	intlbNone(t, NewKRFRNRecognizer(), "외국인등록번호 "+strings.Repeat("가", 49)+" 900101-5123467")
	intlbNone(t, NewNGNINRecognizer(), "NIN "+strings.Repeat("x", 49)+" 12345678901")
	intlbWant(t, NewNGNINRecognizer(), "NIN "+strings.Repeat("x", 40)+" 12345678901", "NG_NIN", "12345678901")
}
