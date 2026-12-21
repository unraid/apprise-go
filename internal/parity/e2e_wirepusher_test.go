//go:build e2e

package parity

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"net/url"
	"testing"

	"github.com/unraid/apprise-go/internal/notify"
)

var wirePusherWireEncoding = base64.NewEncoding("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-.").WithPadding('_')

// Recover the fixture plaintext using the password from the test URL. The
// parity comparison still checks the complete form after verifying the IV,
// alphabet, encryption and padding of each side's real request.
func decodeWirePusherFixtureRequests(t *testing.T, requests []notify.RequestSpec, password string) {
	t.Helper()
	key := sha1.Sum([]byte(password))
	block, err := aes.NewCipher(key[:aes.BlockSize])
	if err != nil {
		t.Fatal(err)
	}
	for index := range requests {
		form, err := url.ParseQuery(requests[index].Body)
		if err != nil {
			t.Fatalf("invalid WirePusher form: %v", err)
		}
		iv, err := hex.DecodeString(form.Get("iv"))
		if err != nil || len(iv) != aes.BlockSize {
			t.Fatal("invalid WirePusher IV")
		}
		for _, name := range []string{"title", "message"} {
			sealed, err := wirePusherWireEncoding.DecodeString(form.Get(name))
			if err != nil || len(sealed) == 0 || len(sealed)%aes.BlockSize != 0 {
				t.Fatalf("invalid WirePusher ciphertext for %s", name)
			}
			cipher.NewCBCDecrypter(block, iv).CryptBlocks(sealed, sealed)
			padding := int(sealed[len(sealed)-1])
			if padding < 1 || padding > aes.BlockSize || !bytes.HasSuffix(sealed, bytes.Repeat([]byte{byte(padding)}, padding)) {
				t.Fatalf("invalid WirePusher padding for %s", name)
			}
			form.Set(name, string(sealed[:len(sealed)-padding]))
		}
		form.Del("iv")
		requests[index].Body = form.Encode()
	}
}
