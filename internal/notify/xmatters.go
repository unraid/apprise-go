package notify

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

var xMattersIntegrationID = regexp.MustCompile(`(?i)^[a-z0-9][a-z0-9-]*$`)

type XMattersTarget struct {
	endpoint, authorization string
	recipients              []string
}

func NewXMattersTarget(parsed *ParsedURL) (*XMattersTarget, error) {
	entries := splitPath(parsed.Path)
	if len(entries) == 0 || !xMattersIntegrationID.MatchString(entries[0]) {
		return nil, fmt.Errorf("invalid xMatters integration ID")
	}
	host := parsed.Host
	if !isValidHostname(host) {
		return nil, fmt.Errorf("invalid xMatters host")
	}
	if !strings.Contains(host, ".") {
		host += ".xmatters.com"
	}
	if parsed.HasPort {
		host = net.JoinHostPort(host, strconv.Itoa(parsed.Port))
	}

	endpoint := url.URL{
		Scheme: "https", Host: host,
		Path: "/api/integration/1/functions/" + entries[0] + "/triggers",
	}
	authorization := ""
	if parsed.User != "" && parsed.Password != "" {
		authorization = basicAuthHeader(parsed.User, parsed.Password)
	} else {
		key := parsed.Query["apikey"]
		if key == "" && parsed.Password == "" {
			key = parsed.User
		}
		if key == "" || strings.HasPrefix(key, " ") {
			return nil, fmt.Errorf("xMatters credentials are required")
		}
		query := url.Values{"apiKey": {strings.TrimSpace(key)}}
		endpoint.RawQuery = query.Encode()
	}
	recipients := append([]string(nil), entries[1:]...)
	for _, name := range []string{"to", "recipients"} {
		recipients = append(recipients, strings.FieldsFunc(parsed.Query[name], func(char rune) bool {
			return strings.ContainsRune("/,;|", char)
		})...)
	}
	return &XMattersTarget{endpoint.String(), authorization, sortedUniqueTargets(recipients)}, nil
}

func (target *XMattersTarget) Send(body, title string, _ NotifyType) error {
	if title == "" {
		title = truncateByRunes(body, 250)
	}
	payload := map[string]string{"summary": title, "message": body}
	if len(target.recipients) > 0 {
		payload["recipients"] = strings.Join(target.recipients, ",")
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	headers := map[string]string{"User-Agent": "Apprise", "Content-Type": "application/json"}
	if target.authorization != "" {
		headers["Authorization"] = target.authorization
	}
	return sendRequestAccepting(RequestSpec{
		Method: http.MethodPost, URL: target.endpoint, Headers: headers, Body: string(data),
	}, http.StatusOK, http.StatusCreated, http.StatusAccepted)
}
