package notify

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

var baleTokenAuthority = regexp.MustCompile(`(?i)^(bale://[0-9]+)(:|%3a)`)
var baleTokenPattern = regexp.MustCompile(`(?i)^[0-9]+:[a-z0-9_-]+$`)
var baleChatPattern = regexp.MustCompile(`^-?[0-9]+$`)
var baleChannelPattern = regexp.MustCompile(`(?i)^[a-z_][a-z0-9_]+$`)

type baleTarget struct {
	deliveryTracker
	token   string
	targets []string
}

func baleURLParts(parsed *ParsedURL) (string, []string) {
	targets := splitPath(parsed.Path)
	token := parsed.Query["token"]
	if token == "" {
		token = parsed.Host + ":"
		if len(targets) > 0 {
			token += targets[0]
			targets = targets[1:]
		}
	} else if parsed.Host != "" {
		targets = append([]string{parsed.Host}, targets...)
	}
	targets = append(targets, parseDelimitedList(parsed.Query["to"])...)
	return token, targets
}

func NewBaleTarget(parsed *ParsedURL) (Sender, error) {
	token, targets := baleURLParts(parsed)
	if !baleTokenPattern.MatchString(token) {
		return nil, fmt.Errorf("invalid Bale bot token")
	}
	var recipients []string
	for _, target := range sortedUniqueTargets(targets) {
		switch {
		case baleChatPattern.MatchString(target):
			recipients = append(recipients, target)
		default:
			channel := strings.TrimPrefix(strings.TrimPrefix(target, "@"), "%40")
			if baleChannelPattern.MatchString(channel) {
				recipients = append(recipients, "@"+channel)
			}
		}
	}
	return &baleTarget{targets: recipients, token: token}, nil
}

func (target *baleTarget) Send(body, title string, notifyType NotifyType) error {
	return target.SendWithAttachments(body, title, notifyType, nil)
}

func (target *baleTarget) SendWithAttachments(body, title string, _ NotifyType, attachments []Attachment) error {
	body = mergeTitleBody(title, body)
	if len(target.targets) == 0 {
		return fmt.Errorf("no valid Bale chats")
	}
	var outcome sendOutcome
	for _, chat := range target.targets {
		if body != "" && !target.isDelivered(chat) {
			var fields formFields
			fields.Set("chat_id", chat)
			fields.Set("text", body)
			err := target.post("sendMessage", "application/x-www-form-urlencoded", fields.Encode())
			outcome.record(err)
			if err != nil {
				continue
			}
			target.markDelivered(chat)
		}
		for index, attachment := range attachments {
			key := chat + "/" + strconv.Itoa(index)
			if target.isDelivered(key) {
				continue
			}
			field, method := "document", "sendDocument"
			if strings.HasPrefix(attachment.MIMEType, "image/") {
				field, method = "photo", "sendPhoto"
			}
			if attachment.Name == "" {
				attachment.Name = fmt.Sprintf("file%02d.dat", index)
			}
			var fields formFields
			fields.Set("chat_id", chat)
			multipartBody, contentType, err := singleFileAttachmentBody(fields, field, attachment, true)
			if err == nil {
				err = target.post(method, contentType, multipartBody)
			}
			outcome.record(err)
			if err != nil {
				break
			}
			target.markDelivered(key)
		}
	}
	return outcome.err()
}

func (target *baleTarget) post(method, contentType, body string) error {
	return sendPushRequest(RequestSpec{
		Method:  http.MethodPost,
		URL:     "https://tapi.bale.ai/bot" + target.token + "/" + method,
		Headers: map[string]string{"User-Agent": "Apprise", "Content-Type": contentType},
		Body:    body,
	}, func(response *http.Response) error {
		if err := requirePushStatus(response, http.StatusOK); err != nil {
			return err
		}
		var result struct {
			OK *bool `json:"ok"`
		}
		if json.NewDecoder(response.Body).Decode(&result) == nil && result.OK != nil && !*result.OK {
			return fmt.Errorf("notification refused by Bale")
		}
		return nil
	})
}
