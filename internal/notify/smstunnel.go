package notify

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
)

var smsTunnelToken = regexp.MustCompile("(?i)^[a-z0-9_-]+$")
var smsTunnelCountry = regexp.MustCompile(`^(?:\+|00)?([1-9][0-9]{0,2})$`)

type SMSTunnelTarget struct {
	deliveryTracker
	key, device string
	recipients  []string
}

func NewSMSTunnelTarget(parsed *ParsedURL) (*SMSTunnelTarget, error) {
	key := strings.TrimSpace(parsed.Query["key"])
	entries := splitPath(parsed.Path)
	if key == "" {
		key = parsed.Host
	} else {
		entries = append([]string{parsed.Host}, entries...)
	}
	if !smsTunnelToken.MatchString(key) {
		return nil, fmt.Errorf("invalid SMSTunnel API key")
	}
	device := strings.TrimSpace(parsed.Query["device"])
	if device != "" && !smsTunnelToken.MatchString(device) {
		return nil, fmt.Errorf("invalid SMSTunnel device")
	}
	country := strings.TrimSpace(parsed.Query["country"])
	if country != "" {
		digits := smsTunnelCountry.FindStringSubmatch(country)
		if digits == nil {
			return nil, fmt.Errorf("invalid SMSTunnel country code")
		}
		country = digits[1]
	}

	var recipients []string
	for _, number := range smsPhones(append(entries, parsed.Query["to"]), 10, true) {
		switch {
		case strings.HasPrefix(number, "+"):
		case strings.HasPrefix(number, "00"):
			number = "+" + number[2:]
		case country != "":
			number = "+" + country + strings.TrimPrefix(number, "0")
		case strings.HasPrefix(number, "0"):
			continue
		default:
			number = "+" + number
		}
		recipients = append(recipients, number)
	}
	return &SMSTunnelTarget{key: key, device: device, recipients: recipients}, nil
}

func (target *SMSTunnelTarget) Send(body, title string, _ NotifyType) error {
	body = mergeTitleBody(title, body)
	return sendSMSRecipients(&target.deliveryTracker, target.recipients, "SMSTunnel", func(recipient string) error {
		data, err := json.Marshal(struct {
			To      string `json:"to"`
			Message string `json:"message"`
			Device  string `json:"deviceId,omitempty"`
		}{recipient, body, target.device})
		if err != nil {
			return err
		}
		spec := RequestSpec{
			Method: http.MethodPost,
			URL:    "https://smstunnel.io/api/v1/sms/send",
			Headers: map[string]string{
				"User-Agent":   "Apprise",
				"X-API-Key":    target.key,
				"Content-Type": "application/json",
				"Accept":       "application/json",
			},
			Body: string(data),
		}
		result, err := sendSMSRequest(spec, http.StatusOK)
		if err == nil && result["success"] == false {
			return fmt.Errorf("SMSTunnel rejected the message")
		}
		return err
	})
}
