package notify

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var maxTokenPattern = regexp.MustCompile(`(?i)^[a-z0-9_-]+$`)
var maxChatPattern = regexp.MustCompile(`^-?[0-9]+$`)
var maxUserPattern = regexp.MustCompile(`^@[0-9]+$`)
var maxUploadKinds = map[string]string{
	"image/jpeg": "image", "image/png": "image", "image/gif": "image",
	"image/tiff": "image", "image/bmp": "image", "image/heic": "image",
	"video/mp4": "video", "video/quicktime": "video", "video/x-matroska": "video", "video/webm": "video",
	"audio/mpeg": "audio", "audio/mp4": "audio", "audio/x-m4a": "audio",
}

var errMAXAttachmentPending = errors.New("MAX attachment is not ready")

type maxTarget struct {
	deliveryTracker
	parsed          *ParsedURL
	endpoint, token string
	targets         []string
	silent, preview bool
}

func NewMAXTarget(parsed *ParsedURL) (Sender, error) {
	if !maxTokenPattern.MatchString(parsed.Host) {
		return nil, fmt.Errorf("invalid MAX bot token")
	}
	host := "platform-api.max.ru"
	switch strings.TrimSpace(cmp.Or(parsed.Query["version"], parsed.Query["v"], "1")) {
	case "1":
	case "2":
		host = "platform-api2.max.ru"
	default:
		return nil, fmt.Errorf("invalid MAX API version")
	}
	var targets []string
	for _, target := range sortedUniqueTargets(append(splitPath(parsed.Path), parseDelimitedList(parsed.Query["to"])...)) {
		if maxChatPattern.MatchString(target) || maxUserPattern.MatchString(target) {
			targets = append(targets, target)
		}
	}
	return &maxTarget{parsed: parsed, endpoint: "https://" + host, token: parsed.Host, targets: targets,
		silent: parseBoolWithDefault(parsed.Query["silent"], false), preview: parseBoolWithDefault(parsed.Query["preview"], true)}, nil
}

func (target *maxTarget) Send(body, title string, notifyType NotifyType) error {
	return target.SendWithAttachments(body, title, notifyType, nil)
}

func (target *maxTarget) SendWithAttachments(body, title string, _ NotifyType, attachments []Attachment) error {
	body = mergeTitleBody(title, body)
	if len(target.targets) == 0 {
		return fmt.Errorf("no valid MAX targets")
	}
	payload := map[string]any{"text": body}
	if format := targetNotifyFormat(target.parsed); format == "markdown" || format == "html" {
		payload["format"] = format
	}
	var outcome sendOutcome
	blocked := make(map[string]bool)
	for _, chat := range target.targets {
		if body == "" || target.isDelivered(chat) {
			continue
		}
		err := target.sendMessage(chat, payload)
		outcome.record(err)
		blocked[chat] = err != nil
		if err == nil {
			target.markDelivered(chat)
		}
	}
	for index, attachment := range attachments {
		suffix := "/" + strconv.Itoa(index)
		var pending []string
		for _, chat := range target.targets {
			if !blocked[chat] && !target.isDelivered(chat+suffix) {
				pending = append(pending, chat)
			}
		}
		if len(pending) == 0 {
			continue
		}
		kind, token, err := target.upload(attachment)
		if err != nil {
			return err
		}
		payload := map[string]any{"attachments": []map[string]any{{"type": kind, "payload": map[string]string{"token": token}}}}
		for _, chat := range pending {
			err := target.sendMessage(chat, payload)
			outcome.record(err)
			if err != nil {
				blocked[chat] = true
			} else {
				target.markDelivered(chat + suffix)
			}
		}
	}
	return outcome.err()
}

func (target *maxTarget) sendMessage(chat string, payload map[string]any) error {
	if target.silent {
		payload["notify"] = false
	}
	query := url.Values{}
	if id, user := strings.CutPrefix(chat, "@"); user {
		query.Set("user_id", id)
	} else {
		query.Set("chat_id", chat)
	}
	if !target.preview {
		query.Set("disable_link_preview", "true")
	}
	headers := newPushHeaders()
	headers["Authorization"] = target.token
	for attempt := range 3 {
		if attempt != 0 {
			wait := time.Second << (attempt - 1)
			if deadline := target.parsed.notificationDeadline; !deadline.IsZero() && time.Until(deadline) <= wait {
				return errMAXAttachmentPending
			}
			time.Sleep(wait)
		}
		err := postPushJSON(target.endpoint+"/messages?"+query.Encode(), headers, payload, func(response *http.Response) error {
			var result struct {
				Code    string `json:"code"`
				Success *bool  `json:"success"`
			}
			_ = json.NewDecoder(response.Body).Decode(&result)
			err := requirePushStatus(response, http.StatusOK)
			if err != nil || (result.Success != nil && !*result.Success) {
				if result.Code == "attachment.not.ready" {
					return errMAXAttachmentPending
				}
				if err != nil {
					return err
				}
				return fmt.Errorf("MAX refused the message")
			}
			return nil
		})
		if !errors.Is(err, errMAXAttachmentPending) {
			return err
		}
	}
	return errMAXAttachmentPending
}

func (target *maxTarget) upload(attachment Attachment) (string, string, error) {
	kind := cmp.Or(maxUploadKinds[attachment.MIMEType], "file")
	headers := newPushHeaders()
	delete(headers, "Content-Type")
	headers["Authorization"] = target.token
	var endpoint struct {
		URL   string `json:"url"`
		Token string `json:"token"`
	}
	err := sendPushRequest(RequestSpec{Method: http.MethodPost, URL: target.endpoint + "/uploads?type=" + kind, Headers: headers}, func(response *http.Response) error {
		if err := requirePushStatus(response, http.StatusOK); err != nil {
			return err
		}
		if err := json.NewDecoder(response.Body).Decode(&endpoint); err != nil || endpoint.URL == "" {
			return fmt.Errorf("MAX did not return an upload URL")
		}
		return nil
	})
	if err != nil {
		return "", "", err
	}
	uploadURL, err := url.Parse(endpoint.URL)
	if err != nil || uploadURL.Host == "" || uploadURL.User != nil || (uploadURL.Scheme != "https" && uploadURL.Scheme != "http") {
		return "", "", fmt.Errorf("invalid MAX upload URL")
	}
	if attachment.Name == "" {
		attachment.Name = "attachment.dat"
	}
	body, contentType, err := singleFileAttachmentBody(formFields{}, "data", attachment, true)
	if err != nil {
		return "", "", err
	}
	var result struct {
		Token  string `json:"token"`
		Photos map[string]struct {
			Token string `json:"token"`
		} `json:"photos"`
	}
	err = sendPushRequest(RequestSpec{
		Method: http.MethodPost, URL: uploadURL.String(), Body: body,
		Headers: map[string]string{"User-Agent": "Apprise", "Content-Type": contentType},
	}, func(response *http.Response) error {
		if err := requirePushStatus(response, http.StatusOK); err != nil {
			return err
		}
		_ = json.NewDecoder(response.Body).Decode(&result)
		return nil
	})
	if err != nil {
		return "", "", err
	}
	token := cmp.Or(result.Token, endpoint.Token)
	for _, photo := range result.Photos {
		if photo.Token != "" {
			token = photo.Token
			break
		}
	}
	if token == "" {
		return "", "", fmt.Errorf("MAX did not return an attachment token")
	}
	return kind, token, nil
}
