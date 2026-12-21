package apprise

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/unraid/apprise-go/internal/notify"
	"github.com/unraid/apprise-go/internal/testutil"
)

func TestAppriseSendJSONTarget(t *testing.T) {
	testutil.RequirePythonApprise(t)

	targetURL := "json://example.com/notify"
	body := "hello"
	title := "Greeting"
	pythonRequests := testutil.CapturePythonRequestsWithFormat(t, targetURL, body, title, "text")

	goRequests := testutil.CaptureGoRequests(t, func() error {
		client := New()
		if err := client.Add(targetURL); err != nil {
			return err
		}
		return client.Send(body, WithTitle(title))
	})

	testutil.AssertRequestSpecSequenceMatches(t, pythonRequests, goRequests)
}

func TestAppriseSendJSONTargetWithAttachmentMatchesPython(t *testing.T) {
	testutil.RequirePythonApprise(t)

	attachment := writeAttachmentFixture(t, "report.txt", "attachment body\n")
	targetURL := "json://example.com/notify"
	body := "hello"
	title := "Greeting"

	pythonRequests := testutil.CapturePythonRequestsWithAttachments(
		t, targetURL, body, title, notify.NotifyInfo, []string{attachment})
	goRequests := testutil.CaptureGoRequests(t, func() error {
		client := New()
		if err := client.Add(targetURL); err != nil {
			return err
		}
		return client.Send(body, WithTitle(title), WithAttachments(attachment))
	})

	testutil.AssertRequestSpecSequenceMatches(t, pythonRequests, goRequests)
}

func TestAppriseSendAttachmentMaxBytes(t *testing.T) {
	attachmentServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("12345"))
	}))
	defer attachmentServer.Close()

	client := New()
	if err := client.Add("json://example.com/notify"); err != nil {
		t.Fatalf("add target: %v", err)
	}
	err := client.Send("hello", WithAttachments(attachmentServer.URL), WithAttachmentMaxBytes(4))
	if err == nil || !strings.Contains(err.Error(), "attachment exceeds maximum size") {
		t.Fatalf("error = %v, want maximum size error", err)
	}
}

func TestAppriseSendConvertsInputFormat(t *testing.T) {
	testutil.RequirePythonApprise(t)

	requests := make(chan notify.RequestSpec, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests <- captureRequestSpec(t, r)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	targetURL := "json://" + server.Listener.Addr().String() + "/notify?format=html"
	body := "_hello_"

	pyStdout, pyStderr, err := testutil.RunApprise(t, "-i", "markdown", "-b", body, targetURL)
	if err != nil {
		t.Fatalf("python apprise failed: %v stdout=%s stderr=%s", err, pyStdout, pyStderr)
	}
	pythonRequests := readRequestSpecs(t, requests)

	if err := Send(
		[]string{targetURL},
		body,
		WithInputFormat("markdown"),
	); err != nil {
		t.Fatalf("send: %v", err)
	}
	goRequests := readRequestSpecs(t, requests)

	testutil.AssertRequestSpecSequenceMatches(t, pythonRequests, goRequests)
}

func TestAppriseSendNoTargets(t *testing.T) {
	err := New().Send("hello")
	if !errors.Is(err, ErrNoTargets) {
		t.Fatalf("error = %v, want ErrNoTargets", err)
	}
}

func TestAppriseSendNotiflyErrorOmitsCredential(t *testing.T) {
	const rawURL = "NoTiFlY://fixture-notifly-api-key/workflow"
	err := Send([]string{rawURL}, "hello")
	if err == nil || err.Error() != "notifly: no Notifly subscribers" {
		t.Fatalf("send error = %v, want provider and cause without URL", err)
	}

	var targetErr *TargetError
	if !errors.As(err, &targetErr) || targetErr.URL != rawURL {
		t.Fatalf("send error does not preserve the configured target URL")
	}
	if targetErr.Err == nil || !errors.Is(err, targetErr.Err) {
		t.Fatalf("send error does not wrap the provider failure")
	}
}

func TestAppriseAddRejectsUnsupportedSchema(t *testing.T) {
	err := New().Add("unknown://example.com")
	if err == nil || !strings.Contains(err.Error(), "unsupported URL scheme: unknown") {
		t.Fatalf("error = %v, want unsupported schema", err)
	}
}

func writeAttachmentFixture(t *testing.T, name, body string) string {
	t.Helper()
	return testutil.WriteAttachmentFixture(t, name, body)
}

func captureRequestSpec(t *testing.T, r *http.Request) notify.RequestSpec {
	t.Helper()
	defer r.Body.Close()

	body, err := io.ReadAll(r.Body)
	if err != nil {
		t.Fatalf("read request body: %v", err)
	}
	headers := map[string]string{}
	for key, values := range r.Header {
		headers[key] = strings.Join(values, ",")
	}

	return notify.RequestSpec{
		Method:  r.Method,
		URL:     "http://" + r.Host + r.URL.RequestURI(),
		Headers: headers,
		Body:    string(body),
	}
}

func readRequestSpecs(t *testing.T, requests <-chan notify.RequestSpec) []notify.RequestSpec {
	t.Helper()

	specs := []notify.RequestSpec{}
	select {
	case spec := <-requests:
		specs = append(specs, spec)
	case <-time.After(time.Second):
		t.Fatalf("timed out waiting for request")
		return nil
	}

	for {
		select {
		case spec := <-requests:
			specs = append(specs, spec)
		default:
			return specs
		}
	}
}
