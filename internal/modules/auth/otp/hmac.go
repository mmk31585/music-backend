package otp

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
)

// ComputeCodeHMAC returns the HMAC-SHA256 of code||phone||requestID||purpose
// keyed by the OTP pepper. The result is hex-encoded for storage in code_hmac.
// The plaintext code is never included in the returned value and must never be
// logged or persisted.
func ComputeCodeHMAC(code, phone, requestID, purpose, pepper string) string {
	mac := hmac.New(sha256.New, []byte(pepper))
	mac.Write([]byte(code))
	mac.Write([]byte(phone))
	mac.Write([]byte(requestID))
	mac.Write([]byte(purpose))
	return hex.EncodeToString(mac.Sum(nil))
}

// CompareCodeHMAC compares a computed HMAC against the stored one in
// constant time. Both inputs are hex-encoded SHA-256 MACs (fixed length).
func CompareCodeHMAC(computed, stored string) bool {
	return hmac.Equal([]byte(computed), []byte(stored))
}
