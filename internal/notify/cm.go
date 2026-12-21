package notify

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

var cmChannels = map[string]string{
	"sms": "SMS", "rcs": "RCS", "viber": "Viber", "whatsapp": "WhatsApp",
}

type CMTarget struct {
	deliveryTracker
	token, sender        string
	channels, recipients []string
	batchSize            int
}

func NewCMTarget(parsed *ParsedURL) (*CMTarget, error) {
	token := cmp.Or(parsed.Query["token"], parsed.Host)
	if !isUUID(token) {
		return nil, fmt.Errorf("invalid CM.com product token")
	}
	channels := sortedUniqueTargets(parseDelimitedList(strings.ToLower(cmp.Or(parsed.Query["channels"], "sms"))))
	for index, channel := range channels {
		value, ok := cmChannels[channel]
		if !ok {
			return nil, fmt.Errorf("invalid CM.com channel")
		}
		channels[index] = value
	}
	batchSize := 1
	if parseBool(parsed.Query["batch"], false) {
		batchSize = 1000
	}
	sender := cmp.Or(strings.TrimSpace(cmp.Or(parsed.Query["from"], parsed.User)), "Apprise")
	return &CMTarget{token: token, sender: sender, channels: channels, recipients: smsPhoneTargets(parsed, 10, false), batchSize: batchSize}, nil
}

func (target *CMTarget) Send(body, title string, _ NotifyType) error {
	body = mergeTitleBody(title, body)
	if len(target.recipients) == 0 {
		return fmt.Errorf("no CM.com recipients")
	}
	var outcome sendOutcome
	for index := 0; index < len(target.recipients); index += target.batchSize {
		seen := map[string]bool{}
		var recipients []string
		for _, recipient := range target.recipients[index:min(index+target.batchSize, len(target.recipients))] {
			if !target.isDelivered(recipient) && !seen[recipient] {
				recipients = append(recipients, recipient)
				seen[recipient] = true
			}
		}
		if len(recipients) > 0 {
			outcome.record(target.sendBatch(recipients, body))
		}
	}
	return outcome.err()
}

func (target *CMTarget) sendBatch(recipients []string, body string) error {
	numbers := make([]map[string]string, 0, len(recipients))
	for _, recipient := range recipients {
		numbers = append(numbers, map[string]string{"number": "00" + recipient})
	}
	message := map[string]any{
		"allowedChannels":             target.channels,
		"from":                        target.sender,
		"to":                          numbers,
		"body":                        map[string]string{"type": "auto", "content": body},
		"minimumNumberOfMessageParts": 1,
		"maximumNumberOfMessageParts": 8,
	}
	payload, err := json.Marshal(map[string]any{"messages": map[string]any{"msg": []any{message}}})
	if err != nil {
		return err
	}
	spec := RequestSpec{
		Method: http.MethodPost,
		URL:    "https://gw.messaging.cm.com/v1.0/message",
		Headers: map[string]string{
			"User-Agent":        "Apprise",
			"X-CM-PRODUCTTOKEN": target.token,
			"Content-Type":      "application/json",
			"Accept":            "application/json",
		},
		Body: string(payload),
	}
	result, err := sendSMSRequest(spec, http.StatusOK)
	if err != nil {
		return err
	}
	if !hasServiceError(result["errorCode"]) {
		for _, recipient := range recipients {
			target.markDelivered(recipient)
		}
		return nil
	}

	accepted := map[string]bool{}
	responses, _ := result["messages"].([]any)
	for _, response := range responses {
		item, _ := response.(map[string]any)
		if code, ok := item["messageErrorCode"].(float64); ok && code == 0 {
			if number, ok := item["to"].(string); ok {
				accepted[number] = true
			}
		}
	}
	var outcome sendOutcome
	for _, recipient := range recipients {
		if accepted["00"+recipient] {
			target.markDelivered(recipient)
			outcome.record(nil)
		} else {
			outcome.record(fmt.Errorf("CM.com rejected a recipient"))
		}
	}
	return outcome.err()
}
