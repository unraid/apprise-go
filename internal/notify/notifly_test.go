package notify

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
)

type notiflyTestTransport struct {
	targets []string
	keys    []string
}

func (transport *notiflyTestTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	var payload struct {
		To struct {
			Subscriber string `json:"subscriberId"`
		} `json:"to"`
	}
	if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
		return nil, err
	}
	transport.targets = append(transport.targets, payload.To.Subscriber)
	transport.keys = append(transport.keys, request.Header.Get("Idempotency-Key"))
	response := `{"data":{"acknowledged":true,"status":"processed"}}`
	if len(transport.targets) == 2 {
		response = `{"data":{"acknowledged":false,"status":"rejected"}}`
	}
	return &http.Response{
		StatusCode: http.StatusCreated,
		Body:       io.NopCloser(strings.NewReader(response)),
		Header:     make(http.Header),
		Request:    request,
	}, nil
}

func TestNotiflyRetriesOnlyRejectedSubscriberWithSameKey(t *testing.T) {
	previousTransport := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = previousTransport })
	transport := &notiflyTestTransport{}
	http.DefaultTransport = transport

	url := "notifly://demo-key/order/alice/bob?retry=1&wait=0"
	if err := SendTargetURL(url, "message", "title", "text", NotifyInfo); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(transport.targets, []string{"alice", "bob", "bob"}) {
		t.Fatalf("subscribers got %v", transport.targets)
	}
	keys := transport.keys
	if keys[0] == "" || keys[1] == "" || keys[0] == keys[1] || keys[1] != keys[2] {
		t.Fatal("expected a distinct idempotency key per subscriber and reuse on retry")
	}
}
