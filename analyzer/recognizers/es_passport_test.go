package recognizers_test

import (
	"testing"

	"github.com/anonde-io/anonde/analyzer/recognizers"
)

func TestESPassportRecognizer(t *testing.T) {
	rec := recognizers.NewESPassportRecognizer()
	intlaTestRun(t, rec, []intlaTestCase{
		{"Spanish", "Pasaporte: XDA123456", "XDA123456"},
		{"English", "passport number XDA123456", "XDA123456"},
		{"French", "Numéro de passeport : XDA123456", "XDA123456"},
		{"German", "Reisepassnummer XDA123456", "XDA123456"},
		{"older eight-character serial", "pasaporte XD123456", "XD123456"},
		{"plural keyword (prefix)", "pasaportes: XDA123456", "XDA123456"},
		{"gated: order reference", "Order ABC123456 shipped", ""},
		{"four letters", "pasaporte XDAB123456", ""},
		{"seven digits", "pasaporte XDA1234567", ""},
		{"e-mail local part", "passport on file, mail XDA123456@example.com", ""},
		{"inside a longer token", "pasaporte ID_XDA123456", ""},
		{"inside a URL", "Upload your passport scan: https://portal.example.com/passport/XDA123456/details?lang=en", "URL https://portal.example.com/passport/XDA123456/details?lang=en"},
		{"inside a www URL", "pasaporte www.example.es/p?n=XDA123456", "URL www.example.es/p?n=XDA123456"},
		{"inside a www URL after a bracket", "Upload your passport scan: (www.example.com/passport/XDA123456)", "URL www.example.com/passport/XDA123456"},
		{"inside a quoted www URL", `{"passport_url":"www.example.com/passport/XDA123456"}`, "URL www.example.com/passport/XDA123456"},
		{"inside a markdown link", "passport [scan](www.x.example.com/XDA123456)", "URL www.x.example.com/XDA123456"},
		{"s3 path is not a URL finding", "Passport scans are stored at s3://hr-bucket/passports/XDA123456.jpg", "XDA123456"},
	})
}
