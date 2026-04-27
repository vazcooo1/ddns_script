//go:build windows

package secret

import (
	"encoding/base64"
	"fmt"
)

// ProtectBase64 encrypts plaintext and returns base64-encoded ciphertext
// suitable for embedding in a YAML config file.
func ProtectBase64(plaintext string) (string, error) {
	ct, err := Protect([]byte(plaintext))
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(ct), nil
}

// UnprotectBase64 decodes base64 and DPAPI-decrypts.
func UnprotectBase64(b64ct string) (string, error) {
	ct, err := base64.StdEncoding.DecodeString(b64ct)
	if err != nil {
		return "", fmt.Errorf("base64 decode: %w", err)
	}
	pt, err := Unprotect(ct)
	if err != nil {
		return "", err
	}
	return string(pt), nil
}
