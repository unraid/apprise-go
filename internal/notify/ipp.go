package notify

import (
	"bufio"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

const defaultIPPPort = 631

var cupsSockets = []string{"/run/cups/cups.sock", "/var/run/cups/cups.sock", "/private/var/run/cupsd"}
var cupsTopicDelimiters = regexp.MustCompile(`[\s/,;|]+`)

type IPPTarget struct {
	deliveryTracker
	authority, user, password string
	printers                  []string
	cups, local, secure       bool
}

func NewIPPTarget(parsed *ParsedURL) (*IPPTarget, error) {
	target := &IPPTarget{user: parsed.User, password: parsed.Password,
		secure: parsed.Scheme == "ipps" || parsed.Scheme == "cupss"}
	host := parsed.Host
	port := parsed.Port
	if port == 0 {
		port = defaultIPPPort
	}
	if port < 1 || port > 65535 {
		return nil, fmt.Errorf("invalid IPP port")
	}
	target.cups = parsed.Scheme == "cups" || parsed.Scheme == "cupss"
	if target.cups {
		mode := strings.ToLower(strings.TrimSpace(parsed.Query["mode"]))
		switch {
		case mode == "":
			target.local = !target.secure && !parsed.HasPort && parsed.User == "" && parsed.Password == "" &&
				!strings.Contains(host, ".") && net.ParseIP(host) == nil && !strings.EqualFold(host, "localhost")
		case strings.HasPrefix("local", mode):
			target.local = true
		case strings.HasPrefix("remote", mode):
		default:
			return nil, fmt.Errorf("invalid CUPS mode")
		}
		printers := splitPath(parsed.Path)
		printers = append(printers, cupsTopicDelimiters.Split(parsed.Query["to"], -1)...)
		if target.local {
			printers = append([]string{host}, printers...)
			host, port = "localhost", defaultIPPPort
			target.secure = false
			target.user, target.password = "", ""
		}
		for _, name := range printers {
			if name != "" {
				target.printers = append(target.printers, "/printers/"+name)
			}
		}
	} else {
		path, err := url.PathUnescape(parsed.Path)
		if err != nil {
			return nil, fmt.Errorf("invalid IPP path: %w", err)
		}
		path = strings.Trim(path, "/")
		if path == "" {
			path = "ipp/print"
		}
		target.printers = []string{"/" + path}
	}

	if !isValidHostname(host) {
		return nil, fmt.Errorf("invalid print server hostname")
	}
	target.authority = net.JoinHostPort(host, strconv.Itoa(port))
	return target, nil
}

func (target *IPPTarget) Send(body, title string, kind NotifyType) error {
	return target.SendWithAttachments(body, title, kind, nil)
}

func (target *IPPTarget) SendWithAttachments(body, title string, _ NotifyType, attachments []Attachment) error {
	if len(target.printers) == 0 {
		return fmt.Errorf("missing printers")
	}
	client := httpClient()
	if target.local {
		local, err := localCUPSClient()
		if err != nil {
			return err
		}
		defer local.CloseIdleConnections()
		client = local
	}

	type job struct {
		document   []byte
		mime, name string
	}
	var jobs []job
	if body != "" || title != "" {
		name := title
		if name == "" {
			name = "Apprise"
		}
		if target.cups {
			text := body
			if title != "" {
				text = title + "\n\n" + body
			}
			jobs = append(jobs, job{[]byte(strings.ToValidUTF8(text, "?")), "text/plain", name})
		} else {
			jobs = append(jobs, job{printPDF(title, body), "application/pdf", name})
		}
	}
	for _, attachment := range attachments {
		mimeType, name := attachment.MIMEType, attachment.Name
		if mimeType == "" {
			mimeType = "application/octet-stream"
		}
		if name == "" {
			name = "attachment"
		}
		jobs = append(jobs, job{attachment.Data, mimeType, name})
	}
	var outcome sendOutcome
	for printer, path := range target.printers {
		for index, job := range jobs {
			key := fmt.Sprintf("%d:%d", printer, index)
			if target.isDelivered(key) {
				continue
			}
			err := target.print(client, path, job.name, job.mime, job.document)
			outcome.record(err)
			if err != nil {
				break
			}
			target.markDelivered(key)
		}
	}
	return outcome.err()
}

func localCUPSClient() (*http.Client, error) {
	var socket string
	for _, candidate := range cupsSockets {
		if entry, err := os.Stat(candidate); err == nil && entry.Mode()&os.ModeSocket != 0 {
			socket = candidate
			break
		}
	}
	if socket == "" {
		return nil, fmt.Errorf("local CUPS socket unavailable")
	}
	currentHTTPOptionsMu.RLock()
	options := currentHTTPOptions
	currentHTTPOptionsMu.RUnlock()
	dialer := &net.Dialer{Timeout: options.connectTimeout}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, "unix", socket)
		},
		ResponseHeaderTimeout: options.readTimeout,
	}
	client := &http.Client{
		Transport: transport, Timeout: options.connectTimeout + options.readTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return clientWithDeadline(client, options.deadline), nil
}

func (target *IPPTarget) print(client *http.Client, path, name, mimeType string, document []byte) error {
	scheme, protocol := "http", "ipp"
	if target.secure {
		scheme, protocol = "https", "ipps"
	}
	endpoint := url.URL{Scheme: scheme, Host: target.authority, Path: path, RawPath: quoteIPPPath(path)}
	printer := protocol + "://" + target.authority + endpoint.EscapedPath()
	if target.local {
		endpoint.Host = "localhost"
	}
	user := target.user
	if user == "" {
		user = "Apprise"
	}
	name = strings.ToValidUTF8(name, "?")
	if len(name) > 255 {
		name = name[:255]
		for !utf8.ValidString(name) {
			name = name[:len(name)-1]
		}
	}

	// IPP 1.1, Print-Job, request ID 1, operation attributes.
	payload := []byte{1, 1, 0, 2, 0, 0, 0, 1, 1}
	for _, attribute := range []struct {
		tag         byte
		name, value string
	}{
		{0x47, "attributes-charset", "utf-8"},
		{0x48, "attributes-natural-language", "en"},
		{0x45, "printer-uri", printer},
		{0x42, "requesting-user-name", user},
		{0x42, "job-name", name},
		{0x49, "document-format", mimeType},
	} {
		if len(attribute.value) > 65535 {
			return fmt.Errorf("IPP attribute %s exceeds its length limit", attribute.name)
		}
		payload = append(payload, attribute.tag)
		payload = binary.BigEndian.AppendUint16(payload, uint16(len(attribute.name)))
		payload = append(payload, attribute.name...)
		payload = binary.BigEndian.AppendUint16(payload, uint16(len(attribute.value)))
		payload = append(payload, attribute.value...)
	}
	payload = append(payload, 3)
	payload = append(payload, document...)
	headers := map[string]string{"User-Agent": "Apprise", "Content-Type": "application/ipp"}
	if target.user != "" || target.password != "" {
		headers["Authorization"] = basicAuthHeader(target.user, target.password)
	}
	spec := RequestSpec{Method: http.MethodPost, URL: endpoint.String(), Headers: headers, Body: string(payload)}
	request, err := spec.HTTPRequest()
	if err != nil {
		return err
	}
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return &HTTPStatusError{StatusCode: response.StatusCode}
	}
	var header [8]byte
	if _, err := io.ReadFull(response.Body, header[:]); err != nil {
		return fmt.Errorf("invalid IPP reply: %w", err)
	}
	if (header[0] != 1 && header[0] != 2) || binary.BigEndian.Uint32(header[4:]) != 1 {
		return fmt.Errorf("invalid IPP reply header")
	}
	status := binary.BigEndian.Uint16(header[2:4])
	if status >= 0x0100 {
		return fmt.Errorf("IPP printer refused job with status 0x%04x", status)
	}
	reader := bufio.NewReader(response.Body)
	for {
		value, err := reader.ReadByte()
		if err != nil {
			return fmt.Errorf("IPP reply has no end-of-attributes tag: %w", err)
		}
		if value == 3 {
			return nil
		}
	}
}

func quoteIPPPath(path string) string {
	segments := strings.Split(path, "/")
	for index, segment := range segments {
		segments[index] = strings.ReplaceAll(url.QueryEscape(segment), "+", "%20")
	}
	return strings.Join(segments, "/")
}
