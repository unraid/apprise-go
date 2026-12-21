package notify

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"unicode"
)

type NotiflyTarget struct {
	deliveryTracker
	apiKey, workflow string
	targets          []string
	extras           map[string]string
}

func NewNotiflyTarget(parsed *ParsedURL) (*NotiflyTarget, error) {
	segments := splitPath(parsed.Path)
	if parsed.Host == "" || strings.TrimLeftFunc(parsed.Host, unicode.IsSpace) != parsed.Host || strings.ContainsAny(parsed.Host, "\r\n") {
		return nil, fmt.Errorf("invalid Notifly API key")
	}
	if len(segments) == 0 {
		return nil, fmt.Errorf("missing Notifly workflow")
	}
	recipients := append(segments[1:], parsed.Query["to"])
	var targets []string
	for _, recipient := range recipients {
		targets = append(targets, strings.FieldsFunc(recipient, func(char rune) bool {
			return unicode.IsSpace(char) || strings.ContainsRune("/,;|", char)
		})...)
	}
	return &NotiflyTarget{
		apiKey: parsed.Host, workflow: segments[0],
		targets: sortedUniqueTargets(targets), extras: parsed.QueryPayload,
	}, nil
}

func (target *NotiflyTarget) Send(body, title string, notifyType NotifyType) error {
	if len(target.targets) == 0 {
		return fmt.Errorf("no Notifly subscribers")
	}
	payload := map[string]string{"title": title, "body": body, "type": string(notifyType)}
	for key, value := range target.extras {
		payload[key] = value
	}

	var outcome sendOutcome
	for _, subscriber := range target.targets {
		if target.isDelivered(subscriber) {
			continue
		}
		err := target.sendSubscriber(subscriber, payload)
		outcome.record(err)
		if err == nil {
			target.markDelivered(subscriber)
		}
	}
	return outcome.err()
}

func (target *NotiflyTarget) sendSubscriber(subscriber string, payload map[string]string) error {
	body, err := json.Marshal(map[string]any{
		"name":    target.workflow,
		"to":      map[string]string{"subscriberId": subscriber},
		"payload": payload,
	})
	if err != nil {
		return err
	}
	key := target.recall(subscriber)
	if key == "" {
		key = newUUIDv4()
		target.remember(subscriber, key)
	}
	spec := RequestSpec{
		Method: http.MethodPost,
		URL:    "https://api.notifly.io/v1/events/trigger",
		Headers: map[string]string{
			"User-Agent":      "Apprise",
			"Accept":          "application/json",
			"Content-Type":    "application/json",
			"Authorization":   "ApiKey " + target.apiKey,
			"Idempotency-Key": key,
		},
		Body: string(body),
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
	if response.StatusCode != http.StatusOK && response.StatusCode != http.StatusCreated {
		return &HTTPStatusError{StatusCode: response.StatusCode}
	}
	content, err := io.ReadAll(response.Body)
	if err != nil {
		return fmt.Errorf("read Notifly delivery response: %w", err)
	}
	var result struct {
		Data map[string]any `json:"data"`
	}
	if json.Unmarshal(content, &result) == nil && result.Data != nil {
		if result.Data["acknowledged"] != true || result.Data["status"] != "processed" {
			return fmt.Errorf("notifly workflow was not processed")
		}
	}
	return nil
}
