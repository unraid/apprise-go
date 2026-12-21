package notify

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const pushplusURL = "https://www.pushplus.plus/send"
const pushplusBatchURL = "https://www.pushplus.plus/batchSend"

var pushplusChannels = []string{"wechat", "app", "extension", "webhook", "clawbot", "cmcc", "cp", "mail", "sms", "qq", "voice"}
var pushplusTemplates = []string{"json", "cloudMonitor", "jenkins", "route", "pay"}
var pushplusTokenPattern = regexp.MustCompile(`(?i)^[a-z0-9_-]{32,64}$`)
var pushplusTargetPattern = regexp.MustCompile(`(?i)^[a-z0-9_-]{1,50}$`)

// pushplusFormatTemplates maps an Apprise notify format onto the server side
// rendering hint PushPlus expects.
var pushplusFormatTemplates = map[string]string{
	"html":     "html",
	"markdown": "markdown",
	"text":     "txt",
}

type PushplusTarget struct {
	deliveryTracker
	token    string
	topics   []string
	friends  []string
	channel  string
	option   string
	callback string
	template string
}

func NewPushplusTarget(target *ParsedURL) (*PushplusTarget, error) {
	token := strings.TrimSpace(cmp.Or(target.Query["token"], target.Host))
	if !pushplusTokenPattern.MatchString(token) {
		return nil, fmt.Errorf("invalid PushPlus token")
	}

	entries := splitPath(target.Path)
	for _, key := range []string{"to", "topic"} {
		entries = append(entries, parseDelimitedList(target.Query[key])...)
	}

	result := &PushplusTarget{
		token:    token,
		option:   strings.TrimSpace(cmp.Or(target.Query["option"], target.Query["webhook"], target.Query["name"], target.User)),
		callback: strings.TrimSpace(cmp.Or(target.Query["callback"], target.Query["callbackurl"])),
		template: cmp.Or(pushplusFormatTemplates[normalizeNotifyFormat(targetNotifyFormat(target))], "html"),
	}
	for _, entry := range sortedUniqueTargets(entries) {
		name := strings.TrimSpace(strings.TrimLeft(entry, "#@"))
		if !pushplusTargetPattern.MatchString(name) {
			continue
		}
		if strings.HasPrefix(entry, "@") {
			result.friends = append(result.friends, name)
		} else {
			result.topics = append(result.topics, name)
		}
	}

	channels := parseDelimitedList(strings.ToLower(cmp.Or(target.Query["channel"], target.Query["mode"])))
	if len(channels) == 0 {
		channel := "wechat"
		if target.User != "" {
			channel = "webhook"
		} else if strings.EqualFold(target.Scheme, "wecom") {
			channel = "cp"
		}
		channels = []string{channel}
	}
	for index, channel := range channels {
		if channel == "wecom" {
			channel = "cp"
			channels[index] = channel
		}
		if !slices.Contains(pushplusChannels, channel) {
			return nil, fmt.Errorf("invalid PushPlus channel")
		}
	}
	result.channel = strings.Join(channels, ",")

	if raw := strings.TrimSpace(target.Query["template"]); raw != "" {
		index := slices.IndexFunc(pushplusTemplates, func(template string) bool {
			return strings.EqualFold(template, raw)
		})
		if index < 0 {
			return nil, fmt.Errorf("invalid PushPlus template")
		}
		result.template = pushplusTemplates[index]
	}
	return result, nil
}

func (p *PushplusTarget) BuildRequest(body, title string, _ NotifyType) (RequestSpec, error) {
	specs, err := p.buildRequests(body, title)
	if err != nil {
		return RequestSpec{}, err
	}
	return specs[0], nil
}

func (p *PushplusTarget) Send(body, title string, _ NotifyType) error {
	specs, err := p.buildRequests(body, title)
	if err != nil {
		return err
	}
	var outcome sendOutcome
	for index, spec := range specs {
		identity := strconv.Itoa(index)
		if p.isDelivered(identity) {
			continue
		}
		if err := sendPushplusRequest(spec); err != nil {
			outcome.record(err)
			continue
		}
		p.markDelivered(identity)
	}
	return outcome.err()
}

func sendPushplusRequest(spec RequestSpec) error {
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
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil || result.Code != 200 {
		return fmt.Errorf("PushPlus did not acknowledge delivery")
	}
	return nil
}

func (p *PushplusTarget) buildRequests(body, title string) ([]RequestSpec, error) {
	endpoint := pushplusURL
	if strings.Contains(p.channel, ",") {
		endpoint = pushplusBatchURL
	}
	headers := map[string]string{
		"User-Agent":   "Apprise",
		"Accept":       "*/*",
		"Content-Type": "application/json",
	}
	base := map[string]string{
		"token":    p.token,
		"title":    cmp.Or(title, body),
		"content":  body,
		"template": p.template,
		"channel":  p.channel,
	}
	if p.option != "" {
		base["option"] = p.option
		if p.channel == "webhook" {
			base["webhook"] = p.option
		}
	}
	if p.callback != "" {
		base["callbackUrl"] = p.callback
	}

	var specs []RequestSpec
	add := func(payload map[string]string) error {
		data, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		specs = append(specs, RequestSpec{Method: http.MethodPost, URL: endpoint, Headers: headers, Body: string(data)})
		return nil
	}
	for _, topic := range p.topics {
		payload := maps.Clone(base)
		payload["topic"] = topic
		if err := add(payload); err != nil {
			return nil, err
		}
	}
	for batch := range slices.Chunk(p.friends, 10) {
		payload := maps.Clone(base)
		payload["to"] = strings.Join(batch, ",")
		if err := add(payload); err != nil {
			return nil, err
		}
	}
	if len(specs) == 0 {
		if err := add(base); err != nil {
			return nil, err
		}
	}
	return specs, nil
}

func init() {
	RegisterSchemaEntryOrdered(69, SchemaEntry{
		"attachment_support": false,
		"category":           "native",
		"details": map[string]any{
			"args": map[string]any{
				"callback":    map[string]any{"map_to": "callback_url", "name": "Callback URL", "private": false, "required": false, "type": "string"},
				"callbackurl": map[string]any{"alias_of": "callback"},
				"option":      map[string]any{"map_to": "option", "name": "Channel Option", "private": false, "required": false, "type": "string"},
				"template":    map[string]any{"map_to": "template", "name": "Template", "private": false, "required": false, "type": "choice:string", "values": []any{"json", "cloudMonitor", "jenkins", "route", "pay"}},
				"webhook":     map[string]any{"alias_of": "name"},
				"channel":     map[string]any{"default": "wechat", "delim": []any{",", " "}, "group": []any{}, "map_to": "channel", "name": "Channel", "private": false, "required": false, "type": "list:string", "values": []any{"wechat", "app", "extension", "webhook", "clawbot", "cmcc", "qq", "cp", "mail", "sms", "voice"}},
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
					"default":   "html",
					"map_to":    "format",
					"name":      "Notify Format",
					"private":   false,
					"required":  false,
					"supported": []any{"html"},
					"type":      "choice:string",
					"values":    []any{"html", "markdown", "text"},
				},
				"mode": map[string]any{
					"alias_of": "channel",
				},
				"name": map[string]any{
					"map_to":   "webhook",
					"name":     "Webhook Name",
					"private":  false,
					"required": false,
					"type":     "string",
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
				"to": map[string]any{
					"alias_of": "targets",
					"delim":    []any{",", " "},
				},
				"token": map[string]any{
					"alias_of": "token",
				},
				"topic": map[string]any{
					"alias_of": "targets",
					"delim":    []any{",", " "},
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
			"templates": []any{"{schema}://{token}", "{schema}://{token}/{targets}"},
			"tokens": map[string]any{
				"target_topic": map[string]any{"map_to": "targets", "name": "Target Topic", "prefix": "#", "private": false, "required": false, "type": "string"},
				"target_user":  map[string]any{"map_to": "targets", "name": "Target User", "prefix": "@", "private": false, "required": false, "type": "string"},
				"schema": map[string]any{
					"map_to":   "schema",
					"name":     "Schema",
					"private":  false,
					"required": true,
					"type":     "choice:string",
					"values":   []any{"pushplus", "wecom"},
				},
				"targets": map[string]any{"delim": []any{"/"}, "group": []any{"target_topic", "target_user"}, "map_to": "targets", "name": "Targets", "private": false, "required": false, "type": "list:string"},
				"token": map[string]any{
					"map_to":   "token",
					"name":     "User Token",
					"private":  true,
					"regex":    []any{"^[a-z0-9_-]{32,64}$", "i"},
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
		"secure_protocols": []string{"pushplus", "wecom"},
		"service_name":     "Pushplus",
		"service_url":      "https://www.pushplus.plus/",
		"setup_url":        "https://appriseit.com/services/pushplus/",
	})
}
