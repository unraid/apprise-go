package notify

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode"
)

var kaleyraRegions = map[string]string{
	"in": "api.in.kaleyra.io",
	"sg": "api.kaleyra.io",
	"eu": "api.eu.kaleyra.io",
}

type KaleyraTarget struct {
	deliveryTracker
	apiKey, endpoint, sender, messageType, template string
	batchSize                                       int
	flash                                           bool
	recipients                                      []string
}

func NewKaleyraTarget(parsed *ParsedURL) (*KaleyraTarget, error) {
	sid := strings.TrimSpace(cmp.Or(parsed.Query["sid"], parsed.User))
	apiKey := strings.TrimSpace(cmp.Or(parsed.Query["key"], parsed.Password))
	sender := strings.TrimSpace(cmp.Or(parsed.Query["sender"], parsed.Query["from"], parsed.Host))
	template := strings.TrimSpace(parsed.Query["template"])
	for _, token := range []string{sid, apiKey, sender, template} {
		if strings.ContainsAny(token, "\r\n") {
			return nil, fmt.Errorf("invalid Kaleyra credential or sender")
		}
	}
	if sid == "" || apiKey == "" || sender == "" {
		return nil, fmt.Errorf("missing Kaleyra account SID, API key or sender")
	}
	host := kaleyraRegions[strings.ToLower(strings.TrimSpace(cmp.Or(parsed.Query["region"], "sg")))]
	if host == "" {
		return nil, fmt.Errorf("invalid Kaleyra region")
	}
	messageType := strings.ToUpper(strings.TrimSpace(parsed.Query["type"]))
	switch messageType {
	case "", "DEFAULT", "TXN", "TXND", "MKT", "OTP":
	default:
		return nil, fmt.Errorf("invalid Kaleyra message type")
	}
	batchSize := 1
	if parseBool(parsed.Query["batch"], false) {
		batchSize = 100
	}
	return &KaleyraTarget{
		apiKey: apiKey, endpoint: "https://" + host + "/v1/" + url.PathEscape(sid) + "/messages",
		sender: sender, messageType: messageType, template: template,
		batchSize: batchSize, flash: parseBool(parsed.Query["flash"], false),
		recipients: smsPhoneTargets(parsed, 10, false),
	}, nil
}

func smsPhoneTargets(parsed *ParsedURL, minimum int, includePlus bool) []string {
	return smsPhones(append(splitPath(parsed.Path), parsed.Query["to"]), minimum, includePlus)
}

func smsPhones(entries []string, minimum int, includePlus bool) []string {
	var result []string
	for _, entry := range entries {
		for _, raw := range strings.FieldsFunc(entry, func(r rune) bool { return strings.ContainsRune(",;|/[]", r) }) {
			phone, ok := normalizePhoneWithBounds(raw, minimum, 14)
			if !ok {
				continue
			}
			if includePlus && strings.HasPrefix(strings.TrimLeftFunc(raw, func(r rune) bool { return r == '(' || unicode.IsSpace(r) }), "+") {
				phone = "+" + phone
			}
			result = append(result, phone)
		}
	}
	return result
}

func (target *KaleyraTarget) Send(body, title string, _ NotifyType) error {
	body = mergeTitleBody(title, body)
	if len(target.recipients) == 0 {
		return fmt.Errorf("no Kaleyra recipients")
	}
	var outcome sendOutcome
	for index := 0; index < len(target.recipients); index += target.batchSize {
		batch := target.recipients[index:min(index+target.batchSize, len(target.recipients))]
		id := strconv.Itoa(index)
		if target.isDelivered(id) {
			continue
		}
		err := target.sendBatch(batch, body)
		outcome.record(err)
		if err == nil {
			target.markDelivered(id)
		}
	}
	return outcome.err()
}

func (target *KaleyraTarget) sendBatch(batch []string, body string) error {
	payload := map[string]string{
		"to": strings.Join(batch, ","), "sender": target.sender, "body": body, "unicode": "AUTO",
	}
	if target.messageType != "" {
		payload["type"] = target.messageType
	}
	if target.template != "" {
		payload["template_id"] = target.template
	}
	if target.flash {
		payload["flash"] = "1"
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	spec := RequestSpec{
		Method: http.MethodPost,
		URL:    target.endpoint,
		Headers: map[string]string{
			"User-Agent":   "Apprise",
			"api-key":      target.apiKey,
			"Content-Type": "application/json",
			"Accept":       "application/json",
		},
		Body: string(encoded),
	}
	req, err := spec.HTTPRequest()
	if err != nil {
		return err
	}
	resp, err := httpClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return &HTTPStatusError{StatusCode: resp.StatusCode}
	}
	var result struct {
		Error any `json:"error"`
	}
	if json.NewDecoder(resp.Body).Decode(&result) == nil && hasServiceError(result.Error) {
		return fmt.Errorf("message rejected by Kaleyra")
	}
	return nil
}

func hasServiceError(value any) bool {
	switch value := value.(type) {
	case nil:
		return false
	case map[string]any:
		return len(value) != 0
	case []any:
		return len(value) != 0
	case string:
		return value != ""
	case bool:
		return value
	case float64:
		return value != 0
	default:
		return true
	}
}
