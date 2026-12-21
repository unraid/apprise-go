package notify

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

var whatsAppChatID = regexp.MustCompile(`(?i)^[^\s@/]+@[a-z0-9.]+$`)
var whatsAppGroupID = regexp.MustCompile(`^([0-9]{16,}|[0-9]{10,}-[0-9]{10,})$`)
var whatsAppListDelimiters = regexp.MustCompile(`[[\],;|]+`)
var whapiTokenPattern = regexp.MustCompile(`(?i)^[a-z0-9_-]+$`)

func whatsAppAPITargets(parsed *ParsedURL, phoneSuffix string) []string {
	entries := append(splitPath(parsed.Path), whatsAppListDelimiters.Split(parsed.Query["to"], -1)...)
	var recipients []string
	for _, entry := range entries {
		entry = strings.TrimSpace(entry)
		switch {
		case whatsAppChatID.MatchString(entry):
			recipients = append(recipients, entry)
		case whatsAppGroupID.MatchString(entry):
			recipients = append(recipients, entry+"@g.us")
		default:
			if number, ok := normalizePhoneWithBounds(entry, 10, 14); ok {
				recipients = append(recipients, number+phoneSuffix)
			}
		}
	}
	return recipients
}

type wahaTarget struct {
	deliveryTracker
	endpoint, apiKey, session string
	targets                   []string
	preview                   bool
}

func NewWAHATarget(parsed *ParsedURL) (Sender, error) {
	if !isValidHostname(parsed.Host) && net.ParseIP(parsed.Host) == nil {
		return nil, fmt.Errorf("invalid WAHA hostname")
	}
	apiKey := cmp.Or(parsed.Query["apikey"], parsed.User)
	if strings.TrimLeftFunc(apiKey, unicode.IsSpace) != apiKey || strings.ContainsAny(apiKey, "\r\n") {
		return nil, fmt.Errorf("invalid WAHA API key")
	}
	apiKey = strings.TrimSpace(apiKey)
	session := cmp.Or(parsed.Query["session"], "default")
	if strings.ContainsAny(session, "/?#") || strings.ContainsFunc(session, unicode.IsSpace) {
		return nil, fmt.Errorf("invalid WAHA session")
	}
	protocol := "http"
	if parsed.Scheme == "wahas" {
		protocol = "https"
	}
	host := parsed.Host
	if parsed.Port != 0 {
		host = net.JoinHostPort(host, strconv.Itoa(parsed.Port))
	} else if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	endpoint := url.URL{Scheme: protocol, Host: host, Path: "/api/"}
	return &wahaTarget{endpoint: endpoint.String(), apiKey: apiKey, session: session,
		targets: whatsAppAPITargets(parsed, "@c.us"), preview: parseBoolWithDefault(parsed.Query["preview"], true)}, nil
}

func (target *wahaTarget) Send(body, title string, notifyType NotifyType) error {
	return target.SendWithAttachments(body, title, notifyType, nil)
}

func (target *wahaTarget) SendWithAttachments(body, title string, _ NotifyType, attachments []Attachment) error {
	body = mergeTitleBody(title, body)
	if len(target.targets) == 0 {
		return fmt.Errorf("no valid WAHA targets")
	}
	headers := newPushHeaders()
	if target.apiKey != "" {
		headers["X-Api-Key"] = target.apiKey
	}
	var outcome sendOutcome
	blocked := make(map[string]bool)
	for _, chat := range target.targets {
		if body == "" || target.isDelivered(chat) {
			continue
		}
		payload := map[string]any{"session": target.session, "chatId": chat, "text": body, "linkPreview": target.preview}
		err := target.send("sendText", headers, payload)
		outcome.record(err)
		if err == nil {
			target.markDelivered(chat)
		} else {
			blocked[chat] = true
		}
	}
	for index, attachment := range attachments {
		method := "sendFile"
		switch attachment.MIMEType {
		case "image/jpeg":
			method = "sendImage"
		case "video/mp4":
			method = "sendVideo"
		}
		file := map[string]string{"mimetype": attachment.MIMEType, "filename": cmp.Or(attachment.Name, "attachment.dat"), "data": attachment.Base64()}
		for _, chat := range target.targets {
			key := chat + "/" + strconv.Itoa(index)
			if blocked[chat] || target.isDelivered(key) {
				continue
			}
			err := target.send(method, headers, map[string]any{"session": target.session, "chatId": chat, "file": file})
			outcome.record(err)
			if err == nil {
				target.markDelivered(key)
			} else {
				blocked[chat] = true
			}
		}
	}
	return outcome.err()
}

func (target *wahaTarget) send(method string, headers map[string]string, payload map[string]any) error {
	return postPushJSON(target.endpoint+method, headers, payload, func(response *http.Response) error {
		return requirePushStatus(response, http.StatusOK, http.StatusCreated)
	})
}

type whapiTarget struct {
	deliveryTracker
	token   string
	targets []string
	preview bool
}

func NewWhapiTarget(parsed *ParsedURL) (Sender, error) {
	token := cmp.Or(parsed.Query["token"], parsed.Host)
	if !whapiTokenPattern.MatchString(token) {
		return nil, fmt.Errorf("invalid Whapi.Cloud token")
	}
	return &whapiTarget{token: token, targets: whatsAppAPITargets(parsed, ""),
		preview: parseBoolWithDefault(parsed.Query["preview"], true)}, nil
}

func (target *whapiTarget) Send(body, title string, notifyType NotifyType) error {
	return target.SendWithAttachments(body, title, notifyType, nil)
}

func (target *whapiTarget) SendWithAttachments(body, title string, _ NotifyType, attachments []Attachment) error {
	body = mergeTitleBody(title, body)
	if len(target.targets) == 0 {
		return fmt.Errorf("no valid Whapi.Cloud targets")
	}
	headers := newPushHeaders()
	headers["Authorization"] = "Bearer " + target.token
	var outcome sendOutcome
	for _, chat := range target.targets {
		if body != "" && !target.isDelivered(chat) {
			payload := map[string]any{"to": chat, "body": body}
			if !target.preview {
				payload["no_link_preview"] = true
			}
			err := postPushJSON("https://gate.whapi.cloud/messages/text", headers, payload, confirmWhapi)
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
			err := sendWhapiAttachment(chat, headers, attachment)
			outcome.record(err)
			if err != nil {
				break
			}
			target.markDelivered(key)
		}
	}
	return outcome.err()
}

func sendWhapiAttachment(chat string, headers map[string]string, attachment Attachment) error {
	kind := "document"
	switch {
	case attachment.MIMEType == "image/jpeg" || attachment.MIMEType == "image/png":
		kind = "image"
	case attachment.MIMEType == "video/mp4" || attachment.MIMEType == "video/3gpp":
		kind = "video"
	case strings.HasPrefix(attachment.MIMEType, "audio/"):
		kind = "audio"
	}
	query := url.Values{"to": {chat}}
	if kind == "document" {
		query.Set("filename", cmp.Or(attachment.Name, "attachment.dat"))
	}
	headers = maps.Clone(headers)
	headers["Content-Type"] = attachment.MIMEType
	return sendPushRequest(RequestSpec{
		Method: http.MethodPost, URL: "https://gate.whapi.cloud/messages/media/" + kind + "?" + query.Encode(),
		Headers: headers, Body: string(attachment.Data),
	}, confirmWhapi)
}

func confirmWhapi(response *http.Response) error {
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return &HTTPStatusError{StatusCode: response.StatusCode}
	}
	var result struct {
		Sent bool `json:"sent"`
	}
	if json.NewDecoder(response.Body).Decode(&result) != nil || !result.Sent {
		return fmt.Errorf("Whapi.Cloud did not confirm delivery")
	}
	return nil
}
