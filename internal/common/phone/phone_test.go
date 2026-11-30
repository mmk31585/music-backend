package phone

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	wantE164   = "+989123456789"
	wantMask   = "+989123******"
	wantMask99 = "+989912******"
	wantMask93 = "+989301******"
	wantMask90 = "+989012******"
	wantMask92 = "+989211******"
)

type normalizeCase struct {
	name     string
	input    string
	wantE164 string
	wantMask string
	wantErr  error
}

func TestNormalize(t *testing.T) {
	cases := []normalizeCase{
		// Valid: national form with leading 0.
		{name: "national leading zero", input: "09123456789", wantE164: wantE164, wantMask: wantMask},
		// Valid: 10-digit national.
		{name: "ten digit national", input: "9123456789", wantE164: wantE164, wantMask: wantMask},
		// Valid: full E.164.
		{name: "e164", input: "+989123456789", wantE164: wantE164, wantMask: wantMask},
		// Valid: international prefix 00.
		{name: "double zero prefix", input: "00989123456789", wantE164: wantE164, wantMask: wantMask},
		// Valid: national significant with 98 prefix.
		{name: "98 prefix national significant", input: "989123456789", wantE164: wantE164, wantMask: wantMask},
		// Valid: Persian digits.
		{name: "persian digits", input: "\u06f0\u06f9\u06f1\u06f2\u06f3\u06f4\u06f5\u06f6\u06f7\u06f8\u06f9", wantE164: wantE164, wantMask: wantMask},
		// Valid: Arabic-Indic digits.
		{name: "arabic digits", input: "\u0660\u0669\u0661\u0662\u0663\u0664\u0665\u0666\u0667\u0668\u0669", wantE164: wantE164, wantMask: wantMask},
		// Valid: spaces.
		{name: "spaces", input: "0912 345 6789", wantE164: wantE164, wantMask: wantMask},
		// Valid: parentheses and dashes.
		{name: "parens and dashes", input: "(0912)345-6789", wantE164: wantE164, wantMask: wantMask},
		// Valid: E.164 with internal spaces.
		{name: "e164 with spaces", input: "+98 912 345 67 89", wantE164: wantE164, wantMask: wantMask},
		// Valid: ZWNJ.
		{name: "zwnj", input: "0912\u200c3456789", wantE164: wantE164, wantMask: wantMask},
		// Valid: LRM.
		{name: "lrm", input: "0912\u200e3456789", wantE164: wantE164, wantMask: wantMask},
		// Valid: ZWNJ in 10-digit form.
		{name: "zwnj ten digit", input: "91\u200c23456789", wantE164: wantE164, wantMask: wantMask},
		// Valid: prefix 99.
		{name: "prefix 99", input: "09912345678", wantE164: "+989912345678", wantMask: wantMask99},
		// Valid: prefix 93.
		{name: "prefix 93", input: "09301234567", wantE164: "+989301234567", wantMask: wantMask93},
		// Valid: prefix 90.
		{name: "prefix 90", input: "09012345678", wantE164: "+989012345678", wantMask: wantMask90},
		// Valid: prefix 92.
		{name: "prefix 92", input: "09211234567", wantE164: "+989211234567", wantMask: wantMask92},
		// Valid: 98 prefix with spaces.
		{name: "98 prefix spaced", input: "98 9123456789", wantE164: wantE164, wantMask: wantMask},
		// Valid: 00 with spaces.
		{name: "double zero spaced", input: "0098 912 3456 789", wantE164: wantE164, wantMask: wantMask},
		// Valid: Persian digits with spaces.
		{name: "persian spaced", input: "\u06f0\u06f9\u06f1\u06f2 \u06f3\u06f4\u06f5\u06f6 \u06f7\u06f8\u06f9", wantE164: wantE164, wantMask: wantMask},

		// Invalid: empty.
		{name: "empty", input: "", wantErr: ErrEmpty},
		// Invalid: whitespace only.
		{name: "whitespace only", input: "   \t  ", wantErr: ErrEmpty},
		// Invalid: letters mixed in.
		{name: "letters", input: "0912abc4567", wantErr: ErrInvalidPhone},
		// Invalid: too short (10 digits starting with 0).
		{name: "too short leading zero", input: "0912345678", wantErr: ErrInvalidPhone},
		// Invalid: 11 digits starting with 9.
		{name: "eleven digits leading nine", input: "91234567890", wantErr: ErrInvalidPhone},
		// Invalid: landline (Tehran area code 021).
		{name: "landline", input: "02122334455", wantErr: ErrInvalidPhone},
		// Invalid: landline 10 digits.
		{name: "landline ten digits", input: "0212233445", wantErr: ErrInvalidPhone},
		// Invalid: non-98 country code (+1).
		{name: "us country code", input: "+14155552671", wantErr: ErrUnsupportedCountry},
		// Invalid: non-98 country code via 00.
		{name: "us country code double zero", input: "0014155552671", wantErr: ErrUnsupportedCountry},
		// Invalid: Iranian landline in international form (prefix 21 not mobile).
		{name: "tehran landline international", input: "+982122334455", wantErr: ErrInvalidPhone},
		// Invalid: prefix 95 not in allowlist.
		{name: "prefix 95", input: "09512345678", wantErr: ErrInvalidPhone},
		// Invalid: prefix 95 in international form.
		{name: "prefix 95 international", input: "+989512345678", wantErr: ErrInvalidPhone},
		// Invalid: country code only.
		{name: "country code only", input: "+98", wantErr: ErrInvalidPhone},
		// Invalid: pure letters.
		{name: "pure letters", input: "abc", wantErr: ErrInvalidPhone},
		// Invalid: too long (13 digits).
		{name: "too long", input: "0912-345-678-901", wantErr: ErrInvalidPhone},
		// Invalid: nine national digits after +98.
		{name: "nine national digits", input: "+98912345678", wantErr: ErrInvalidPhone},
		// Invalid: 11 digits starting 989.
		{name: "eleven digits 989", input: "98912345678", wantErr: ErrInvalidPhone},
		// Invalid: starts with 1.
		{name: "starts with one", input: "1234567890", wantErr: ErrInvalidPhone},
		// Invalid: trailing letters.
		{name: "trailing letters", input: "+989123456789extra", wantErr: ErrInvalidPhone},
		// Invalid: trailing text.
		{name: "trailing text", input: "0912 345 6789 ext", wantErr: ErrInvalidPhone},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e164, masked, err := Normalize(tc.input)
			if tc.wantErr != nil {
				require.ErrorIs(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantE164, e164)
			assert.Equal(t, tc.wantMask, masked)

			// Idempotence: re-normalizing the E.164 output yields the same result.
			e164Again, maskedAgain, errAgain := Normalize(e164)
			require.NoError(t, errAgain)
			assert.Equal(t, tc.wantE164, e164Again)
			assert.Equal(t, tc.wantMask, maskedAgain)
		})
	}
}

func TestNormalize_Idempotence(t *testing.T) {
	inputs := []string{
		"09123456789", "9123456789", "+989123456789", "00989123456789",
		"989123456789", "\u06f0\u06f9\u06f1\u06f2\u06f3\u06f4\u06f5\u06f6\u06f7\u06f8\u06f9",
		"\u0660\u0669\u0661\u0662\u0663\u0664\u0665\u0666\u0667\u0668\u0669",
		"0912 345 6789", "(0912)345-6789", "+98 912 345 67 89",
		"0912\u200c3456789", "09912345678", "09301234567", "09012345678",
		"09211234567",
	}
	for _, in := range inputs {
		e164, masked, err := Normalize(in)
		require.NoError(t, err)
		e164Again, maskedAgain, errAgain := Normalize(e164)
		require.NoError(t, errAgain)
		assert.Equal(t, e164, e164Again, "e164 not idempotent for %q", in)
		assert.Equal(t, masked, maskedAgain, "masked not idempotent for %q", in)
	}
}

func TestValidateIranianMobile(t *testing.T) {
	valid := []string{"09123456789", "9123456789", "+989123456789", "00989123456789", "989123456789"}
	for _, in := range valid {
		assert.True(t, ValidateIranianMobile(in), "expected valid: %q", in)
	}
	invalid := []string{"", "abc", "02122334455", "+14155552671", "0912345678", "+98"}
	for _, in := range invalid {
		assert.False(t, ValidateIranianMobile(in), "expected invalid: %q", in)
	}
}

func FuzzNormalize(f *testing.F) {
	seeds := []string{
		"09123456789", "9123456789", "+989123456789", "00989123456789", "989123456789",
		"\u06f0\u06f9\u06f1\u06f2\u06f3\u06f4\u06f5\u06f6\u06f7\u06f8\u06f9",
		"0912 345 6789", "(0912)345-6789", "+98 912 345 67 89",
		"0912\u200c3456789", "09912345678", "09301234567", "09012345678", "09211234567",
		"", "   ", "abc", "02122334455", "+14155552671", "0912345678", "+98",
		"+989123456789extra", "0912-345-678-901",
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, input string) {
		e164, masked, err := Normalize(input)
		if err != nil {
			assert.True(t,
				errors.Is(err, ErrEmpty) ||
					errors.Is(err, ErrInvalidPhone) ||
					errors.Is(err, ErrUnsupportedCountry),
				"unexpected error for %q: %v", input, err)
			return
		}
		assert.True(t, strings.HasPrefix(e164, "+98"))
		assert.Len(t, e164, 13)
		assert.True(t, strings.HasPrefix(masked, "+98"))
		// Idempotence on the E.164 output.
		e164Again, maskedAgain, errAgain := Normalize(e164)
		require.NoError(t, errAgain)
		assert.Equal(t, e164, e164Again)
		assert.Equal(t, masked, maskedAgain)
	})
}
