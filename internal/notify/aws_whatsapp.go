package notify

import (
	"cmp"
	"encoding/base64"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

var awsWhatsAppRegion = regexp.MustCompile(`(?i)^[a-z]{2}-[a-z-]+?-[0-9]+$`)
var awsWhatsAppPhoneID = regexp.MustCompile(`(?i)^phone-number-id-[a-z0-9]+$`)
var awsWhatsAppBucket = regexp.MustCompile(`(?i)^[a-z0-9][a-z0-9-]{1,61}[a-z0-9]$`)
var awsWhatsAppComponent = regexp.MustCompile(`^(?:[1-9][0-9]*|[a-z_][a-z0-9_]*)$`)

type AWSWhatsAppTarget struct {
	deliveryTracker
	credentials                        awsSigV4
	fromID, bucket, template, language string
	parameters                         []awsWhatsAppParameter
	named                              bool
	recipients                         []string
}

type awsWhatsAppParameter struct {
	index, kind, text string
}

type whatsAppMessageFields struct {
	Type string `json:"type"`
	Text *struct {
		Body string `json:"body"`
	} `json:"text,omitempty"`
	Template *whatsAppTemplate `json:"template,omitempty"`
	Image    *whatsAppMedia    `json:"image,omitempty"`
	Audio    *whatsAppMedia    `json:"audio,omitempty"`
	Video    *whatsAppMedia    `json:"video,omitempty"`
	Document *whatsAppMedia    `json:"document,omitempty"`
}

type whatsAppMedia struct {
	ID       string `json:"id"`
	FileName string `json:"filename,omitempty"`
}

type whatsAppTemplate struct {
	Name       string              `json:"name"`
	Language   map[string]string   `json:"language"`
	Components []whatsAppComponent `json:"components,omitempty"`
}

type whatsAppComponent struct {
	Type       string                 `json:"type"`
	Parameters []whatsAppTemplateText `json:"parameters"`
}

type whatsAppTemplateText struct {
	Type string `json:"type"`
	Text string `json:"text"`
	Name string `json:"parameter_name,omitempty"`
}

func NewAWSWhatsAppTarget(parsed *ParsedURL) (*AWSWhatsAppTarget, error) {
	entries := splitPath(parsed.Path)
	var secret, region, fromID string
	var recipients []string
	for index, entry := range entries {
		if awsWhatsAppRegion.MatchString(entry) {
			secret, region = strings.Join(entries[:index], "/"), strings.ToLower(entry)
			if index+1 < len(entries) {
				fromID, recipients = entries[index+1], entries[index+2:]
			}
			break
		}
	}
	access := strings.TrimSpace(cmp.Or(parsed.Query["key"], parsed.Query["access"], parsed.Host))
	secret = strings.TrimSpace(cmp.Or(parsed.Query["secret"], secret))
	region = strings.TrimSpace(cmp.Or(parsed.Query["region"], region))
	sessionToken := strings.TrimSpace(cmp.Or(parsed.Query["token"], parsed.User))
	if access == "" || secret == "" || !awsWhatsAppRegion.MatchString(region) || !awsWhatsAppPhoneID.MatchString(fromID) {
		return nil, fmt.Errorf("missing AWS WhatsApp access credentials, region or sender phone ID")
	}
	if strings.ContainsAny(access+secret+sessionToken, "\r\n") {
		return nil, fmt.Errorf("invalid AWS WhatsApp credentials")
	}
	template, language := strings.TrimSpace(parsed.Query["template"]), strings.TrimSpace(cmp.Or(parsed.Query["lang"], "en_US"))
	if strings.ContainsFunc(template, unicode.IsSpace) || language == "" || strings.ContainsFunc(language, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsDigit(r) }) {
		return nil, fmt.Errorf("invalid AWS WhatsApp template name or language")
	}
	bucket := strings.TrimSpace(parsed.Query["bucket"])
	if bucket != "" && !awsWhatsAppBucket.MatchString(bucket) {
		return nil, fmt.Errorf("invalid AWS WhatsApp staging bucket")
	}
	parameters, named, err := parseAWSWhatsAppParameters(parsed.QueryPayload)
	if err != nil {
		return nil, err
	}
	numbers := smsPhones(append(recipients, parsed.Query["to"]), 10, false)
	for index := range numbers {
		numbers[index] = "+" + numbers[index]
	}
	credentials := awsSigV4{accessKey: access, secretKey: secret, sessionToken: sessionToken,
		region: region, service: "social-messaging", host: "social-messaging." + region + ".amazonaws.com"}
	return &AWSWhatsAppTarget{credentials: credentials, fromID: fromID, bucket: bucket,
		template: template, language: language, parameters: parameters, named: named, recipients: numbers}, nil
}

func parseAWSWhatsAppParameters(mapping map[string]string) ([]awsWhatsAppParameter, bool, error) {
	var params []awsWhatsAppParameter
	var named, positional bool
	seen := map[string]bool{}
	for label, value := range mapping {
		parameter := awsWhatsAppParameter{index: label, kind: "text", text: value}
		if kind := strings.ToLower(label); kind == "body" || kind == "type" {
			parameter = awsWhatsAppParameter{index: value, kind: kind}
		}
		if !awsWhatsAppComponent.MatchString(parameter.index) || seen[parameter.index] {
			return nil, false, fmt.Errorf("invalid AWS WhatsApp template component")
		}
		seen[parameter.index] = true
		if parameter.index[0] >= '1' && parameter.index[0] <= '9' {
			positional = true
		} else {
			named = true
		}
		params = append(params, parameter)
	}
	if named && positional {
		return nil, false, fmt.Errorf("cannot mix positional and named AWS WhatsApp template parameters")
	}
	slices.SortFunc(params, func(a, b awsWhatsAppParameter) int {
		if positional && len(a.index) != len(b.index) {
			return cmp.Compare(len(a.index), len(b.index))
		}
		return strings.Compare(a.index, b.index)
	})
	return params, named, nil
}

func (target *AWSWhatsAppTarget) Send(body, title string, notifyType NotifyType) error {
	return target.SendWithAttachments(body, title, notifyType, nil)
}

func (target *AWSWhatsAppTarget) SendWithAttachments(body, title string, notifyType NotifyType, attachments []Attachment) error {
	body = mergeTitleBody(title, body)
	if len(target.recipients) == 0 {
		return fmt.Errorf("no AWS WhatsApp recipients")
	}
	if len(attachments) != 0 && target.bucket == "" {
		return fmt.Errorf("missing staging bucket for AWS WhatsApp attachments")
	}

	var messages []whatsAppMessageFields
	if target.template != "" {
		template := &whatsAppTemplate{Name: target.template, Language: map[string]string{"code": target.language}}
		if len(target.parameters) > 0 {
			component := whatsAppComponent{Type: "body"}
			for _, parameter := range target.parameters {
				text := whatsAppTemplateText{Type: "text", Text: parameter.text}
				switch parameter.kind {
				case "body":
					text.Text = body
				case "type":
					text.Text = string(notifyType)
				}
				if target.named {
					text.Name = parameter.index
				}
				component.Parameters = append(component.Parameters, text)
			}
			template.Components = []whatsAppComponent{component}
		}
		messages = append(messages, whatsAppMessageFields{Type: "template", Template: template})
	} else if body != "" {
		messages = append(messages, whatsAppMessageFields{Type: "text", Text: &struct {
			Body string `json:"body"`
		}{body}})
	}
	for index, attachment := range attachments {
		id, err := target.stageAttachment(index, attachment)
		if err != nil {
			return err
		}
		media := &whatsAppMedia{ID: id}
		switch mediaType, _, _ := strings.Cut(attachment.MIMEType, "/"); mediaType {
		case "image":
			messages = append(messages, whatsAppMessageFields{Type: "image", Image: media})
		case "audio":
			messages = append(messages, whatsAppMessageFields{Type: "audio", Audio: media})
		case "video":
			messages = append(messages, whatsAppMessageFields{Type: "video", Video: media})
		default:
			media.FileName = cmp.Or(attachment.Name, "attachment.dat")
			messages = append(messages, whatsAppMessageFields{Type: "document", Document: media})
		}
	}
	var outcome sendOutcome
	for _, recipient := range target.recipients {
		for index, message := range messages {
			id := recipient + "/" + strconv.Itoa(index)
			if target.isDelivered(id) {
				continue
			}
			err := target.sendMessage(recipient, message)
			outcome.record(err)
			if err == nil {
				target.markDelivered(id)
			}
		}
	}
	return outcome.err()
}

func (target *AWSWhatsAppTarget) sendMessage(recipient string, message whatsAppMessageFields) error {
	content, err := marshalProviderJSON(struct {
		Product string `json:"messaging_product"`
		To      string `json:"to"`
		whatsAppMessageFields
	}{"whatsapp", recipient, message})
	if err != nil {
		return err
	}
	payload := struct {
		OriginationID string `json:"originationPhoneNumberId"`
		APIVersion    string `json:"metaApiVersion"`
		Message       string `json:"message"`
	}{target.fromID, "v23.0", base64.StdEncoding.EncodeToString([]byte(content))}
	_, err = target.post("/v1/whatsapp/send", payload)
	return err
}

func (target *AWSWhatsAppTarget) stageAttachment(index int, attachment Attachment) (string, error) {
	memo := "attachment-" + strconv.Itoa(index)
	if id := target.recall(memo); id != "" {
		return id, nil
	}
	key := "apprise/" + strings.ReplaceAll(newUUIDv4(), "-", "")
	if err := target.s3(http.MethodPut, key, attachment); err != nil {
		return "", err
	}
	defer func() {
		if err := target.s3(http.MethodDelete, key, Attachment{}); err != nil {
			slog.Warn("Could not remove staged AWS WhatsApp attachment from S3")
		}
	}()
	payload := struct {
		OriginationID string `json:"originationPhoneNumberId"`
		Source        struct {
			Bucket string `json:"bucketName"`
			Key    string `json:"key"`
		} `json:"sourceS3File"`
	}{OriginationID: target.fromID}
	payload.Source.Bucket, payload.Source.Key = target.bucket, key
	result, err := target.post("/v1/whatsapp/media", payload)
	if err != nil {
		return "", err
	}
	id, _ := result["mediaId"].(string)
	if id == "" {
		return "", fmt.Errorf("missing AWS WhatsApp attachment media ID")
	}
	target.remember(memo, id)
	return id, nil
}

func (target *AWSWhatsAppTarget) post(path string, payload any) (map[string]any, error) {
	body, err := marshalProviderJSON(payload)
	if err != nil {
		return nil, err
	}
	attrs := map[string]string{"User-Agent": "Apprise", "Content-Type": "application/json"}
	headers := target.credentials.signRequest(http.MethodPost, path, sha256Hex(body), fixedTime(), attrs)
	spec := RequestSpec{Method: http.MethodPost, URL: "https://" + target.credentials.host + path, Headers: headers, Body: body}
	return sendSMSRequest(spec, http.StatusOK)
}

func (target *AWSWhatsAppTarget) s3(method, key string, attachment Attachment) error {
	signer := target.credentials
	signer.service = "s3"
	signer.host = target.bucket + ".s3." + signer.region + ".amazonaws.com"
	path := "/" + key
	const unsigned = "UNSIGNED-PAYLOAD"
	attrs := map[string]string{"User-Agent": "Apprise", "X-Amz-Content-Sha256": unsigned}
	if method == http.MethodPut {
		attrs["Content-Type"] = attachment.MIMEType
	}
	headers := signer.signRequest(method, path, unsigned, fixedTime(), attrs)
	spec := RequestSpec{Method: method, URL: "https://" + signer.host + path, Headers: headers, Body: string(attachment.Data)}
	req, err := spec.HTTPRequest()
	if err != nil {
		return err
	}
	resp, err := httpClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNoContent {
		return &HTTPStatusError{StatusCode: resp.StatusCode}
	}
	return nil
}
