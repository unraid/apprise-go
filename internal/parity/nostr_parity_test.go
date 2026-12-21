package parity

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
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
	for _, mode := range []string{"note", "nip04", "nip17"} {
		t.Run(mode, func(t *testing.T) {
			events := make(chan nostr.Event, 2)
			reply := make(chan nostr.Event, 1)
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
							events <- event
						}
						if wsjson.Write(ctx, conn, []any{"OK", event.ID.Hex(), accepted, ""}) != nil {
							return
						}
					case "REQ":
						var subscription string
						_ = json.Unmarshal(message[1], &subscription)
						event := <-reply
						reply <- event
						if wsjson.Write(ctx, conn, []any{"EVENT", subscription, event}) != nil {
							return
						}
					}
				}
			}))
			defer server.Close()
			relay := "wss" + strings.TrimPrefix(server.URL, "https")
			query := url.Values{"relay": {relay}, "verify": {"no"}, "store": {"no"}}
			address := "nostr://" + sender.Hex()
			if mode == "nip04" {
				query.Set("mode", mode)
				address += "/" + recipient.Public().Hex()
			} else if mode == "nip17" {
				// A self-addressed event may use the sender's own private
				// inbox relay. Other recipients' lists can only use public IPs.
				address += "/" + sender.Public().Hex()
				inbox := nostr.Event{Kind: 10050, Tags: nostr.Tags{{"relay", relay}}, CreatedAt: nostr.Now()}
				if err := inbox.Sign(sender); err != nil {
					t.Fatal(err)
				}
				reply <- inbox
			}
			address += "?" + query.Encode()
			const title, body = "Backup", "System restored"
			if err := notify.SendTargetURL(address, body, title, "text", notify.NotifyInfo); err != nil {
				t.Fatal(err)
			}
			actual := <-events
			if t.Run("python-reference", func(t *testing.T) {
				script := filepath.Join(testutil.RepoRoot(t), "internal", "testutil", "scripts", "capture_nostr.py")
				output, stderr, err := testutil.RunPythonScript(t, script, "--url", address, "--title", title, "--body", body)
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
			}) == false {
				return
			}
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
