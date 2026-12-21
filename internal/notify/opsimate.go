package notify

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode"
)

type OpsiMateTarget struct {
	key, endpoint, action, dedup, click, severity string
	tags                                          map[string]string
}

func NewOpsiMateTarget(parsed *ParsedURL) (*OpsiMateTarget, error) {
	key := cmp.Or(parsed.Query["apikey"], parsed.Query["token"], parsed.User)
	if key == "" || strings.ContainsAny(key, "\r\n") || strings.TrimLeftFunc(key, unicode.IsSpace) != key {
		return nil, fmt.Errorf("invalid OpsiMate API key")
	}
	host := parsed.Host
	if !isValidHostname(host) {
		return nil, fmt.Errorf("invalid OpsiMate host")
	}
	if parsed.Port != 0 {
		host = net.JoinHostPort(host, strconv.Itoa(parsed.Port))
	} else if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	scheme := "http"
	if parsed.Scheme == "opsimates" {
		scheme = "https"
	}
	prefix := strings.Trim(parsed.Path, "/")
	if decoded, err := url.PathUnescape(prefix); err == nil {
		prefix = decoded
	}
	endpoint := scheme + "://" + host + "/"
	if prefix != "" {
		endpoint += pythonQuotePath(prefix) + "/"
	}
	endpoint += "api/v1/alerts/custom"

	action, err := incidentChoice(parsed.Query["action"], "map", "trigger", "resolve")
	if err != nil {
		return nil, err
	}
	var severity string
	if strings.TrimSpace(parsed.Query["severity"]) != "" {
		severity, err = incidentChoice(parsed.Query["severity"], "info", "warning", "critical")
		if err != nil {
			return nil, err
		}
	}
	return &OpsiMateTarget{
		key: strings.TrimSpace(key), endpoint: endpoint, action: action,
		dedup: strings.TrimSpace(parsed.Query["dedup"]), click: strings.TrimSpace(parsed.Query["click"]),
		severity: severity, tags: parsed.QueryAdd,
	}, nil
}

func (target *OpsiMateTarget) Send(body, title string, kind NotifyType) error {
	name := strings.TrimSpace(title)
	if name == "" {
		line, _, _ := strings.Cut(strings.TrimSpace(body), "\n")
		name = truncateByRunes(strings.TrimSpace(line), 250)
	}
	id := target.dedup
	if id == "" {
		hash := sha256.Sum256([]byte(strings.ToLower(name)))
		id = "apprise-" + hex.EncodeToString(hash[:8])
	}
	tags := map[string]string{"source": "apprise"}
	for key, value := range target.tags {
		tags[key] = value
	}
	payload := map[string]any{"id": id, "alertName": name, "summary": body, "tags": tags}
	if target.action == "resolve" || (target.action == "map" && kind == NotifySuccess) {
		payload["status"] = "resolved"
	} else {
		payload["status"] = "firing"
		payload["severity"] = cmp.Or(target.severity, map[NotifyType]string{NotifyWarning: "warning", NotifyFailure: "critical"}[kind], "info")
	}
	if target.click != "" {
		payload["links"] = []map[string]string{{"label": "Source", "url": target.click}}
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	return sendRequestAccepting(RequestSpec{
		Method: http.MethodPost, URL: target.endpoint, Body: string(data),
		Headers: map[string]string{"User-Agent": "Apprise", "Content-Type": "application/json",
			"Accept": "application/json", "X-Api-Token": target.key},
	}, http.StatusOK, http.StatusCreated, http.StatusAccepted, http.StatusNoContent)
}
