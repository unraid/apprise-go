package notify

import (
	"bytes"
	"cmp"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode/utf16"
)

const acsPath = "/emails:send?api-version=2023-03-31"

var acsEndpoint = regexp.MustCompile(`(?i)^(?:https?://)?([a-z0-9][a-z0-9.-]*\.[a-z]{2,})/*$`)

type ACSTarget struct {
	deliveryTracker
	from, host                   string
	signingKey                   []byte
	parsed                       *ParsedURL
	recipients, cc, bcc, replies []string
	names                        map[string]string
}

type acsAddress struct {
	Address     string `json:"address"`
	DisplayName string `json:"displayName,omitempty"`
}

type acsAttachment struct {
	Name        string `json:"name"`
	ContentType string `json:"contentType"`
	Content     string `json:"contentInBase64"`
}

type acsContent struct {
	Subject   string  `json:"subject"`
	HTML      *string `json:"html,omitempty"`
	PlainText *string `json:"plainText,omitempty"`
}

type acsRecipients struct {
	To  []acsAddress `json:"to"`
	CC  []acsAddress `json:"cc,omitempty"`
	BCC []acsAddress `json:"bcc,omitempty"`
}

type acsMessage struct {
	Sender          string          `json:"senderAddress"`
	Content         acsContent      `json:"content"`
	DisableTracking bool            `json:"userEngagementTrackingDisabled"`
	Attachments     []acsAttachment `json:"attachments,omitempty"`
	Recipients      acsRecipients   `json:"recipients"`
	ReplyTo         []acsAddress    `json:"replyTo,omitempty"`
}

func acsURLInputs(parsed *ParsedURL) (fromValue, key, endpoint string, to []string) {
	fromValue = parsed.Query["from"]
	if fromValue == "" && parsed.User != "" && parsed.Host != "" {
		fromValue = parsed.User + "@" + parsed.Host
	}
	key, endpoint = parsed.Query["key"], parsed.Query["endpoint"]
	entries := strings.Split(strings.TrimLeft(parsed.Path, "/"), "/")
	var keyParts []string
	for len(entries) > 0 && (key == "" || endpoint == "") {
		entry, _ := url.PathUnescape(entries[0])
		if strings.Contains(entry, ".") {
			if endpoint == "" {
				endpoint = entry
				entries = entries[1:]
			}
			break
		}
		keyParts = append(keyParts, entry)
		entries = entries[1:]
	}
	if key == "" {
		key = strings.Join(keyParts, "/")
	}
	to = append(splitPath(strings.Join(entries, "/")), strings.FieldsFunc(parsed.Query["to"], acsAddressSeparator)...)
	return fromValue, key, endpoint, to
}

func applyACSOverrides(parsed *ParsedURL, values map[string]SchemaValue) {
	from, key, endpoint, targets := acsURLInputs(parsed)
	for field, value := range map[string]string{"from_email": from, "access_key": key, "endpoint": endpoint} {
		if value == "" {
			values[field] = schemaValueAny(nil)
		} else {
			values[field] = schemaValueString(value)
		}
	}
	values["targets"] = schemaValueList(append([]string{}, targets...))
}

func NewACSTarget(parsed *ParsedURL) (*ACSTarget, error) {
	fromValue, key, endpoint, to := acsURLInputs(parsed)
	from, ok := normalizedEmailAddress(fromValue)
	if !ok {
		return nil, fmt.Errorf("ACS requires a valid sender email")
	}
	secret, err := base64.StdEncoding.DecodeString(key)
	if err != nil || len(secret) == 0 || strings.ContainsAny(key, "\r\n") {
		return nil, fmt.Errorf("invalid ACS access key")
	}
	match := acsEndpoint.FindStringSubmatch(strings.TrimSpace(endpoint))
	if match == nil {
		return nil, fmt.Errorf("invalid ACS endpoint")
	}

	target := &ACSTarget{from: from, host: strings.ToLower(match[1]), signingKey: secret, parsed: parsed, names: map[string]string{}}
	target.recipients = target.addresses(to)
	if len(to) == 0 {
		target.recipients = []string{from}
	}
	target.cc = sortedUniqueTargets(target.addresses(strings.FieldsFunc(parsed.Query["cc"], acsAddressSeparator)))
	target.bcc = sortedUniqueTargets(target.addresses(strings.FieldsFunc(parsed.Query["bcc"], acsAddressSeparator)))
	target.replies = sortedUniqueTargets(target.addresses(strings.FieldsFunc(parsed.Query["reply"], acsAddressSeparator)))
	return target, nil
}

func acsAddressSeparator(r rune) bool {
	return r == ',' || r == ';' || r == '|'
}

func (target *ACSTarget) addresses(raw []string) []string {
	var addresses []string
	for _, value := range raw {
		entry, ok := parseReplyEmailEntry(value)
		if !ok {
			continue
		}
		addresses = append(addresses, entry.email)
		target.names[entry.email] = entry.name
	}
	return addresses
}

func (target *ACSTarget) Send(body, title string, notifyType NotifyType) error {
	return target.SendWithAttachments(body, title, notifyType, nil)
}

func (target *ACSTarget) SendWithAttachments(body, title string, _ NotifyType, attachments []Attachment) error {
	content := acsContent{Subject: cmp.Or(title, "<no subject>")}
	if targetNotifyFormat(target.parsed) == "text" {
		content.PlainText = &body
	} else {
		content.HTML = &body
	}

	message := acsMessage{Sender: target.from, Content: content, DisableTracking: true}
	for index, attachment := range attachments {
		name := cmp.Or(attachment.Name, fmt.Sprintf("file%03d.dat", index+1))
		message.Attachments = append(message.Attachments, acsAttachment{name, attachment.MIMEType, base64.StdEncoding.EncodeToString(attachment.Data)})
	}
	return sendSMSRecipients(&target.deliveryTracker, target.recipients, "ACS", func(recipient string) error {
		message.Recipients = acsRecipients{To: []acsAddress{{recipient, target.names[recipient]}}}
		message.ReplyTo = nil
		for _, address := range target.cc {
			if address != recipient && !slices.Contains(target.bcc, address) {
				message.Recipients.CC = append(message.Recipients.CC, acsAddress{address, target.names[address]})
			}
		}
		for _, address := range target.bcc {
			if address != recipient {
				message.Recipients.BCC = append(message.Recipients.BCC, acsAddress{Address: address})
			}
		}
		for _, address := range target.replies {
			if address != recipient {
				message.ReplyTo = append(message.ReplyTo, acsAddress{address, target.names[address]})
			}
		}
		return target.sendMessage(message)
	})
}

func (target *ACSTarget) sendMessage(message acsMessage) error {
	payload, err := marshalProviderJSON(message)
	if err != nil {
		return err
	}
	timestamp := fixedTime().UTC().Format(http.TimeFormat)
	checksum := sha256.Sum256([]byte(payload))
	digest := base64.StdEncoding.EncodeToString(checksum[:])
	toSign := "POST\n" + acsPath + "\n" + timestamp + ";" + target.host + ";" + digest
	mac := hmac.New(sha256.New, target.signingKey)
	_, _ = mac.Write([]byte(toSign))
	signature := base64.StdEncoding.EncodeToString(mac.Sum(nil))
	spec := RequestSpec{
		Method: http.MethodPost,
		URL:    "https://" + target.host + acsPath,
		Headers: map[string]string{
			"User-Agent":          "Apprise",
			"Content-Type":        "application/json",
			"X-MS-Date":           timestamp,
			"X-MS-Content-SHA256": digest,
			"Authorization":       "HMAC-SHA256 SignedHeaders=x-ms-date;host;x-ms-content-sha256&Signature=" + signature,
		},
		Body: payload,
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
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusAccepted {
		return &HTTPStatusError{StatusCode: resp.StatusCode}
	}
	return nil
}

// Match the reference serializer for APIs that sign or embed the JSON bytes.
func marshalProviderJSON(value any) (string, error) {
	var encoded bytes.Buffer
	encoder := json.NewEncoder(&encoded)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return "", err
	}
	var ascii strings.Builder
	for _, char := range strings.TrimSuffix(encoded.String(), "\n") {
		switch {
		case char <= 127:
			ascii.WriteRune(char)
		case char <= 0xFFFF:
			fmt.Fprintf(&ascii, "\\u%04x", char)
		default:
			high, low := utf16.EncodeRune(char)
			fmt.Fprintf(&ascii, "\\u%04x\\u%04x", high, low)
		}
	}
	return addJSONSpaces([]byte(ascii.String())), nil
}
