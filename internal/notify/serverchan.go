package notify

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

const (
	serverChanURL    = "https://sctapi.ftqq.com/%s.send"
	serverChanSC3URL = "https://%s.push.ft07.com/send/%s.send"
	serverChanMaxURL = "https://%s.max.ft07.com/%s.send"
)

type ServerChanTarget struct {
	token    string
	endpoint string
}

var (
	// serverChanTokenRe mirrors upstream's token regex for Turbo and SC3 keys.
	serverChanTokenRe = regexp.MustCompile(`(?i)^[a-z0-9-]+$`)
	// serverChanMaxTokenRe matches ServerChan Max SendKeys (strictly case-sensitive).
	serverChanMaxTokenRe = regexp.MustCompile(`^scx-([1-9][0-9]{0,19})-(.+)$`)
	// serverChanSC3TokenRe matches ServerChan3 SendKeys.
	serverChanSC3TokenRe = regexp.MustCompile(`^sctp([0-9]{1,63})t(.+)$`)
)

func resolveServerChanEndpoint(rawToken string) (string, string, error) {
	token := strings.TrimSpace(rawToken)
	if token == "" {
		return "", "", fmt.Errorf("missing token")
	}

	if strings.HasPrefix(token, "scx-") {
		match := serverChanMaxTokenRe.FindStringSubmatch(token)
		if len(match) != 3 || !serverChanTokenRe.MatchString(token) {
			return "", "", fmt.Errorf("invalid serverchan max sendkey format")
		}
		return token, fmt.Sprintf(serverChanMaxURL, match[1], token), nil
	}

	if strings.HasPrefix(token, "sctp") {
		match := serverChanSC3TokenRe.FindStringSubmatch(token)
		if len(match) != 3 || !serverChanTokenRe.MatchString(token) {
			return "", "", fmt.Errorf("invalid serverchan3 sendkey format")
		}
		return token, fmt.Sprintf(serverChanSC3URL, match[1], token), nil
	}

	if !serverChanTokenRe.MatchString(token) {
		return "", "", fmt.Errorf("invalid serverchan api token")
	}

	return token, fmt.Sprintf(serverChanURL, token), nil
}

func NewServerChanTarget(target *ParsedURL) (*ServerChanTarget, error) {
	if target == nil {
		return nil, fmt.Errorf("missing target")
	}

	rawToken := strings.TrimSpace(target.Host)
	if rawToken == "" {
		segments := splitPath(target.Path)
		if len(segments) > 0 {
			rawToken = segments[0]
		}
	}
	if queryToken, ok := target.Query["token"]; ok && strings.TrimSpace(queryToken) != "" {
		rawToken = queryToken
	}

	token, endpoint, err := resolveServerChanEndpoint(rawToken)
	if err != nil {
		return nil, err
	}

	return &ServerChanTarget{
		token:    token,
		endpoint: endpoint,
	}, nil
}

func (s *ServerChanTarget) BuildRequest(body, title string, notifyType NotifyType) (RequestSpec, error) {
	endpoint := s.endpoint
	if endpoint == "" {
		var err error
		_, endpoint, err = resolveServerChanEndpoint(s.token)
		if err != nil {
			return RequestSpec{}, err
		}
	}

	values := url.Values{}
	values.Set("title", title)
	values.Set("desp", body)

	_ = notifyType

	headers := map[string]string{
		"Accept":       "*/*",
		"Content-Type": "application/x-www-form-urlencoded",
	}

	return RequestSpec{
		Method:  "POST",
		URL:     endpoint,
		Headers: headers,
		Body:    values.Encode(),
	}, nil
}

func (s *ServerChanTarget) Send(body, title string, notifyType NotifyType) error {
	spec, err := s.BuildRequest(body, title, notifyType)
	if err != nil {
		return err
	}

	request, err := spec.HTTPRequest()
	if err != nil {
		return fmt.Errorf("invalid ServerChan request")
	}
	response, err := httpClient().Do(request)
	if err != nil {
		return fmt.Errorf("ServerChan request failed")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return &HTTPStatusError{StatusCode: response.StatusCode}
	}
	var result struct {
		Code *int `json:"code"`
	}
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil || result.Code == nil || *result.Code != 0 {
		return fmt.Errorf("ServerChan did not acknowledge delivery")
	}
	return nil
}

func init() {
	RegisterSchemaEntryOrdered(60, SchemaEntry{
		"service_name":       "ServerChan",
		"service_url":        "https://sct.ftqq.com/",
		"setup_url":          "https://appriseit.com/services/serverchan/",
		"attachment_support": false,
		"category":           "native",
		"enabled":            true,
		"protocols":          []string(nil),
		"secure_protocols":   []string{"schan"},
		"requirements": map[string]any{
			"details":              "",
			"packages_recommended": []string{},
			"packages_required":    []string{},
		},
		"details": map[string]any{
			"args": map[string]any{
				"token": map[string]any{"alias_of": "token"},
				"cto": map[string]any{
					"default":  4,
					"map_to":   "cto",
					"name":     "Socket Connect Timeout",
					"private":  false,
					"required": false,
					"type":     "float",
				},
				"emojis": map[string]any{
					"default":  false,
					"map_to":   "emojis",
					"name":     "Interpret Emojis",
					"private":  false,
					"required": false,
					"type":     "bool",
				},
				"format": map[string]any{
					"default":   "text",
					"map_to":    "format",
					"name":      "Notify Format",
					"private":   false,
					"required":  false,
					"supported": []any{"text"},
					"type":      "choice:string",
					"values":    []any{"html", "markdown", "text"},
				},
				"optional": map[string]any{
					"default":  false,
					"map_to":   "optional",
					"name":     "Optional Service",
					"private":  false,
					"required": false,
					"type":     "bool",
				},
				"overflow": map[string]any{
					"default":  "upstream",
					"map_to":   "overflow",
					"name":     "Overflow Mode",
					"private":  false,
					"required": false,
					"type":     "choice:string",
					"values":   []any{"split", "truncate", "upstream"},
				},
				"redirect": map[string]any{
					"default":  true,
					"map_to":   "redirect",
					"name":     "Follow Redirects",
					"private":  false,
					"required": false,
					"type":     "bool",
				},
				"retry": map[string]any{
					"default":  0,
					"map_to":   "retry",
					"max":      10,
					"min":      0,
					"name":     "Service Retry",
					"private":  false,
					"required": false,
					"type":     "int",
				},
				"rto": map[string]any{
					"default":  4,
					"map_to":   "rto",
					"name":     "Socket Read Timeout",
					"private":  false,
					"required": false,
					"type":     "float",
				},
				"store": map[string]any{
					"default":  true,
					"map_to":   "store",
					"name":     "Persistent Storage",
					"private":  false,
					"required": false,
					"type":     "bool",
				},
				"tz": map[string]any{
					"default":  nil,
					"map_to":   "tz",
					"name":     "Timezone",
					"private":  false,
					"required": false,
					"type":     "string",
				},
				"verify": map[string]any{
					"default":  true,
					"map_to":   "verify",
					"name":     "Verify SSL",
					"private":  false,
					"required": false,
					"type":     "bool",
				},
				"wait": map[string]any{
					"default":  0,
					"map_to":   "wait",
					"max":      20,
					"min":      0,
					"name":     "Inter-Retry Wait",
					"private":  false,
					"required": false,
					"type":     "float",
				},
			},
			"kwargs":    map[string]any{},
			"templates": []any{"{schema}://{token}"},
			"tokens": map[string]any{
				"schema": map[string]any{
					"default":  "schan",
					"map_to":   "schema",
					"name":     "Schema",
					"private":  false,
					"required": true,
					"type":     "choice:string",
					"values":   []any{"schan"},
				},
				"token": map[string]any{
					"map_to":   "token",
					"name":     "Token",
					"private":  true,
					"regex":    []any{"^[a-z0-9-]+$", "i"},
					"required": true,
					"type":     "string",
				},
			},
		},
	})
}
