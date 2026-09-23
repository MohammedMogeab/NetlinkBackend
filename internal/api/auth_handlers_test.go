package api

import (
	"testing"
)

// The server must accept what people actually type, not only what the app
// promises to send. API.md section 1.2 says the client normalises first, but
// a server that trusts the client to do that will eventually meet one that
// does not.
func TestNormalizePhone(t *testing.T) {
	good := map[string]string{
		// Already correct.
		"+967771234567": "+967771234567",

		// A bare Yemeni mobile number, as somebody would say it aloud.
		"771234567": "+967771234567",

		// With the trunk zero, as it is written on a shop sign.
		"0771234567": "+967771234567",

		// International prefix dialled as 00.
		"00967771234567": "+967771234567",

		// However it was spaced or punctuated.
		"+967 77 123 4567": "+967771234567",
		"+967-77-123-4567": "+967771234567",
		"(+967) 771234567": "+967771234567",
		"  771234567  ":    "+967771234567",

		// A diaspora customer in Saudi Arabia.
		"+966501234567": "+966501234567",
	}

	for in, want := range good {
		got, ok := normalizePhone(in)
		if !ok {
			t.Errorf("normalizePhone(%q) was rejected", in)
			continue
		}
		if got != want {
			t.Errorf("normalizePhone(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNormalizePhoneRejects(t *testing.T) {
	bad := []string{
		"",
		"abc",
		"12345",             // too short
		"+9677712345678901", // too long
		"+0771234567",       // country codes do not start with zero
		"1234567890123456789",
	}

	for _, in := range bad {
		if got, ok := normalizePhone(in); ok {
			t.Errorf("normalizePhone(%q) = %q, want rejected", in, got)
		}
	}
}

// A Yemeni mobile number is nine digits starting with 7. An eight- or
// ten-digit number is a typo, and guessing a country code for it would
// send an SMS to the wrong person — and bill us for it.
func TestBareNumbersMustLookYemeni(t *testing.T) {
	for _, in := range []string{
		"12345678",   // eight digits, not a mobile
		"1234567890", // ten digits
		"871234567",  // nine digits but does not start with 7
	} {
		if got, ok := normalizePhone(in); ok {
			t.Errorf("normalizePhone(%q) = %q; a bare number that is not a "+
				"Yemeni mobile must not be guessed at", in, got)
		}
	}
}

func TestStatusCodesMatchTheContract(t *testing.T) {
	// The app branches on the code and status together, so a wrong pairing
	// sends the customer down the wrong path. API.md section 1.4.
	want := map[Code]int{
		ValidationFailed:       422,
		Unauthorized:           401,
		TokenExpired:           401,
		Forbidden:              403,
		NotFound:               404,
		Conflict:               409,
		RateLimited:            429,
		InvalidCredentials:     401,
		PhoneAlreadyRegistered: 409,
		OTPInvalid:             401,
		OTPExpired:             410,
		OTPThrottled:           429,
		ChallengeNotFound:      404,
		AccountSuspended:       403,
		PaymentDeclined:        402,
		InsufficientBalance:    402,
		CardExpired:            409,
		UpgradeRequired:        426,
	}

	for code, status := range want {
		if got := Status(code); got != status {
			t.Errorf("%s is %d, want %d", code, got, status)
		}
	}
}

// An unknown code must be a 500, not a 200. Defaulting to success would
// turn a programming mistake into a response the app treats as fine.
func TestUnknownCodeIsAServerError(t *testing.T) {
	if got := Status(Code("NOT_A_REAL_CODE")); got != 500 {
		t.Errorf("an unknown code gave %d, want 500", got)
	}
}
