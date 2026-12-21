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

func TestNtfyQueryTokenRouting(t *testing.T) {
	const token = "tk_synthetic"
	cases := []struct {
		name      string
		url       string
		endpoint  string
		topics    []string
		auth      string
		rejection string
	}{
		{
			name:      "invalid private hostname with query token",
			url:       "ntfys://-bad.example/alerts?token=" + token,
			rejection: "invalid hostname for a private ntfy server",
		},
		{
			name:     "invalid hostname without credentials",
			url:      "ntfys://-bad.example/alerts",
			endpoint: "https://ntfy.sh/",
			topics:   []string{"alerts"},
		},
		{
			name:     "explicit cloud with query token",
			url:      "ntfys://-bad.example/alerts?mode=cloud&token=" + token,
			endpoint: "https://ntfy.sh/",
			topics:   []string{"alerts"},
			auth:     "Bearer " + token,
		},
		{
			name:     "cloud shorthand with query token",
			url:      "ntfys://alerts?token=" + token + "&to=backup",
			endpoint: "https://ntfy.sh/",
			topics:   []string{"alerts", "backup"},
			auth:     "Bearer " + token,
		},
		{
			name:     "valid private hostname with query token",
			url:      "ntfys://private.example/alerts?token=" + token,
			endpoint: "https://private.example/",
			topics:   []string{"alerts"},
			auth:     "Bearer " + token,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			parsed, err := ParseURL(tc.url)
			if err != nil {
				t.Fatal(err)
			}
			sender, err := NewTarget(parsed)
			if tc.rejection != "" {
				if err == nil || err.Error() != tc.rejection {
					t.Fatalf("routing error = %v, want %q", err, tc.rejection)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			target := sender.(*NtfyTarget)
			if !slices.Equal(target.topics, tc.topics) {
				t.Errorf("topics = %v, want %v", target.topics, tc.topics)
			}
			spec, err := target.BuildRequest("body", "title", NotifyInfo)
			if err != nil {
				t.Fatal(err)
			}
			if spec.URL != tc.endpoint {
				t.Errorf("endpoint = %q, want %q", spec.URL, tc.endpoint)
			}
			if auth := spec.Headers["Authorization"]; auth != tc.auth {
				t.Errorf("authorization header = %q, want %q", auth, tc.auth)
			}
		})
	}
}
