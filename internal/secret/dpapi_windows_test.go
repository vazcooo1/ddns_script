//go:build windows

package secret

import (
	"bytes"
	"testing"
)

func TestProtectUnprotectRoundtrip(t *testing.T) {
	plaintext := []byte("cf-api-token-example-1234567890")
	ct, err := Protect(plaintext)
	if err != nil {
		t.Fatalf("Protect: %v", err)
	}
	if bytes.Equal(ct, plaintext) {
		t.Fatal("ciphertext equals plaintext — not encrypted")
	}
	pt, err := Unprotect(ct)
	if err != nil {
		t.Fatalf("Unprotect: %v", err)
	}
	if !bytes.Equal(pt, plaintext) {
		t.Errorf("roundtrip mismatch: got %q want %q", pt, plaintext)
	}
}

func TestProtectBase64Roundtrip(t *testing.T) {
	token := "cf_token_12345_abcdef"
	b64, err := ProtectBase64(token)
	if err != nil {
		t.Fatalf("ProtectBase64: %v", err)
	}
	if b64 == "" {
		t.Fatal("empty base64 output")
	}
	got, err := UnprotectBase64(b64)
	if err != nil {
		t.Fatalf("UnprotectBase64: %v", err)
	}
	if got != token {
		t.Errorf("roundtrip mismatch: got %q want %q", got, token)
	}
}

func TestUnprotectGarbage(t *testing.T) {
	if _, err := Unprotect([]byte("not-a-real-ciphertext")); err == nil {
		t.Error("expected error decrypting garbage")
	}
}
