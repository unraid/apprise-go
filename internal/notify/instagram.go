package notify

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
)

var instagramAccessToken = regexp.MustCompile(`(?i)^[a-z0-9_-]+$`)
var instagramRecipient = regexp.MustCompile(`^[0-9]+$`)

type InstagramTarget struct {
	deliveryTracker
	token, endpoint string
	recipients      []string
}

func NewInstagramTarget(parsed *ParsedURL) (*InstagramTarget, error) {
	token := parsed.Host
	addresses := splitPath(parsed.Path)
	if override := parsed.Query["token"]; override != "" {
		token = override
		addresses = append(addresses, parsed.Host)
	}
	if !instagramAccessToken.MatchString(token) {
		return nil, fmt.Errorf("invalid Instagram access token")
	}
	addresses = append(addresses, parsed.Query["to"])
	var recipients []string
	for _, address := range addresses {
		for _, value := range parseDelimitedList(strings.NewReplacer("/", ",", "|", ",").Replace(address)) {
			if instagramRecipient.MatchString(value) {
				recipients = append(recipients, value)
			}
		}
	}
	host := "graph.instagram.com"
	if strings.HasPrefix(token, "EAA") {
		host = "graph.facebook.com"
	}
	return &InstagramTarget{token: token, endpoint: "https://" + host + "/v26.0/me/messages",
		recipients: sortedUniqueTargets(recipients)}, nil
}

func (target *InstagramTarget) Send(body, title string, kind NotifyType) error {
	return target.SendWithAttachments(body, title, kind, nil)
}

func (target *InstagramTarget) SendWithAttachments(body, title string, _ NotifyType, attachments []Attachment) error {
	body = mergeTitleBody(title, body)
	if len(target.recipients) == 0 {
		return fmt.Errorf("missing Instagram recipients")
	}
	var outcome sendOutcome
	for _, recipient := range target.recipients {
		if body != "" && !target.isDelivered(recipient) {
			err := target.post(recipient, map[string]any{"text": body}, nil)
			outcome.record(err)
			if err != nil {
				continue
			}
			target.markDelivered(recipient)
		}
		for index, attachment := range attachments {
			key := fmt.Sprintf("attachment:%s:%d", recipient, index)
			if target.isDelivered(key) {
				continue
			}
			kind, _, _ := strings.Cut(attachment.MIMEType, "/")
			switch kind {
			case "image", "audio", "video":
			default:
				kind = "file"
			}
			message := map[string]any{"attachment": map[string]any{"type": kind, "payload": map[string]any{}}}
			err := target.post(recipient, message, &attachment)
			outcome.record(err)
			if err != nil {
				break
			}
			target.markDelivered(key)
		}
	}
	return outcome.err()
}

func (target *InstagramTarget) post(recipientID string, message map[string]any, attachment *Attachment) error {
	recipient := map[string]string{"id": recipientID}
	var requestBody string
	contentType := "application/json"
	if attachment == nil {
		data, err := json.Marshal(map[string]any{"recipient": recipient, "message": message})
		if err != nil {
			return err
		}
		requestBody = string(data)
	} else {
		var fields formFields
		address, err := json.Marshal(recipient)
		if err != nil {
			return err
		}
		content, err := json.Marshal(message)
		if err != nil {
			return err
		}
		fields.Set("recipient", string(address))
		fields.Set("message", string(content))
		if attachment.Name == "" {
			attachment.Name = "attachment.dat"
		}
		requestBody, contentType, err = indexedFileAttachmentBody(fields, func(int) string { return "filedata" }, []Attachment{*attachment}, true)
		if err != nil {
			return err
		}
	}
	spec := RequestSpec{
		Method: http.MethodPost, URL: target.endpoint, Body: requestBody,
		Headers: map[string]string{"User-Agent": "Apprise", "Content-Type": contentType,
			"Accept": "application/json", "Authorization": "Bearer " + target.token},
	}
	return sendRequestAccepting(spec, http.StatusOK)
}
