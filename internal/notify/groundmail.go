package notify

import (
	"cmp"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"mime"
	"net/http"
	"net/mail"
	"regexp"
	"strings"
)

var groundmailAPIKey = regexp.MustCompile(`(?i)^[A-Z0-9._-]+$`)

type GroundmailTarget struct {
	deliveryTracker
	parsed                    *ParsedURL
	apiKey                    string
	from                      emailEntry
	targets, cc, bcc, replyTo []string
	names                     map[string]string
}

func NewGroundmailTarget(parsed *ParsedURL) (*GroundmailTarget, error) {
	key := cmp.Or(parsed.Query["apikey"], parsed.User)
	if !groundmailAPIKey.MatchString(key) {
		return nil, fmt.Errorf("invalid Groundmail API key")
	}
	var addresses []string
	from := parsed.Query["from"]
	if from == "" {
		from = cmp.Or(parsed.Password, parsed.User) + "@" + parsed.Host
	} else if parsed.Host != "" {
		addresses = append(addresses, parsed.Host)
	}
	sender, valid := groundmailAddress(from)
	if !valid {
		return nil, fmt.Errorf("invalid Groundmail sender")
	}
	sender.name = cmp.Or(parsed.Query["name"], sender.name)
	addresses = append(addresses, splitPath(parsed.Path)...)
	addresses = append(addresses, parseDelimitedList(parsed.Query["to"])...)
	target := &GroundmailTarget{parsed: parsed, apiKey: key, from: sender, names: map[string]string{}}
	for _, address := range addresses {
		for _, entry := range groundmailAddresses(address) {
			target.targets = append(target.targets, entry.email)
		}
	}
	if len(addresses) == 0 {
		target.targets = append(target.targets, sender.email)
	}
	for _, entry := range groundmailAddresses(parsed.Query["cc"]) {
		target.cc = append(target.cc, entry.email)
		target.names[entry.email] = entry.name
	}
	for _, entry := range groundmailAddresses(parsed.Query["bcc"]) {
		target.bcc = append(target.bcc, entry.email)
	}
	for _, entry := range groundmailAddresses(parsed.Query["reply"]) {
		target.replyTo = append(target.replyTo, entry.email)
		target.names[entry.email] = entry.name
	}
	target.cc = sortedUniqueTargets(target.cc)
	target.bcc = sortedUniqueTargets(target.bcc)
	target.replyTo = sortedUniqueTargets(target.replyTo)
	return target, nil
}

func groundmailAddress(value string) (emailEntry, bool) {
	if strings.ContainsAny(value, "\r\n") {
		return emailEntry{}, false
	}
	if addr, err := mail.ParseAddress(value); err == nil && isSimpleEmail(addr.Address) {
		return emailEntry{name: addr.Name, email: addr.Address}, true
	}
	return parseEmailEntry(value)
}

func groundmailAddresses(value string) []emailEntry {
	if strings.ContainsAny(value, "\r\n") {
		return nil
	}
	if addresses, err := mail.ParseAddressList(value); err == nil {
		var entries []emailEntry
		for _, addr := range addresses {
			if isSimpleEmail(addr.Address) {
				entries = append(entries, emailEntry{name: addr.Name, email: addr.Address})
			}
		}
		return entries
	}
	var entries []emailEntry
	for _, part := range strings.FieldsFunc(value, func(char rune) bool { return char == ',' || char == ';' }) {
		if entry, valid := groundmailAddress(part); valid {
			entries = append(entries, entry)
			continue
		}
		for _, address := range parseDelimitedList(part) {
			if entry, valid := groundmailAddress(address); valid {
				entries = append(entries, entry)
			}
		}
	}
	return entries
}

func groundmailFormatAddress(name, email string) string {
	encoded := mime.QEncoding.Encode("utf-8", name)
	return formatEmail(encoded, email)
}

func (target *GroundmailTarget) formattedCopies(recipients []string) []string {
	result := make([]string, 0, len(recipients))
	for _, email := range recipients {
		result = append(result, groundmailFormatAddress(target.names[email], email))
	}
	return result
}

func (target *GroundmailTarget) Send(body, title string, kind NotifyType) error {
	return target.SendWithAttachments(body, title, kind, nil)
}

func (target *GroundmailTarget) SendWithAttachments(body, title string, _ NotifyType, attachments []Attachment) error {
	if len(target.targets) == 0 {
		return fmt.Errorf("missing Groundmail recipients")
	}
	payload := map[string]any{
		"from":    groundmailFormatAddress(target.from.name, target.from.email),
		"subject": cmp.Or(title, resendDefaultSubject),
	}
	if targetNotifyFormat(target.parsed) == "html" {
		payload["html"], payload["text"] = body, htmlToText(body)
	} else {
		payload["html"], payload["text"] = textToHTML(body), body
	}
	if len(attachments) > 0 {
		files := make([]map[string]string, 0, len(attachments))
		for index, file := range attachments {
			files = append(files, map[string]string{
				"name": file.FileName(index, ".dat"), "content_type": file.MIMEType,
				"data": base64.StdEncoding.EncodeToString(file.Data),
			})
		}
		payload["attachments"] = files
	}
	var outcome sendOutcome
	for _, recipient := range target.targets {
		if target.isDelivered(recipient) {
			continue
		}
		message := maps.Clone(payload)
		message["to"] = recipient
		if cc := filterExactEmailList(target.cc, target.bcc, recipient); len(cc) != 0 {
			message["cc"] = target.formattedCopies(cc)
		}
		if bcc := filterExactEmailList(target.bcc, nil, recipient); len(bcc) != 0 {
			message["bcc"] = bcc
		}
		if reply := filterExactEmailList(target.replyTo, nil, recipient); len(reply) != 0 {
			message["reply_to"] = target.formattedCopies(reply)
		}
		data, err := json.Marshal(message)
		if err != nil {
			return err
		}
		key := target.recall(recipient)
		if key == "" {
			key = newUUIDv4()
			target.remember(recipient, key)
		}
		err = sendRequestAccepting(RequestSpec{
			Method: http.MethodPost, URL: "https://api.groundmail.dev/emails", Body: string(data),
			Headers: map[string]string{"User-Agent": "Apprise", "Content-Type": "application/json",
				"Accept": "application/json", "Authorization": "Bearer " + target.apiKey, "Idempotency-Key": key},
		}, http.StatusOK, http.StatusCreated, http.StatusAccepted)
		outcome.record(err)
		if err == nil {
			target.markDelivered(recipient)
		}
	}
	return outcome.err()
}
