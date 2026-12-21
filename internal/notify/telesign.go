package notify

import (
	"cmp"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

type TelesignTarget struct {
	deliveryTracker
	user, key, sender, messageType string
	recipients                     []string
}

func NewTelesignTarget(parsed *ParsedURL) (*TelesignTarget, error) {
	user := strings.TrimSpace(parsed.User)
	key := strings.TrimSpace(cmp.Or(parsed.Query["key"], parsed.Password))
	if user == "" || key == "" {
		return nil, fmt.Errorf("missing Telesign customer ID or API key")
	}
	messageType := strings.ToUpper(strings.TrimSpace(cmp.Or(parsed.Query["type"], "ARN")))
	switch messageType {
	case "ARN", "OTP", "MKT":
	default:
		return nil, fmt.Errorf("invalid Telesign message type")
	}
	path := append([]string{parsed.Host}, splitPath(parsed.Path)...)
	return &TelesignTarget{
		user: user, key: key, sender: strings.TrimSpace(parsed.Query["from"]), messageType: messageType,
		recipients: smsPhones(append(path, parsed.Query["to"]), 10, false),
	}, nil
}

func (target *TelesignTarget) Send(body, title string, _ NotifyType) error {
	body = mergeTitleBody(title, body)
	return sendSMSRecipients(&target.deliveryTracker, target.recipients, "Telesign", func(recipient string) error {
		fields := url.Values{"phone_number": {recipient}, "message": {body}, "message_type": {target.messageType}}
		if target.sender != "" {
			fields.Set("sender_id", target.sender)
		}
		spec := RequestSpec{
			Method: http.MethodPost,
			URL:    "https://rest-ww.telesign.com/v1/messaging",
			Headers: map[string]string{
				"User-Agent":    "Apprise",
				"Authorization": basicAuthHeader(target.user, target.key),
				"Content-Type":  "application/x-www-form-urlencoded",
				"Accept":        "application/json",
			},
			Body: fields.Encode(),
		}
		_, err := sendSMSRequest(spec, http.StatusOK)
		return err
	})
}
