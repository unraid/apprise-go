package notify

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"unicode"
)

type InfobipTarget struct {
	deliveryTracker
	apiKey, host, source string
	targets              []string
}

func NewInfobipTarget(parsed *ParsedURL) (*InfobipTarget, error) {
	key := strings.TrimSpace(cmp.Or(parsed.Query["key"], parsed.User))
	host := strings.TrimSpace(parsed.Host)
	if key == "" || strings.ContainsFunc(key, unicode.IsSpace) {
		return nil, fmt.Errorf("invalid Infobip API key")
	}
	if !isValidHostname(host) {
		return nil, fmt.Errorf("invalid Infobip base URL")
	}
	if !strings.Contains(host, ".") {
		host += ".api.infobip.com"
	}

	var recipients []string
	for _, raw := range append(splitPath(parsed.Path), parseDelimitedList(parsed.Query["to"])...) {
		if number, ok := normalizePhone(raw); ok {
			recipients = append(recipients, number)
		}
	}
	return &InfobipTarget{apiKey: key, host: host, source: strings.TrimSpace(parsed.Query["from"]), targets: recipients}, nil
}

func (target *InfobipTarget) Send(body, title string, _ NotifyType) error {
	body = mergeTitleBody(title, body)
	if len(target.targets) == 0 {
		return fmt.Errorf("no Infobip recipients")
	}

	var outcome sendOutcome
	for _, recipient := range target.targets {
		if target.isDelivered(recipient) {
			continue
		}
		err := target.sendMessage(recipient, body)
		outcome.record(err)
		if err == nil {
			target.markDelivered(recipient)
		}
	}
	return outcome.err()
}

func (target *InfobipTarget) sendMessage(recipient, body string) error {
	message := struct {
		Destinations []map[string]string `json:"destinations"`
		Content      map[string]string   `json:"content"`
		Sender       string              `json:"sender,omitempty"`
	}{
		Destinations: []map[string]string{{"to": recipient}},
		Content:      map[string]string{"text": body},
		Sender:       target.source,
	}
	payload, err := json.Marshal(map[string]any{"messages": []any{message}})
	if err != nil {
		return err
	}
	spec := RequestSpec{
		Method: http.MethodPost,
		URL:    "https://" + target.host + "/sms/3/messages",
		Headers: map[string]string{
			"User-Agent":    "Apprise",
			"Authorization": "App " + target.apiKey,
			"Content-Type":  "application/json",
			"Accept":        "application/json",
		},
		Body: string(payload),
	}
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
		Messages []struct {
			Status struct {
				GroupName string `json:"groupName"`
			} `json:"status"`
		} `json:"messages"`
	}
	if json.NewDecoder(response.Body).Decode(&result) == nil {
		for _, message := range result.Messages {
			switch message.Status.GroupName {
			case "UNDELIVERABLE", "EXPIRED", "REJECTED":
				return fmt.Errorf("message failed on Infobip: %s", message.Status.GroupName)
			}
		}
	}
	return nil
}
