package notify

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
)

const pushwardEnvelopeLimit = 3072

type pushwardText struct {
	Title    string `json:"title"`
	Subtitle string `json:"subtitle,omitempty"`
	Body     string `json:"body"`
	URL      string `json:"url,omitempty"`
}

func encryptPushwardText(masterKey []byte, text pushwardText) (string, error) {
	if text.Title == "" || text.Body == "" {
		return "", fmt.Errorf("PushWard encryption requires a title and body")
	}

	var serialized bytes.Buffer
	encoder := json.NewEncoder(&serialized)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(text); err != nil {
		return "", fmt.Errorf("cannot encode PushWard notification: %w", err)
	}
	plaintext := bytes.TrimSuffix(serialized.Bytes(), []byte{'\n'})

	keyID, err := hkdf.Key(sha256.New, masterKey, nil, "pushward/e2e/v1/kid", 4)
	if err != nil {
		return "", err
	}
	key, err := hkdf.Key(sha256.New, masterKey, nil, "pushward/e2e/v1/enc", 32)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}

	prefix := "pw1." + hex.EncodeToString(keyID)
	maxPlaintext := (pushwardEnvelopeLimit-len(prefix)-1)*3/4 - aead.NonceSize() - aead.Overhead()
	if len(plaintext) > maxPlaintext {
		return "", fmt.Errorf("PushWard notification is too long to encrypt")
	}
	padding := (64 - len(plaintext)%64) % 64
	if len(plaintext)+padding <= maxPlaintext {
		plaintext = append(plaintext, bytes.Repeat([]byte{' '}, padding)...)
	}

	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	sealed := aead.Seal(nonce, nonce, plaintext, []byte(prefix))
	return prefix + "." + base64.RawURLEncoding.EncodeToString(sealed), nil
}
