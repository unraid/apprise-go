package parity

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fiatjaf.com/nostr"
	"fiatjaf.com/nostr/nip04"
	"fiatjaf.com/nostr/nip44"
	"fiatjaf.com/nostr/nip59"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/unraid/apprise-go/internal/notify"
	"github.com/unraid/apprise-go/internal/testutil"
)

// TestNostrParity exercises the real Go and Python clients against a local
// relay and compares the signed note or decrypted direct message.
func TestNostrParity(t *testing.T) {
	sender := nostr.Generate()
	recipient := nostr.Generate()
	for _, mode := range []string{"note", "nip04", "nip17", "nip17-file"} {
		t.Run(mode, func(t *testing.T) {
			events := make(chan nostr.Event, 4)
			uploads := make(chan []byte, 2)
			reply := make(chan nostr.Event, 1)
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/upload" {
					acceptNostrUpload(w, r, sender.Public(), uploads)
					return
				}
				conn, err := websocket.Accept(w, r, nil)
				if err != nil {
					return
				}
				defer conn.CloseNow()
				ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
				defer cancel()
				for {
					var message []json.RawMessage
					if err = wsjson.Read(ctx, conn, &message); err != nil || len(message) < 2 {
						return
					}
					var operation string
					_ = json.Unmarshal(message[0], &operation)
					switch operation {
					case "EVENT":
						var event nostr.Event
						if json.Unmarshal(message[1], &event) != nil {
							return
						}
						accepted := event.CheckID() && event.VerifySignature()
						if accepted {
							select {
							case events <- event:
							case <-ctx.Done():
								return
							}
						}
						if wsjson.Write(ctx, conn, []any{"OK", event.ID.Hex(), accepted, ""}) != nil {
							return
						}
					case "REQ":
						var subscription string
						_ = json.Unmarshal(message[1], &subscription)
						select {
						case event := <-reply:
							reply <- event
							if wsjson.Write(ctx, conn, []any{"EVENT", subscription, event}) != nil {
								return
							}
						default:
							if wsjson.Write(ctx, conn, []any{"EOSE", subscription}) != nil {
								return
							}
						}
					}
				}
			}))
			defer server.Close()
			relay := "wss" + strings.TrimPrefix(server.URL, "https")
			query := url.Values{"relay": {relay}, "verify": {"no"}, "store": {"no"}}
			address := "nostr://" + sender.Hex()
			switch mode {
			case "nip04":
				query.Set("mode", mode)
				address += "/" + recipient.Public().Hex()
			case "nip17", "nip17-file":
				// A self-addressed event may use the sender's own private
				// inbox relay. Other recipients' lists can only use public IPs.
				address += "/" + sender.Public().Hex()
				inbox := nostr.Event{Kind: 10050, Tags: nostr.Tags{{"relay", relay}}, CreatedAt: nostr.Now()}
				if err := inbox.Sign(sender); err != nil {
					t.Fatal(err)
				}
				reply <- inbox
			}
			var attachmentPath string
			var attachments []notify.Attachment
			if mode == "nip17-file" {
				query.Set("blossom", server.URL)
				attachmentPath = filepath.Join(testutil.RepoRoot(t), "internal", "parity", "fixtures", "notes.txt")
				data, err := os.ReadFile(attachmentPath)
				if err != nil {
					t.Fatal(err)
				}
				attachments = []notify.Attachment{{Name: "notes.txt", Data: data, MIMEType: "text/plain"}}
			}
			address += "?" + query.Encode()
			const title, body = "Backup", "System restored"
			if err := notify.SendTargetURLWithAttachments(address, body, title, "text", notify.NotifyInfo, attachments); err != nil {
				t.Fatal(err)
			}
			actual := <-events
			if mode == "nip17-file" {
				assertNostrFile(t, sender, <-events, <-uploads, attachments[0].Data)
			}
			t.Run("python-reference", func(t *testing.T) {
				script := filepath.Join(testutil.RepoRoot(t), "internal", "testutil", "scripts", "capture_nostr.py")
				args := []string{"--url", address, "--title", title, "--body", body}
				if attachmentPath != "" {
					args = append(args, "--attach", attachmentPath)
				}
				output, stderr, err := testutil.RunPythonScript(t, script, args...)
				if err != nil {
					t.Fatalf("Python Nostr delivery failed: %v (%s)", err, stderr)
				}
				var result struct {
					Success bool `json:"success"`
				}
				if err = json.Unmarshal([]byte(output), &result); err != nil || !result.Success {
					t.Fatalf("Python Nostr plugin failed: %s (%s)", output, stderr)
				}
				expected := <-events
				compareNostrEvents(t, actual, expected, sender, recipient)
				if mode == "nip17-file" {
					assertNostrFile(t, sender, <-events, <-uploads, attachments[0].Data)
				}
			})
			if !actual.CheckID() || !actual.VerifySignature() {
				t.Fatal("Go Nostr event was not correctly signed")
			}
			if mode == "nip17" {
				expectedKind := nostr.Kind(1059)
				if actual.Kind != expectedKind || actual.PubKey == sender.Public() {
					t.Fatal("NIP-17 message did not hide the sender with an ephemeral key")
				}
			}
		})
	}
}

func compareNostrEvents(t *testing.T, actual, expected nostr.Event, sender, recipient nostr.SecretKey) {
	t.Helper()
	if actual.Kind != expected.Kind {
		t.Fatalf("Nostr event kind %v, want %v", actual.Kind, expected.Kind)
	}
	switch actual.Kind {
	case 1:
		if actual.Content != expected.Content || actual.PubKey != sender.Public() {
			t.Fatalf("public note content: %q, want %q", actual.Content, expected.Content)
		}
	case 4:
		key, err := nip04.ComputeSharedSecret(sender.Public(), recipient)
		if err != nil {
			t.Fatal(err)
		}
		content, err := nip04.Decrypt(actual.Content, key)
		if err != nil {
			t.Fatal(err)
		}
		expectedBody, err := nip04.Decrypt(expected.Content, key)
		if err != nil {
			t.Fatal(err)
		}
		if content != expectedBody {
			t.Fatalf("NIP-04 content: %q, want %q", content, expectedBody)
		}
	case 1059:
		actualRumor := unwrapNostrEvent(t, actual, sender)
		expectedRumor := unwrapNostrEvent(t, expected, sender)
		if actualRumor.Kind != expectedRumor.Kind || actualRumor.Content != expectedRumor.Content ||
			actualRumor.PubKey != sender.Public() || !actualRumor.CheckID() {
			t.Fatalf("NIP-17 rumor differs: %v vs %v", actualRumor, expectedRumor)
		}
	default:
		t.Fatalf("unexpected event kind %v", actual.Kind)
	}
}

func unwrapNostrEvent(t *testing.T, event nostr.Event, key nostr.SecretKey) nostr.Event {
	t.Helper()
	rumor, err := nip59.GiftUnwrap(event, func(author nostr.PubKey, ciphertext string) (string, error) {
		conversation, err := nip44.GenerateConversationKey(author, key)
		if err != nil {
			return "", err
		}
		return nip44.Decrypt(ciphertext, conversation)
	})
	if err != nil {
		t.Fatal(err)
	}
	return rumor
}

func acceptNostrUpload(w http.ResponseWriter, r *http.Request, sender nostr.PubKey, uploads chan<- []byte) {
	if r.Method != http.MethodPut {
		http.Error(w, "method", http.StatusMethodNotAllowed)
		return
	}
	encoded, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Nostr ")
	auth, err := base64.RawURLEncoding.DecodeString(encoded)
	var event nostr.Event
	if !ok || err != nil || json.Unmarshal(auth, &event) != nil || event.Kind != 24242 ||
		event.PubKey != sender || !event.CheckID() || !event.VerifySignature() {
		http.Error(w, "authorization", http.StatusUnauthorized)
		return
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, 1<<16))
	if err != nil {
		http.Error(w, "body", http.StatusBadRequest)
		return
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(data))
	tags := nostrTagValues(event)
	if digest != tags["x"] || digest != r.Header.Get("X-SHA-256") || tags["t"] != "upload" {
		http.Error(w, "digest", http.StatusBadRequest)
		return
	}
	uploads <- data
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"url": "https://" + r.Host + "/" + digest, "size": len(data), "sha256": digest})
}

func nostrTagValues(event nostr.Event) map[string]string {
	tags := make(map[string]string)
	for _, tag := range event.Tags {
		if len(tag) > 1 {
			tags[tag[0]] = tag[1]
		}
	}
	return tags
}

func assertNostrFile(t *testing.T, sender nostr.SecretKey, event nostr.Event, ciphertext, expected []byte) {
	t.Helper()
	if event.Kind != 1059 || event.PubKey == sender.Public() || !event.VerifySignature() {
		t.Fatal("attachment was not sent inside a signed ephemeral gift wrap")
	}
	rumor := unwrapNostrEvent(t, event, sender)
	tags := nostrTagValues(rumor)
	if rumor.Kind != 15 || tags["encryption-algorithm"] != "aes-gcm" ||
		tags["x"] != fmt.Sprintf("%x", sha256.Sum256(ciphertext)) ||
		tags["ox"] != fmt.Sprintf("%x", sha256.Sum256(expected)) ||
		!strings.HasSuffix(rumor.Content, "/"+tags["x"]) {
		t.Fatal("Nostr encrypted file did not reference the correct Blossom upload")
	}
	if bytes.Contains(ciphertext, expected) {
		t.Fatal("plaintext was uploaded to the Blossom server")
	}
	key, err := hex.DecodeString(tags["decryption-key"])
	if err != nil {
		t.Fatal(err)
	}
	nonce, err := hex.DecodeString(tags["decryption-nonce"])
	if err != nil {
		t.Fatal(err)
	}
	if len(key) != 32 || len(nonce) != 16 {
		t.Fatal("unexpected NIP-17 file key or nonce size")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	gcm, err := cipher.NewGCMWithNonceSize(block, len(nonce))
	if err != nil {
		t.Fatal(err)
	}
	plaintext, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(expected, plaintext) {
		t.Fatal("decrypted NIP-17 file differs from the attachment")
	}
}
