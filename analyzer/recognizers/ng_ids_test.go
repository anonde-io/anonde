package recognizers

import "testing"

// Synthetic Nigerian identifiers (helpers in za_ids_test.go).

func TestIntlbNGNINRecognizer(t *testing.T) {
	r := NewNGNINRecognizer()
	f := intlbWant(t, r, "NIN: 12345678901", "NG_NIN", "12345678901")
	intlbScore(t, f, 0.5)
	// NIMC NINs are random: no check digit is applied, so any eleven
	// digits next to a NIN word are kept.
	intlbWant(t, r, "National Identification Number 05123456789", "NG_NIN", "05123456789")
	intlbWant(t, r, "NIMC slip: 99999999990", "NG_NIN", "99999999990")
	intlbNone(t, r, "ref 12345678901")       // no context
	intlbNone(t, r, "NIN 1234567890")        // ten digits
	intlbNone(t, r, "NIN 123456789012")      // twelve digits
	intlbNone(t, r, "NIN +234 803 123 4567") // phone
}

func TestIntlbNGVehicleRegistrationRecognizer(t *testing.T) {
	r := NewNGVehicleRegistrationRecognizer()
	f := intlbWant(t, r, "plate number KTU-482AB", "NG_VEHICLE_REGISTRATION", "KTU-482AB")
	intlbScore(t, f, 0.45)
	intlbWant(t, r, "number plate KTU 482AB", "NG_VEHICLE_REGISTRATION", "KTU 482AB")
	intlbWant(t, r, "vehicle registration AB 123 CDE", "NG_VEHICLE_REGISTRATION", "AB 123 CDE")
	intlbWant(t, r, "FRSC plate AB123-CDE", "NG_VEHICLE_REGISTRATION", "AB123-CDE")
	intlbNone(t, r, "flight KTU-482AB")        // no context
	intlbNone(t, r, "vehicle KTU-482AB")       // "vehicle" alone is not a gate word
	intlbNone(t, r, "plate number ktu-482ab")  // lower case
	intlbNone(t, r, "plate number KTU-4821B")  // digit in the suffix
	intlbNone(t, r, "plate number KTUV-482AB") // four-letter prefix
}
