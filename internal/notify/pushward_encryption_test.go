package notify

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
)

func TestPushWardEncryptedPayloadMatchesUpstreamKeyDerivation(t *testing.T) {
	const key = "000102030405060708090A0B0C0D0E0F101112131415161718191A1B1C1D1E1F"
	parsed, err := ParseURL("pushward://hlk_test?key=" + key + "&subtitle=Subtitle&url=https%3A%2F%2Fexample.com&ack=yes")
	if err != nil {
		t.Fatal(err)
	}
	target, err := NewPushWardTarget(parsed)
	if err != nil {
		t.Fatal(err)
	}
	spec, err := target.BuildRequest("Application message", "Notice", NotifyInfo)
	if err != nil {
		t.Fatal(err)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(spec.Body), &payload); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"title", "body", "subtitle", "url"} {
		if _, exists := payload[field]; exists {
			t.Fatalf("unencrypted %s", field)
		}
	}
	sealed, _ := payload["encrypted"].(string)
	prefix, encoded, ok := strings.Cut(sealed, "pw1.767c0806.")
	if !ok || prefix != "" || encoded == "" {
		t.Fatal("incorrect PushWard envelope header")
	}
	ciphertext, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatal(err)
	}
	// This key comes from upstream's known-answer interoperability test.
	wireKey, err := hex.DecodeString("39651bee6a4696d8a5f21e130dab8ed8e17160b55fa6a3eef3524ea6b3adc83e")
	if err != nil {
		t.Fatal(err)
	}
	block, err := aes.NewCipher(wireKey)
	if err != nil {
		t.Fatal(err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	nonceSize := aead.NonceSize()
	if len(ciphertext) < nonceSize {
		t.Fatal("missing PushWard nonce")
	}
	plaintext, err := aead.Open(nil, ciphertext[:nonceSize], ciphertext[nonceSize:], []byte("pw1.767c0806"))
	if err != nil {
		t.Fatal(err)
	}
	want := []byte(`{"title":"Notice","subtitle":"Subtitle","body":"Application message","url":"https://example.com"}`)
	if !bytes.Equal(bytes.TrimRight(plaintext, " "), want) || len(plaintext)%64 != 0 {
		t.Fatal("PushWard plaintext or padding mismatch")
	}
	second, err := target.BuildRequest("Application message", "Notice", NotifyInfo)
	if err != nil || second.Body == spec.Body {
		t.Fatal("expected a fresh nonce")
	}
}
