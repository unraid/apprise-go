package notify

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

type GupshupTarget struct {
	deliveryTracker
	app, key, sender, template string
	params                     []gupshupParameter
	recipients                 []string
}

type gupshupParameter struct {
	position    int
	kind, value string
}

func NewGupshupTarget(parsed *ParsedURL) (*GupshupTarget, error) {
	app := strings.TrimSpace(cmp.Or(parsed.Query["app"], parsed.User))
	key := strings.TrimSpace(cmp.Or(parsed.Query["key"], parsed.Password))
	from := cmp.Or(parsed.Query["source"], parsed.Query["from"], parsed.Host)
	sender, ok := normalizePhone(from)
	if app == "" || key == "" || !ok || strings.ContainsAny(key, "\r\n") {
		return nil, fmt.Errorf("missing Gupshup app, API key or sender number")
	}
	seen := map[int]bool{}
	var params []gupshupParameter
	for label, value := range parsed.QueryPayload {
		label = strings.ToLower(strings.TrimSpace(label))
		kind := "text"
		if label == "body" || label == "type" {
			kind, label = label, strings.TrimSpace(value)
		}
		index, err := strconv.Atoi(label)
		if err != nil || index <= 0 || strings.HasPrefix(label, "+") || strings.HasPrefix(label, "0") || seen[index] {
			return nil, fmt.Errorf("invalid Gupshup template placeholder")
		}
		params = append(params, gupshupParameter{index, kind, value})
		seen[index] = true
	}
	slices.SortFunc(params, func(a, b gupshupParameter) int { return cmp.Compare(a.position, b.position) })
	return &GupshupTarget{app: app, key: key, sender: sender, template: strings.TrimSpace(parsed.Query["template"]), params: params, recipients: smsPhoneTargets(parsed, 10, false)}, nil
}

func (target *GupshupTarget) Send(body, title string, notifyType NotifyType) error {
	body = mergeTitleBody(title, body)
	fields := url.Values{"source": {target.sender}, "src.name": {target.app}}
	endpoint := "https://api.gupshup.io/wa/api/v1/msg"
	if target.template != "" {
		endpoint = "https://api.gupshup.io/wa/api/v1/template/msg"
		params := make([]string, 0, len(target.params))
		for _, param := range target.params {
			switch param.kind {
			case "body":
				params = append(params, body)
			case "type":
				params = append(params, string(notifyType))
			default:
				params = append(params, param.value)
			}
		}
		data, err := json.Marshal(struct {
			ID     string   `json:"id"`
			Params []string `json:"params"`
		}{target.template, params})
		if err != nil {
			return err
		}
		fields.Set("template", addJSONSpaces(data))
	} else {
		data, err := json.Marshal(struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}{"text", body})
		if err != nil {
			return err
		}
		fields.Set("channel", "whatsapp")
		fields.Set("message", addJSONSpaces(data))
	}
	return sendSMSRecipients(&target.deliveryTracker, target.recipients, "Gupshup", func(recipient string) error {
		fields.Set("destination", recipient)
		spec := RequestSpec{
			Method: http.MethodPost,
			URL:    endpoint,
			Headers: map[string]string{
				"User-Agent":   "Apprise",
				"apikey":       target.key,
				"Content-Type": "application/x-www-form-urlencoded",
				"Accept":       "application/json",
			},
			Body: fields.Encode(),
		}
		result, err := sendSMSRequest(spec, 0)
		if err == nil && result["status"] == "error" {
			return fmt.Errorf("message rejected by Gupshup")
		}
		return err
	})
}
