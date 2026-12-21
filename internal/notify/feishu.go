package notify

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
)

const feishuURL = "https://open.feishu.cn/open-apis/bot/v2/hook/%s/"

var feishuTokenPattern = regexp.MustCompile(`(?i)^[A-Z0-9_-]+$`)

type FeishuTarget struct {
	token  string
	parsed *ParsedURL
}

func NewFeishuTarget(target *ParsedURL) (*FeishuTarget, error) {
	token := target.Host
	if rawToken, ok := target.Query["token"]; ok && rawToken != "" {
		token = rawToken
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, fmt.Errorf("missing token")
	}
	if !feishuTokenPattern.MatchString(token) {
		return nil, fmt.Errorf("invalid token")
	}

	return &FeishuTarget{token: token, parsed: target}, nil
}

func (f *FeishuTarget) BuildRequest(body, title string, notifyType NotifyType) (RequestSpec, error) {
	return buildFeishuWebhookRequest(f.parsed, fmt.Sprintf(feishuURL, f.token), "\r\n", body, title, notifyType)
}

func buildFeishuWebhookRequest(parsed *ParsedURL, endpoint, separator, body, title string, notifyType NotifyType) (RequestSpec, error) {
	message := body
	if title != "" {
		message = title + separator + body
	}

	payload := map[string]any{
		"msg_type": "text",
		"content":  map[string]string{"text": message},
	}
	if parsed != nil && targetNotifyFormat(parsed) == "markdown" {
		if title == "" {
			title = appriseAppDesc
		}
		color := "blue"
		switch notifyType {
		case NotifySuccess:
			color = "green"
		case NotifyWarning:
			color = "orange"
		case NotifyFailure:
			color = "red"
		}
		payload = map[string]any{
			"msg_type": "interactive",
			"card": map[string]any{
				"config": map[string]bool{"wide_screen_mode": true},
				"header": map[string]any{
					"title":    map[string]string{"tag": "plain_text", "content": title},
					"template": color,
				},
				"elements": []any{map[string]any{
					"tag":  "div",
					"text": map[string]string{"tag": "lark_md", "content": body},
				}},
			},
		}
	}

	data, err := json.Marshal(payload)
	if err != nil {
		return RequestSpec{}, err
	}

	return RequestSpec{
		Method: "POST",
		URL:    endpoint,
		Headers: map[string]string{
			"User-Agent":   "Apprise",
			"Accept":       "*/*",
			"Content-Type": "application/json",
		},
		Body: string(data),
	}, nil
}

func (f *FeishuTarget) Send(body, title string, notifyType NotifyType) error {
	spec, err := f.BuildRequest(body, title, notifyType)
	if err != nil {
		return err
	}

	return sendFeishuWebhookRequest(spec)
}

func sendFeishuWebhookRequest(spec RequestSpec) error {
	request, err := spec.HTTPRequest()
	if err != nil {
		return err
	}
	response, err := httpClient().Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return &HTTPStatusError{StatusCode: response.StatusCode}
	}
	var result struct {
		Code int `json:"code"`
	}
	if err := json.NewDecoder(response.Body).Decode(&result); err == nil && result.Code != 0 {
		return fmt.Errorf("webhook declined the notification with code %d", result.Code)
	}
	return nil
}

func init() {
	RegisterSchemaEntryOrdered(91, SchemaEntry{
		"attachment_support": false,
		"category":           "native",
		"details": map[string]any{
			"args": map[string]any{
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
					"supported": []any{"text", "markdown"},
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
				"token": map[string]any{
					"alias_of": "token",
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
					"default":  "feishu",
					"map_to":   "schema",
					"name":     "Schema",
					"private":  false,
					"required": true,
					"type":     "choice:string",
					"values":   []any{"feishu"},
				},
				"token": map[string]any{
					"map_to":   "token",
					"name":     "Token",
					"private":  true,
					"regex":    []any{"^[A-Z0-9_-]+$", "i"},
					"required": true,
					"type":     "string",
				},
			},
		},
		"enabled":   true,
		"protocols": nil,
		"requirements": map[string]any{
			"details":              "",
			"packages_recommended": []any{},
			"packages_required":    []any{},
		},
		"secure_protocols": []string{"feishu"},
		"service_name":     "Feishu",
		"service_url":      "https://open.feishu.cn/",
		"setup_url":        "https://appriseit.com/services/feishu/",
	})
}
