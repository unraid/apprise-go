package notify

import (
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
)

func TestNtfyRetriesOnlyUnsentAttachments(t *testing.T) {
	parsed, err := ParseURL("ntfys://example.org/zeta/alpha?image=no&retry=1")
	if err != nil {
		t.Fatal(err)
	}
	target, err := NewNtfyTarget(parsed)
	if err != nil {
		t.Fatal(err)
	}

	previous := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = previous })
	var sent []string
	failedOnce := false
	http.DefaultTransport = reviewTransport(func(request *http.Request) (*http.Response, error) {
		query := request.URL.Query()
		key := request.URL.Path + "/" + query.Get("filename")
		sent = append(sent, key)
		if query.Has("message") != strings.HasSuffix(key, "/first.txt") {
			t.Fatalf("unexpected text placement for %s", key)
		}
		status := http.StatusOK
		if key == "/zeta/second.txt" && !failedOnce {
			status = http.StatusTooManyRequests
			failedOnce = true
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader("{}")), Header: http.Header{}}, nil
	})

	files := []Attachment{
		{Name: "first.txt", Data: []byte("first")},
		{Name: "second.txt", Data: []byte("second")},
		{Name: "third.txt", Data: []byte("third")},
	}
	if err := DispatchSendWithInput(target, parsed, "message", "title", "", NotifyInfo, files); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"/zeta/first.txt", "/zeta/second.txt",
		"/alpha/first.txt", "/alpha/second.txt", "/alpha/third.txt",
		"/zeta/second.txt", "/zeta/third.txt",
	}
	if !slices.Equal(sent, want) {
		t.Fatalf("sent %v, want %v", sent, want)
	}
}
