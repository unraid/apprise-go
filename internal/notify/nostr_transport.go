package notify

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"fiatjaf.com/nostr"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

const nostrResponseLimit = 1 << 20
const nostrURLLimit = 2048

var nostrNonPublicRanges = []netip.Prefix{
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("100::/64"),
	netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("3fff::/20"),
	netip.MustParsePrefix("fec0::/10"),
}

func nostrPublicAddress(address netip.Addr) bool {
	address = address.Unmap()
	if !address.IsGlobalUnicast() || address.IsPrivate() || address.Zone() != "" {
		return false
	}
	for _, network := range nostrNonPublicRanges {
		if network.Contains(address) {
			return false
		}
	}
	return true
}

func nostrPublicDial(ctx context.Context, network, address string, timeout time.Duration) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	addresses, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil || len(addresses) == 0 {
		return nil, fmt.Errorf("could not resolve Nostr public endpoint")
	}
	for _, ip := range addresses {
		if !nostrPublicAddress(ip) {
			return nil, fmt.Errorf("discovered Nostr endpoint resolved to a non-public address")
		}
	}
	dialer := net.Dialer{Timeout: timeout}
	for _, ip := range addresses {
		// Use the resolved address directly. The HTTP transport still uses
		// the original hostname for TLS and the Host header.
		conn, dialErr := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if dialErr == nil {
			return conn, nil
		}
	}
	return nil, fmt.Errorf("could not connect to Nostr public endpoint")
}

func (target *nostrTarget) networkContext() (context.Context, context.CancelFunc) {
	timeout := target.readTimeout
	if deadline := currentNotificationDeadline(); !deadline.IsZero() {
		if remaining := time.Until(deadline); remaining < timeout {
			timeout = remaining
		}
	}
	return context.WithTimeout(context.Background(), timeout)
}

func (target *nostrTarget) networkClient(publicOnly, redirects bool) *http.Client {
	dialer := &net.Dialer{Timeout: target.connectTimeout}
	transport := &http.Transport{
		DialContext:           dialer.DialContext,
		TLSHandshakeTimeout:   target.connectTimeout,
		ResponseHeaderTimeout: target.readTimeout,
		DisableKeepAlives:     true,
		// TLS verification can be disabled only for an explicitly
		// configured endpoint, never for one advertised by another user.
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: !target.verify && !publicOnly}, //nolint:gosec // explicit per-target verify=no
	}
	if publicOnly {
		transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
			return nostrPublicDial(ctx, network, address, target.connectTimeout)
		}
	}
	return &http.Client{
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if !redirects || len(via) >= 10 || req.URL.Scheme != via[0].URL.Scheme || req.URL.Host != via[0].URL.Host {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}
}

func nostrEndpoint(value string, schemes ...string) (*url.URL, error) {
	if len(value) > nostrURLLimit {
		return nil, fmt.Errorf("overlong Nostr endpoint")
	}
	for _, char := range value {
		if char <= ' ' || char == 127 {
			return nil, fmt.Errorf("invalid whitespace in Nostr endpoint")
		}
	}
	endpoint, err := url.Parse(value)
	if err != nil || endpoint.User != nil || endpoint.Fragment != "" || endpoint.Hostname() == "" || endpoint.Opaque != "" {
		return nil, fmt.Errorf("invalid Nostr endpoint")
	}
	if endpoint.Port() != "" {
		port, parseErr := net.LookupPort("tcp", endpoint.Port())
		if parseErr != nil || port == 0 {
			return nil, fmt.Errorf("invalid Nostr endpoint port")
		}
	}
	if !isValidHostname(endpoint.Hostname()) && net.ParseIP(endpoint.Hostname()) == nil {
		return nil, fmt.Errorf("invalid Nostr endpoint host")
	}
	for _, scheme := range schemes {
		if strings.EqualFold(endpoint.Scheme, scheme) {
			endpoint.Scheme = scheme
			return endpoint, nil
		}
	}
	return nil, fmt.Errorf("unsupported Nostr endpoint protocol")
}

type nostrConnection struct {
	ws        *websocket.Conn
	url       string
	challenge string
	target    *nostrTarget
}

func (target *nostrTarget) connectRelay(ctx context.Context, relay string, publicOnly bool) (*nostrConnection, error) {
	httpHeaders := make(http.Header)
	httpHeaders.Set("User-Agent", "Apprise")
	// Relays are either explicitly configured or public-only addresses
	// obtained from a verified recipient inbox event.
	// websocket.Dial owns the response body, including a failed handshake.
	//nolint:bodyclose // closing the handshake body can close the upgraded WebSocket
	conn, _, err := websocket.Dial(ctx, relay, &websocket.DialOptions{
		HTTPClient: target.networkClient(publicOnly, false), HTTPHeader: httpHeaders,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to connect to Nostr relay")
	}
	conn.SetReadLimit(nostrResponseLimit)
	return &nostrConnection{ws: conn, url: relay, target: target}, nil
}

func (connection *nostrConnection) read(ctx context.Context) ([]json.RawMessage, error) {
	for {
		var message []json.RawMessage
		if err := wsjson.Read(ctx, connection.ws, &message); err != nil {
			return nil, err
		}
		if len(message) < 2 {
			continue
		}
		if nostrJSONString(message[0]) == "AUTH" {
			connection.challenge = nostrJSONString(message[1])
			continue
		}
		return message, nil
	}
}

func nostrJSONString(value json.RawMessage) string {
	var text string
	_ = json.Unmarshal(value, &text)
	return text
}

func (connection *nostrConnection) waitOK(ctx context.Context, id string) (bool, string, error) {
	for {
		message, err := connection.read(ctx)
		if err != nil {
			return false, "", err
		}
		if len(message) < 3 || nostrJSONString(message[0]) != "OK" || nostrJSONString(message[1]) != id {
			continue
		}
		var accepted bool
		_ = json.Unmarshal(message[2], &accepted)
		var reason string
		if len(message) > 3 {
			reason = nostrJSONString(message[3])
		}
		return accepted, reason, nil
	}
}

func (connection *nostrConnection) authenticate(ctx context.Context) bool {
	challenge := connection.challenge
	connection.challenge = ""
	if challenge == "" {
		return false
	}
	event, err := connection.target.sign(22242, "", nostr.Tags{{"relay", connection.url}, {"challenge", challenge}})
	if err != nil || wsjson.Write(ctx, connection.ws, []any{"AUTH", event}) != nil {
		return false
	}
	accepted, _, err := connection.waitOK(ctx, event.ID.Hex())
	return accepted && err == nil
}

func (connection *nostrConnection) publish(ctx context.Context, event nostr.Event) bool {
	for attempt := range 2 {
		if err := wsjson.Write(ctx, connection.ws, []any{"EVENT", event}); err != nil {
			return false
		}
		accepted, reason, err := connection.waitOK(ctx, event.ID.Hex())
		if accepted {
			return true
		}
		if err != nil || attempt == 1 || !strings.HasPrefix(reason, "auth-required") || !connection.authenticate(ctx) {
			return false
		}
	}
	return false
}

func (connection *nostrConnection) query(ctx context.Context, id string, kind nostr.Kind, author nostr.PubKey) (*nostr.Event, error) {
	filter := map[string]any{"kinds": []nostr.Kind{kind}, "authors": []string{author.Hex()}, "limit": 1}
	for attempt := range 2 {
		if err := wsjson.Write(ctx, connection.ws, []any{"REQ", id, filter}); err != nil {
			return nil, err
		}
		for {
			message, err := connection.read(ctx)
			if err != nil {
				return nil, err
			}
			if nostrJSONString(message[1]) != id {
				continue
			}
			switch nostrJSONString(message[0]) {
			case "EVENT":
				if len(message) < 3 {
					continue
				}
				var event nostr.Event
				if json.Unmarshal(message[2], &event) == nil && event.Kind == kind && event.PubKey == author && event.CheckID() && event.VerifySignature() {
					_ = wsjson.Write(ctx, connection.ws, []any{"CLOSE", id})
					return &event, nil
				}
			case "EOSE":
				_ = wsjson.Write(ctx, connection.ws, []any{"CLOSE", id})
				return nil, nil
			case "CLOSED":
				if attempt == 0 && len(message) > 2 && strings.HasPrefix(nostrJSONString(message[2]), "auth-required") && connection.authenticate(ctx) {
					break
				}
				return nil, fmt.Errorf("subscription closed by Nostr relay")
			default:
				continue
			}
			break
		}
	}
	return nil, fmt.Errorf("failed to authenticate to Nostr relay")
}
