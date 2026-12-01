package credentials

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestCipherAuthenticatesAndRandomizes(t *testing.T) {
	c, err := New(base64.StdEncoding.EncodeToString([]byte(strings.Repeat("a", 32))), "")
	if err != nil {
		t.Fatal(err)
	}
	first, _ := c.Seal("provider-secret", "google_maps_api_key")
	second, _ := c.Seal("provider-secret", "google_maps_api_key")
	if first == second || strings.Contains(first, "provider-secret") {
		t.Fatal("ciphertext reused a nonce or exposed plaintext")
	}
	got, err := c.Open(first, "google_maps_api_key")
	if err != nil || got != "provider-secret" {
		t.Fatal("round trip failed")
	}
	wrong, _ := New(base64.StdEncoding.EncodeToString([]byte(strings.Repeat("b", 32))), "")
	if _, err = wrong.Open(first, "google_maps_api_key"); err == nil {
		t.Fatal("wrong key accepted")
	}
	if _, err = c.Open(first, "another_credential"); err == nil {
		t.Fatal("wrong purpose accepted")
	}
	raw, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(first, prefix))
	raw[len(raw)-1] ^= 1
	for _, value := range []string{"provider-secret", "v2:" + first, "v1:!", "v1:", prefix + base64.StdEncoding.EncodeToString(raw)} {
		if _, err = c.Open(value, "google_maps_api_key"); err == nil {
			t.Fatal("invalid ciphertext accepted")
		}
	}
}

func TestCipherRequiresStrongKey(t *testing.T) {
	for _, key := range []string{"", "not-base64", base64.StdEncoding.EncodeToString(make([]byte, 16))} {
		if _, err := New(key, ""); err == nil {
			t.Fatal("invalid key accepted")
		}
	}
	var c *Cipher
	if _, err := c.Seal("secret", "google_maps_api_key"); err == nil {
		t.Fatal("plaintext fallback")
	}
	if _, err := c.Open("secret", "google_maps_api_key"); err == nil {
		t.Fatal("plaintext read fallback")
	}
}

func TestCipherOpensWithPreviousKeyDuringRotation(t *testing.T) {
	oldKey := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("a", 32)))
	newKey := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("b", 32)))
	old, err := New(oldKey, "")
	if err != nil {
		t.Fatal(err)
	}
	stored, _ := old.Seal("provider-secret", "google_maps_api_key")

	rotated, err := New(newKey, oldKey)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := rotated.Open(stored, "google_maps_api_key"); err != nil || got != "provider-secret" {
		t.Fatalf("previous key did not open the stored credential: %v", err)
	}
	if _, err = rotated.Open(stored, "another_credential"); err == nil {
		t.Fatal("previous key ignored the purpose")
	}
	resaved, _ := rotated.Seal("provider-secret", "google_maps_api_key")
	if _, err = old.Open(resaved, "google_maps_api_key"); err == nil {
		t.Fatal("new credential was sealed with the previous key")
	}
	primaryOnly, _ := New(newKey, "")
	if got, err := primaryOnly.Open(resaved, "google_maps_api_key"); err != nil || got != "provider-secret" {
		t.Fatalf("re-saved credential needs the previous key: %v", err)
	}
	if _, err = New(newKey, "not-base64"); err == nil || !strings.HasPrefix(err.Error(), "previous credential encryption key") {
		t.Fatalf("invalid previous key: %v", err)
	}
}
