package phone

import (
	"errors"
	"strings"
	"unicode"
)

// MobilePrefixes is the configurable allowlist of Iranian mobile prefixes.
// Each entry is the two-digit prefix of the 10-digit national mobile number
// (the digits after country code +98, e.g. "91" in +989123456789).
// The default allowlist is country code +98 only.
var MobilePrefixes = map[string]bool{
	"90": true, // Rightel
	"91": true, // MCI
	"92": true, // MCI
	"93": true, // Irancell
	"99": true, // Irancell
}

const (
	e164Prefix = "+98"
	country    = "98"
)

var (
	// ErrEmpty is returned when the input is empty or whitespace only.
	ErrEmpty = errors.New("phone: empty input")
	// ErrInvalidPhone is returned when the input is not a valid Iranian mobile
	// number (wrong length, non-mobile prefix, letters, malformed).
	ErrInvalidPhone = errors.New("phone: invalid phone number")
	// ErrUnsupportedCountry is returned when a non-+98 country code is used.
	ErrUnsupportedCountry = errors.New("phone: unsupported country code")
)

// Normalize normalizes an Iranian mobile phone number to E.164 format
// (+989XXXXXXXXXX) and returns a masked display form.
//
// Accepted input forms (Persian/Arabic digits, spaces, dashes, parentheses,
// ZWNJ/RTL marks are stripped):
//
//	09123456789   national with leading 0
//	9123456789    10-digit national
//	989123456789  national significant with 98 prefix
//	+989123456789 E.164
//	00989123456789 international prefix
//
// It returns ErrEmpty for empty input, ErrUnsupportedCountry for non-+98
// country codes, and ErrInvalidPhone for anything else.
//
// Normalize is idempotent on its E.164 output: Normalize(Normalize(x).E164)
// == Normalize(x).
func Normalize(input string) (e164 string, masked string, err error) {
	s := strings.TrimSpace(input)
	if s == "" {
		return "", "", ErrEmpty
	}

	var b strings.Builder
	for i, r := range s {
		switch {
		case r == '+':
			// '+' is only valid as the very first character.
			if i != 0 || b.Len() > 0 {
				return "", "", ErrInvalidPhone
			}
			b.WriteRune(r)
		case isSkippable(r):
			continue
		default:
			d, ok := toASCIIDigit(r)
			if !ok {
				return "", "", ErrInvalidPhone
			}
			b.WriteByte(d)
		}
	}
	cleaned := b.String()

	digits, err := nationalDigits(cleaned)
	if err != nil {
		return "", "", err
	}

	if len(digits) != 10 {
		return "", "", ErrInvalidPhone
	}
	if !MobilePrefixes[digits[:2]] {
		return "", "", ErrInvalidPhone
	}

	e164 = e164Prefix + digits
	masked = e164Prefix + digits[:4] + "******"
	return e164, masked, nil
}

// nationalDigits extracts the 10-digit national mobile number from a cleaned
// input string (digits plus an optional leading '+').
func nationalDigits(cleaned string) (string, error) {
	switch {
	case strings.HasPrefix(cleaned, "+"):
		rest := cleaned[1:]
		if rest == "" || !isAllDigits(rest) {
			return "", ErrInvalidPhone
		}
		if !strings.HasPrefix(rest, country) {
			return "", ErrUnsupportedCountry
		}
		return rest[len(country):], nil

	case strings.HasPrefix(cleaned, "00"):
		rest := cleaned[2:]
		if rest == "" || !isAllDigits(rest) {
			return "", ErrInvalidPhone
		}
		if !strings.HasPrefix(rest, country) {
			return "", ErrUnsupportedCountry
		}
		return rest[len(country):], nil
	}

	if !isAllDigits(cleaned) {
		return "", ErrInvalidPhone
	}

	switch {
	case strings.HasPrefix(cleaned, "09") && len(cleaned) == 11:
		return cleaned[1:], nil // 09XXXXXXXXXX -> 9XXXXXXXXXX
	case strings.HasPrefix(cleaned, "989") && len(cleaned) == 12:
		return cleaned[2:], nil // 989XXXXXXXXXX -> 9XXXXXXXXXX
	case strings.HasPrefix(cleaned, "9") && len(cleaned) == 10:
		return cleaned, nil // 9XXXXXXXXXX
	default:
		return "", ErrInvalidPhone
	}
}

// ValidateIranianMobile reports whether input is a valid Iranian mobile number
// that Normalize would accept.
func ValidateIranianMobile(input string) bool {
	_, _, err := Normalize(input)
	return err == nil
}
func toASCIIDigit(r rune) (byte, bool) {
	switch {
	case r >= '0' && r <= '9':
		return byte(r), true
	case r >= '\u06f0' && r <= '\u06f9': // Persian digits ۰-۹
		return byte('0' + (r - '\u06f0')), true
	case r >= '\u0660' && r <= '\u0669': // Arabic-Indic digits ٠-٩
		return byte('0' + (r - '\u0660')), true
	}
	return 0, false
}

// ToASCIIDigit converts a rune (ASCII, Persian, or Arabic-Indic digit) to its
// ASCII digit byte. Exported for callers outside the package (e.g. OTP code
// normalization).
func ToASCIIDigit(r rune) (byte, bool) {
	return toASCIIDigit(r)
}

func isSkippable(r rune) bool {
	switch r {
	case '-', '(', ')', '\u200c', '\u200e', '\u200f', '\u0640', '\u00a0', '\u200b', '\ufeff':
		return true
	}
	return unicode.IsSpace(r)
}

func isAllDigits(s string) bool {
	for _, r := range s {
		if _, ok := toASCIIDigit(r); !ok {
			return false
		}
	}
	return len(s) > 0
}
