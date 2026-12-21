package notify

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

var sparetextHostedKey = regexp.MustCompile(`(?i)^spt_[a-z0-9]+_`)
var sparetextHost = regexp.MustCompile(`(?i)^(?:www\.)?sparetext\.dev\.?$`)

type SparetextTarget struct {
	deliveryTracker
	key, device, endpoint, authorization string
	batchSize                            int
	recipients                           []string
}

func sparetextURLInputs(parsed *ParsedURL) (mode, key string, entries []string) {
	entries = splitPath(parsed.Path)
	key = parsed.Query["key"]
	host := parsed.Host
	official := sparetextHost.MatchString(host)
	mode = strings.ToLower(strings.TrimSpace(parsed.Query["mode"]))
	if mode == "" {
		_, phone := normalizePhone(host)
		switch {
		case official || sparetextHostedKey.MatchString(host):
			mode = "cloud"
		case parsed.User != "" || parsed.Password != "" || parsed.Port != 0:
			mode = "private"
		case isValidHostname(host) && !phone &&
			(key != "" || !smsTunnelToken.MatchString(host) || (len(entries) != 0 && sparetextHostedKey.MatchString(entries[0]))):
			mode = "private"
		default:
			mode = "cloud"
		}
	}
	switch mode {
	case "private":
		if key == "" && len(entries) > 0 {
			key, entries = entries[0], entries[1:]
		}
	case "cloud":
		switch {
		case key != "":
			if !official {
				entries = append([]string{host}, entries...)
			}
		case !official:
			key = host
		case len(entries) != 0:
			key, entries = entries[0], entries[1:]
		}
	}
	return mode, key, entries
}

func applySparetextOverrides(parsed *ParsedURL, values map[string]SchemaValue) {
	mode, key, entries := sparetextURLInputs(parsed)
	values["mode"] = schemaValueString(mode)
	if key != "" {
		values["apikey"] = schemaValueString(key)
	} else {
		delete(values, "apikey")
	}
	if mode == "cloud" {
		values["host"] = schemaValueAny(nil)
	}
	targets := append(entries, parseDelimitedList(parsed.Query["to"])...)
	values["targets"] = schemaValueList(append([]string{}, targets...))
}

func NewSparetextTarget(parsed *ParsedURL) (*SparetextTarget, error) {
	mode, key, entries := sparetextURLInputs(parsed)
	host := parsed.Host
	endpoint := "https://sparetext.dev/api/v1"
	authorization := ""
	switch mode {
	case "private":
		if !isValidHostname(host) {
			return nil, fmt.Errorf("private Sparetext mode requires a valid host")
		}
		scheme := "http"
		if parsed.Scheme == "sparetexts" {
			scheme = "https"
		}
		if parsed.Port != 0 {
			host = net.JoinHostPort(strings.Trim(host, "[]"), strconv.Itoa(parsed.Port))
		} else if strings.Contains(host, ":") {
			host = "[" + strings.Trim(host, "[]") + "]"
		}
		endpoint = scheme + "://" + host + "/api/v1"
		if parsed.User != "" || parsed.Password != "" {
			authorization = basicAuthHeader(parsed.User, parsed.Password)
		}
	case "cloud":
	default:
		return nil, fmt.Errorf("invalid Sparetext mode")
	}
	if !smsTunnelToken.MatchString(key) {
		return nil, fmt.Errorf("invalid Sparetext API key")
	}
	device := strings.TrimSpace(parsed.Query["device"])
	if device != "" && !smsTunnelToken.MatchString(device) {
		return nil, fmt.Errorf("invalid Sparetext device")
	}
	batchSize := 1
	if parseBool(parsed.Query["batch"], true) {
		batchSize = 100
	}
	return &SparetextTarget{key: key, device: device, endpoint: endpoint, authorization: authorization,
		batchSize: batchSize, recipients: smsPhones(append(entries, parsed.Query["to"]), 10, true)}, nil
}

func (target *SparetextTarget) Send(body, title string, kind NotifyType) error {
	return target.SendWithAttachments(body, title, kind, nil)
}

func (target *SparetextTarget) SendWithAttachments(body, title string, _ NotifyType, attachments []Attachment) error {
	body = mergeTitleBody(title, body)
	if len(target.recipients) == 0 {
		return fmt.Errorf("no Sparetext recipients")
	}

	var media []string
	for position, attachment := range attachments {
		mime := strings.ToLower(attachment.MIMEType)
		switch mime {
		case "image/png", "image/jpeg", "image/gif":
		default:
			continue
		}
		if len(attachment.Data) == 0 || len(attachment.Data) > 5*1024*1024 {
			return fmt.Errorf("invalid Sparetext attachment size")
		}
		key := "media-" + strconv.Itoa(position)
		id := target.recall(key)
		if id == "" {
			result, err := target.post("/media", mime, string(attachment.Data), "")
			if err != nil {
				return err
			}
			responseMedia, _ := result["media"].(map[string]any)
			id, _ = responseMedia["id"].(string)
			if id == "" {
				return fmt.Errorf("missing media ID in Sparetext attachment upload response")
			}
			target.remember(key, id)
		}
		media = append(media, id)
	}
	if body == "" && len(media) == 0 {
		return fmt.Errorf("no Sparetext message body or images")
	}

	var outcome sendOutcome
	for index := 0; index < len(target.recipients); index += target.batchSize {
		batch := target.recipients[index:min(index+target.batchSize, len(target.recipients))]
		for mediaIndex := 0; mediaIndex < max(len(media), 1); mediaIndex += 3 {
			key := "message-" + strconv.Itoa(index) + "-" + strconv.Itoa(mediaIndex)
			if target.isDelivered(key) {
				continue
			}
			text := ""
			if mediaIndex == 0 {
				text = body
			}
			group := media[mediaIndex:min(mediaIndex+3, len(media))]
			err := target.sendMessage(key, batch, text, group)
			outcome.record(err)
			if err != nil {
				break
			}
			target.markDelivered(key)
		}
	}
	return outcome.err()
}

func (target *SparetextTarget) sendMessage(key string, batch []string, text string, media []string) error {
	data, err := json.Marshal(struct {
		To     []string `json:"to"`
		Text   string   `json:"text"`
		Media  []string `json:"media,omitempty"`
		Device string   `json:"deviceId,omitempty"`
	}{batch, text, media, target.device})
	if err != nil {
		return err
	}
	idempotency := target.recall(key)
	if idempotency == "" {
		idempotency = newUUIDv4()
		target.remember(key, idempotency)
	}
	_, err = target.post("/messages", "application/json", string(data), idempotency)
	return err
}

func (target *SparetextTarget) post(path, contentType, data, idempotency string) (map[string]any, error) {
	headers := map[string]string{"User-Agent": "Apprise", "Accept": "application/json",
		"Content-Type": contentType, "x-api-key": target.key}
	if target.authorization != "" {
		headers["Authorization"] = target.authorization
	}
	if idempotency != "" {
		headers["Idempotency-Key"] = idempotency
	}
	spec := RequestSpec{Method: http.MethodPost, URL: target.endpoint + path, Headers: headers, Body: data}
	req, err := spec.HTTPRequest()
	if err != nil {
		return nil, err
	}
	resp, err := httpClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusAccepted {
		return nil, &HTTPStatusError{StatusCode: resp.StatusCode}
	}
	var result map[string]any
	if json.NewDecoder(resp.Body).Decode(&result) != nil {
		return nil, nil
	}
	return result, nil
}
