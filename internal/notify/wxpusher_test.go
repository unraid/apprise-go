package notify

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestWxPusherAcknowledgment(t *testing.T) {
	previous := http.DefaultClient
	t.Cleanup(func() { http.DefaultClient = previous })
	parsed, err := ParseURL("wxpusher://AT_EXAMPLE/UID_ONE/123")
	if err != nil {
		t.Fatal(err)
	}
	target, err := NewWxPusherTarget(parsed)
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name   string
		status int
		reply  string
		ok     bool
	}{
		{"upstream", 200, `{"code":1000,"msg":"ok"}`, true},
		{"numeric code", 200, `{"code":1000.0}`, true},
		{"large exponent", 200, `{"code":1e10000000}`, false},
		{"numeric exponent", 200, `{"code":1e3}`, true},
		{"rounded code", 200, `{"code":1000.00000000000001}`, false},
		{"rounded target code", 200, `{"code":1000,"data":[{"uid":"UID_ONE","code":999.99999999999999},{"topicId":123,"code":1000}]}`, false},
		{"repeated code", 200, `{"code":1001,"code":1000}`, false},
		{"repeated flag", 200, `{"code":1000,"success":false,"success":true}`, false},
		{"repeated data", 200, `{"code":1000,"data":[],"data":[{"uid":"UID_ONE","code":1000},{"topicId":123,"code":1000}]}`, false},
		{"repeated user", 200, `{"code":1000,"data":[{"uid":"UID_BAD","UID":"UID_ONE","code":1000},{"topicId":123,"code":1000}]}`, false},
		{"repeated topic", 200, `{"code":1000,"data":[{"uid":"UID_ONE","code":1000},{"topicId":456,"topicId":123,"code":1000}]}`, false},
		{"repeated target flag", 200, `{"code":1000,"data":[{"uid":"UID_ONE","code":1000,"success":false,"success":true},{"topicId":123,"code":1000}]}`, false},
		{"repeated target code", 200, `{"code":1000,"data":[{"uid":"UID_ONE","code":1000},{"topicId":123,"code":1001,"code":1000}]}`, false},
		{"targets", 200, `{"code":1000,"success":true,"data":[{"topicId":123,"code":1000},{"uid":"UID_ONE","code":1000,"success":true}]}`, true},
		{"other 2xx", 201, `{"code":1000}`, false},
		{"failed HTTP", 503, `{"code":1000}`, false},
		{"empty", 200, "", false},
		{"malformed", 200, `{"code":1000}extra`, false},
		{"missing code", 200, `{"success":true}`, false},
		{"string code", 200, `{"code":"1000"}`, false},
		{"rejected", 200, `{"code":1001,"msg":"AT_EXAMPLE"}`, false},
		{"negative flag", 200, `{"code":1000,"success":false}`, false},
		{"null flag", 200, `{"code":1000,"success":null}`, false},
		{"null data", 200, `{"code":1000,"data":null}`, false},
		{"empty data", 200, `{"code":1000,"data":[]}`, false},
		{"ambiguous target", 200, `{"code":1000,"data":[{"uid":"UID_ONE","topicId":123,"code":1000}]}`, false},
		{"partial", 200, `{"code":1000,"data":[{"uid":"UID_ONE","code":1000},{"topicId":123,"code":1001,"status":"AT_EXAMPLE"}]}`, false},
		{"negative target flag", 200, `{"code":1000,"data":[{"uid":"UID_ONE","code":1000,"success":false},{"topicId":123,"code":1000}]}`, false},
		{"incomplete", 200, `{"code":1000,"data":[{"uid":"UID_ONE","code":1000}]}`, false},
		{"duplicate", 200, `{"code":1000,"data":[{"uid":"UID_ONE","code":1000},{"uid":"UID_ONE","code":1000}]}`, false},
		{"unknown", 200, `{"code":1000,"data":[{"uid":"UID_OTHER","code":1000},{"topicId":123,"code":1000}]}`, false},
		{"too large", 200, `{"code":1000}` + strings.Repeat(" ", 1<<20), false},
		{"transport failure", 0, "", false},
		{"redirect", 307, "", false},
		{"permanent redirect", 308, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			http.DefaultClient = &http.Client{Transport: reviewTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				if calls != 1 || r.Method != http.MethodPost || r.URL.String() != wxpusherURL {
					t.Fatal("unexpected request or forwarded credentials")
				}
				if tc.status == 0 {
					return nil, errors.New("AT_EXAMPLE")
				}
				headers := make(http.Header)
				if tc.status >= 300 && tc.status < 400 {
					headers.Set("Location", "https://redirect.invalid/")
				}
				return &http.Response{StatusCode: tc.status, Header: headers, Body: io.NopCloser(strings.NewReader(tc.reply)), Request: r}, nil
			})}
			err := target.Send("body", "title", NotifyInfo)
			if calls != 1 || (err == nil) != tc.ok {
				t.Fatalf("requests=%d, success=%t", calls, err == nil)
			}
			if err != nil && strings.Contains(err.Error(), "AT_EXAMPLE") {
				t.Error("error exposed credentials")
			}
		})
	}
}

func TestWxPusherRetryOnlyPendingTargets(t *testing.T) {
	previous := http.DefaultClient
	t.Cleanup(func() { http.DefaultClient = previous })
	parsed, err := ParseURL("wxpusher://AT_EXAMPLE/UID_ONE/123?retry=1")
	if err != nil {
		t.Fatal(err)
	}
	target, err := NewWxPusherTarget(parsed)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	http.DefaultClient = &http.Client{Transport: reviewTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		var payload struct {
			Users  []string `json:"uids"`
			Topics []int    `json:"topicIds"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		wantUsers := []string{"UID_ONE"}
		wantTopics := []int{123}
		reply := `{"code":1000}`
		switch calls {
		case 1:
			reply = `{"code":1000,"data":[{"topicId":123,"code":1001},{"uid":"UID_ONE","code":1000}]}`
		case 2:
			wantUsers = nil
			reply = `{"code":1000,"data":[{"topicId":123,"code":1000}]}`
		case 3:
			// Only the topic was acknowledged. Retry the missing user.
			reply = `{"code":1000,"data":[{"topicId":123,"code":1000}]}`
		case 4:
			wantTopics = nil
			reply = `{"code":1000,"data":[{"uid":"UID_ONE","code":1000}]}`
		case 5:
			// A malformed flag for one target must not undo another target's acknowledgment.
			reply = `{"code":1000,"data":[{"uid":"UID_ONE","code":1000},{"topicId":123,"code":1000,"success":"false"}]}`
		case 6:
			wantUsers = nil
			reply = `{"code":1000,"data":[{"topicId":123,"code":1000}]}`
		}
		if !slices.Equal(payload.Users, wantUsers) || !slices.Equal(payload.Topics, wantTopics) {
			t.Fatalf("unexpected targets on request %d", calls)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(reply)), Request: r}, nil
	})}
	for _, want := range []int{2, 4, 6, 7} {
		if err := DispatchSendWithOverflow(target, parsed, "body", "title", NotifyInfo, nil); err != nil {
			t.Fatal(err)
		}
		if calls != want {
			t.Fatalf("requests=%d, want %d", calls, want)
		}
	}
}

func TestWxPusherResponseBodyDeadline(t *testing.T) {
	for _, name := range []string{"direct", "configured"} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				opts := defaultHTTPOptions()
				budget := opts.connectTimeout + opts.readTimeout
				if name == "configured" {
					budget = time.Second
					opts.deadline = time.Now().Add(budget)
				}
				defer withHTTPOptions(opts)()
				previous := http.DefaultClient
				defer func() { http.DefaultClient = previous }()
				http.DefaultClient = &http.Client{Transport: reviewTransport(func(r *http.Request) (*http.Response, error) {
					if _, ok := r.Context().Deadline(); !ok {
						t.Fatal("request body read has no deadline")
					}
					reader, writer := io.Pipe()
					context.AfterFunc(r.Context(), func() { writer.CloseWithError(r.Context().Err()) })
					return &http.Response{StatusCode: 200, Body: reader, Request: r}, nil
				})}
				target := &WxPusherTarget{token: "AT_EXAMPLE", users: []string{"UID_ONE"}}
				start := time.Now()
				err := target.Send("body", "title", NotifyInfo)
				if err == nil || time.Since(start) != budget {
					t.Fatalf("stalled response: err=%v elapsed=%v, want failure after %v", err, time.Since(start), budget)
				}
			})
		})
	}
}
