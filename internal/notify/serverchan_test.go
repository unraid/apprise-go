package notify

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

type serverChanCaptureTransport struct {
	requests []*http.Request
	bodies   []string
	status   int
	respBody string
}

func (c *serverChanCaptureTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	bodyBytes, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	c.requests = append(c.requests, req)
	c.bodies = append(c.bodies, string(bodyBytes))

	status := c.status
	if status == 0 {
		status = http.StatusOK
	}
	respBody := c.respBody
	if respBody == "" {
		respBody = `{"code":0,"message":"","data":{}}`
	}
	return &http.Response{
		StatusCode: status,
		Body:       io.NopCloser(strings.NewReader(respBody)),
		Header:     make(http.Header),
		Request:    req,
	}, nil
}

func TestServerChanParseURLPreservesCase(t *testing.T) {
	cases := []struct {
		name     string
		rawURL   string
		wantHost string
	}{
		{
			name:     "max mixed case",
			rawURL:   "schan://scx-12345-AbCdEfGhIjKlMnOpQrStUvWx",
			wantHost: "scx-12345-AbCdEfGhIjKlMnOpQrStUvWx",
		},
		{
			name:     "sc3 mixed case",
			rawURL:   "schan://sctp12345tAbCdEf",
			wantHost: "sctp12345tAbCdEf",
		},
		{
			name:     "turbo mixed case",
			rawURL:   "schan://SCT12345TAbCdEf",
			wantHost: "SCT12345TAbCdEf",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			parsed, err := ParseURL(tc.rawURL)
			if err != nil {
				t.Fatalf("ParseURL(%q) error = %v", tc.rawURL, err)
			}
			if parsed.Host != tc.wantHost {
				t.Fatalf("ParseURL(%q).Host = %q, want %q", tc.rawURL, parsed.Host, tc.wantHost)
			}
		})
	}
}

func TestServerChanURLRouting(t *testing.T) {
	cases := []struct {
		name    string
		rawURL  string
		parsed  *ParsedURL
		wantURL string
	}{
		{
			name:    "max sendkey preserves case",
			rawURL:  "schan://scx-12345-AbCdEfGhIjKlMnOpQrStUvWx",
			wantURL: "https://12345.max.ft07.com/scx-12345-AbCdEfGhIjKlMnOpQrStUvWx.send",
		},
		{
			name:    "max sendkey via path",
			rawURL:  "schan:///scx-12345-AbCdEfGhIjKlMnOpQrStUvWx",
			wantURL: "https://12345.max.ft07.com/scx-12345-AbCdEfGhIjKlMnOpQrStUvWx.send",
		},
		{
			name:    "max sendkey via query token",
			rawURL:  "schan://?token=scx-12345-AbCdEfGhIjKlMnOpQrStUvWx",
			wantURL: "https://12345.max.ft07.com/scx-12345-AbCdEfGhIjKlMnOpQrStUvWx.send",
		},
		{
			name:    "max sendkey trims surrounding whitespace",
			parsed:  &ParsedURL{Scheme: "schan", Host: "  scx-12345-AbCdEfGhIjKlMnOpQrStUvWx  "},
			wantURL: "https://12345.max.ft07.com/scx-12345-AbCdEfGhIjKlMnOpQrStUvWx.send",
		},
		{
			name:    "max sendkey percent-encoded whitespace",
			rawURL:  "schan://%20scx-12345-AbCdEfGhIjKlMnOpQrStUvWx%20",
			wantURL: "https://12345.max.ft07.com/scx-12345-AbCdEfGhIjKlMnOpQrStUvWx.send",
		},
		{
			name:    "max sendkey single digit uid",
			rawURL:  "schan://scx-1-AbCdEf",
			wantURL: "https://1.max.ft07.com/scx-1-AbCdEf.send",
		},
		{
			name:    "max sendkey 20 digit uid",
			rawURL:  "schan://scx-12345678901234567890-AbCdEf",
			wantURL: "https://12345678901234567890.max.ft07.com/scx-12345678901234567890-AbCdEf.send",
		},
		{
			name:    "max sendkey with a hyphen in secret",
			rawURL:  "schan://scx-12345-AbCdEf-123",
			wantURL: "https://12345.max.ft07.com/scx-12345-AbCdEf-123.send",
		},
		{
			name:    "sc3 sendkey",
			rawURL:  "schan://sctp12345tAbCdEf",
			wantURL: "https://12345.push.ft07.com/send/sctp12345tAbCdEf.send",
		},
		{
			name:    "sc3 sendkey via path",
			rawURL:  "schan:///sctp12345tAbCdEf",
			wantURL: "https://12345.push.ft07.com/send/sctp12345tAbCdEf.send",
		},
		{
			name:    "turbo sendkey",
			rawURL:  "schan://SCT12345TAbCdEf",
			wantURL: "https://sctapi.ftqq.com/SCT12345TAbCdEf.send",
		},
		{
			name:    "legacy token",
			rawURL:  "schan://token123",
			wantURL: "https://sctapi.ftqq.com/token123.send",
		},
		{
			name:    "uppercase SCX prefix is not treated as max",
			rawURL:  "schan://SCX-12345-AbCdEf",
			wantURL: "https://sctapi.ftqq.com/SCX-12345-AbCdEf.send",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			parsed := tc.parsed
			if parsed == nil {
				var err error
				parsed, err = ParseURL(tc.rawURL)
				if err != nil {
					t.Fatalf("ParseURL error = %v", err)
				}
			}

			target, err := NewServerChanTarget(parsed)
			if err != nil {
				t.Fatalf("NewServerChanTarget error = %v", err)
			}

			spec, err := target.BuildRequest("hello body", "hello title", NotifyInfo)
			if err != nil {
				t.Fatalf("BuildRequest error = %v", err)
			}

			if spec.Method != http.MethodPost {
				t.Fatalf("Method = %q, want %q", spec.Method, http.MethodPost)
			}
			if spec.URL != tc.wantURL {
				t.Fatalf("URL = %q, want %q", spec.URL, tc.wantURL)
			}
			if spec.Headers["Content-Type"] != "application/x-www-form-urlencoded" {
				t.Fatalf("Content-Type = %q", spec.Headers["Content-Type"])
			}

			form, err := url.ParseQuery(spec.Body)
			if err != nil {
				t.Fatalf("ParseQuery(%q) error = %v", spec.Body, err)
			}
			if form.Get("title") != "hello title" || form.Get("desp") != "hello body" {
				t.Fatalf("unexpected form body: title=%q desp=%q", form.Get("title"), form.Get("desp"))
			}
		})
	}
}

func TestServerChanRejectsInvalidSendKeysWithoutLeak(t *testing.T) {
	cases := []struct {
		name  string
		token string
	}{
		{name: "max uid zero", token: "scx-0-abc"},
		{name: "max uid leading zero", token: "scx-01-abc"},
		{name: "max non-numeric uid", token: "scx-abc-def"},
		{name: "max empty secret", token: "scx-1-"},
		{name: "max missing secret delimiter", token: "scx-1"},
		{name: "max bare prefix", token: "scx-"},
		{name: "max uid over 20 digits", token: "scx-123456789012345678901-abc"},
		{name: "max whitespace secret", token: "scx-12345-   "},
		{name: "max underscore in secret", token: "scx-12345-AbCd_Ef"},
		{name: "max slash in secret", token: "scx-12345-foo/bar"},
		{name: "max query in secret", token: "scx-12345-foo?x=1"},
		{name: "sc3 non-numeric uid", token: "sctpabc"},
		{name: "sc3 missing t separator", token: "sctp12345"},
		{name: "sc3 missing digits", token: "sctptAbCdEf"},
		{name: "sc3 hyphen after prefix", token: "sctp-12345tAbCdEf"},
		{name: "turbo invalid chars", token: "SCT12345!Secret"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			parsed := &ParsedURL{Scheme: "schan", Host: tc.token}
			target, err := NewServerChanTarget(parsed)
			if err == nil {
				t.Fatalf("expected error for invalid token case %q, got target %+v", tc.name, target)
			}
			errMsg := err.Error()
			trimmed := strings.TrimSpace(tc.token)
			if trimmed != "" && strings.Contains(errMsg, trimmed) {
				t.Fatalf("error message leaked raw sendkey: %q", errMsg)
			}
			if strings.Contains(errMsg, "sctapi.ftqq.com") {
				t.Fatalf("error message unexpectedly referenced sctapi.ftqq.com: %q", errMsg)
			}
		})
	}

	t.Run("missing token", func(t *testing.T) {
		if _, err := NewServerChanTarget(&ParsedURL{Scheme: "schan"}); err == nil {
			t.Fatal("expected error for empty token")
		}
		if _, err := NewServerChanTarget(nil); err == nil {
			t.Fatal("expected error for nil parsed url")
		}
		if err := (&ServerChanTarget{token: "scx-0-abc"}).Send("body", "title", NotifyInfo); err == nil {
			t.Fatal("expected error when Send resolves invalid token directly")
		} else if strings.Contains(err.Error(), "scx-0-abc") {
			t.Fatalf("error leaked raw sendkey: %q", err.Error())
		}
		spec, err := (&ServerChanTarget{token: "scx-12345-AbCdEf"}).BuildRequest("body", "title", NotifyInfo)
		if err != nil {
			t.Fatalf("BuildRequest fallback error = %v", err)
		}
		if spec.URL != "https://12345.max.ft07.com/scx-12345-AbCdEf.send" {
			t.Fatalf("URL = %q", spec.URL)
		}
	})
}

func TestServerChanSendMockHTTPTransport(t *testing.T) {
	previousTransport := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = previousTransport })

	cases := []struct {
		name    string
		rawURL  string
		wantURL string
	}{
		{
			name:    "max end-to-end send",
			rawURL:  "schan://scx-12345-AbCdEfGhIjKlMnOpQrStUvWx",
			wantURL: "https://12345.max.ft07.com/scx-12345-AbCdEfGhIjKlMnOpQrStUvWx.send",
		},
		{
			name:    "sc3 end-to-end send",
			rawURL:  "schan://sctp12345tAbCdEf",
			wantURL: "https://12345.push.ft07.com/send/sctp12345tAbCdEf.send",
		},
		{
			name:    "turbo end-to-end send",
			rawURL:  "schan://SCT12345TAbCdEf",
			wantURL: "https://sctapi.ftqq.com/SCT12345TAbCdEf.send",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			capture := &serverChanCaptureTransport{}
			http.DefaultTransport = capture

			err := SendTargetURL(tc.rawURL, "alert body", "alert title", "text", NotifyInfo)
			if err != nil {
				t.Fatalf("SendTargetURL error = %v", err)
			}

			if len(capture.requests) != 1 {
				t.Fatalf("captured %d requests, want 1", len(capture.requests))
			}

			req := capture.requests[0]
			if req.Method != http.MethodPost {
				t.Fatalf("Method = %q, want POST", req.Method)
			}
			if req.URL.String() != tc.wantURL {
				t.Fatalf("URL = %q, want %q", req.URL.String(), tc.wantURL)
			}
			if got := req.Header.Get("Content-Type"); got != "application/x-www-form-urlencoded" {
				t.Fatalf("Content-Type = %q, want application/x-www-form-urlencoded", got)
			}
			if got := req.Header.Get("Accept"); got != "*/*" {
				t.Fatalf("Accept = %q, want */*", got)
			}

			form, err := url.ParseQuery(capture.bodies[0])
			if err != nil {
				t.Fatalf("ParseQuery error = %v", err)
			}
			if form.Get("title") != "alert title" || form.Get("desp") != "alert body" {
				t.Fatalf("unexpected payload: title=%q desp=%q", form.Get("title"), form.Get("desp"))
			}
		})
	}

	t.Run("invalid max and sc3 keys send zero requests", func(t *testing.T) {
		for _, invalidURL := range []string{
			"schan://scx-0-abc",
			"schan://scx-abc-def",
			"schan://scx-1-",
			"schan://scx-1",
			"schan://sctpabc",
			"schan://sctp12345",
		} {
			capture := &serverChanCaptureTransport{}
			http.DefaultTransport = capture

			err := SendTargetURL(invalidURL, "body", "title", "text", NotifyInfo)
			if err == nil {
				t.Fatalf("expected error for %q", invalidURL)
			}
			if len(capture.requests) != 0 {
				t.Fatalf("expected 0 HTTP requests for invalid key %q, got %d (first URL: %s)",
					invalidURL, len(capture.requests), capture.requests[0].URL.String())
			}
		}
	})
}
