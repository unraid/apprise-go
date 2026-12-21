package notify

import (
	"cmp"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var vkTokenPattern = regexp.MustCompile(`(?i)^[a-z0-9._-]{8,512}$`)
var vkPeerPattern = regexp.MustCompile(`^-?[0-9]+$`)
var vkPhotoTypes = []string{"image/jpeg", "image/png", "image/webp", "image/heic", "image/heif"}

type vkTarget struct {
	deliveryTracker
	token   string
	targets []string
	preview bool
}

func NewVKTarget(parsed *ParsedURL) (Sender, error) {
	if !vkTokenPattern.MatchString(parsed.Host) {
		return nil, fmt.Errorf("invalid VK access token")
	}
	var targets []string
	entries := append(splitPath(parsed.Path), parseDelimitedList(parsed.Query["to"])...)
	for _, target := range sortedUniqueTargets(entries) {
		if vkPeerPattern.MatchString(target) {
			targets = append(targets, target)
		}
	}
	return &vkTarget{token: parsed.Host, targets: targets,
		preview: parseBoolWithDefault(parsed.Query["preview"], true)}, nil
}

func (target *vkTarget) Send(body, title string, notifyType NotifyType) error {
	return target.SendWithAttachments(body, title, notifyType, nil)
}

func (target *vkTarget) SendWithAttachments(body, title string, _ NotifyType, attachments []Attachment) error {
	body = mergeTitleBody(title, body)
	if len(target.targets) == 0 {
		return fmt.Errorf("no valid VK peers")
	}
	var outcome sendOutcome
	for _, peer := range target.targets {
		for offset := 0; offset < max(1, len(attachments)); offset += 10 {
			key := peer + "/" + strconv.Itoa(offset)
			if target.isDelivered(key) {
				continue
			}
			batch := attachments[offset:min(offset+10, len(attachments))]
			message := ""
			if offset == 0 {
				message = body
			}
			err := target.sendBatch(peer, key, message, batch)
			outcome.record(err)
			if err != nil {
				break
			}
			target.markDelivered(key)
		}
	}
	return outcome.err()
}

func (target *vkTarget) sendBatch(peer, key, body string, attachments []Attachment) error {
	var media []string
	for _, attachment := range attachments {
		id, err := target.upload(peer, attachment)
		if err != nil {
			return err
		}
		media = append(media, id)
	}
	randomID := target.recall(key)
	if randomID == "" {
		value, err := rand.Int(rand.Reader, big.NewInt(1<<31-1))
		if err != nil {
			return err
		}
		randomID = strconv.FormatInt(value.Int64()+1, 10)
		target.remember(key, randomID)
	}
	var fields formFields
	fields.Set("peer_id", peer)
	fields.Set("random_id", randomID)
	if body != "" {
		fields.Set("message", body)
	}
	if len(media) != 0 {
		fields.Set("attachment", strings.Join(media, ","))
	}
	if !target.preview {
		fields.Set("dont_parse_links", "1")
	}
	return target.fetch("messages.send", fields, nil)
}

func (target *vkTarget) fetch(method string, fields formFields, responseData any) error {
	fields.Set("v", "5.199")
	return sendPushRequest(RequestSpec{
		Method: http.MethodPost, URL: "https://api.vk.ru/method/" + method, Body: fields.Encode(),
		Headers: map[string]string{"User-Agent": "Apprise", "Accept": "application/json", "Authorization": "Bearer " + target.token,
			"Content-Type": "application/x-www-form-urlencoded"},
	}, func(response *http.Response) error {
		if err := requirePushStatus(response, http.StatusOK); err != nil {
			return err
		}
		var envelope struct {
			Error    json.RawMessage `json:"error"`
			Response json.RawMessage `json:"response"`
		}
		if json.NewDecoder(response.Body).Decode(&envelope) != nil || len(envelope.Response) == 0 ||
			(len(envelope.Error) != 0 && string(envelope.Error) != "null" && string(envelope.Error) != "false" && string(envelope.Error) != "{}") {
			return fmt.Errorf("VK did not confirm the API request")
		}
		if responseData != nil {
			if err := json.Unmarshal(envelope.Response, responseData); err != nil {
				return fmt.Errorf("unexpected VK API response")
			}
		}
		return nil
	})
}

type vkMediaID struct {
	ID     json.Number `json:"id"`
	Owner  json.Number `json:"owner_id"`
	Access string      `json:"access_key"`
}

func (target *vkTarget) upload(peer string, attachment Attachment) (string, error) {
	photo := slices.Contains(vkPhotoTypes, attachment.MIMEType)
	var fields formFields
	fields.Set("peer_id", peer)
	lookup, partName, kind := "docs.getMessagesUploadServer", "file", "doc"
	if photo {
		lookup, partName, kind = "photos.getMessagesUploadServer", "photo", "photo"
	} else {
		fields.Set("type", "doc")
	}
	var server struct {
		URL string `json:"upload_url"`
	}
	if err := target.fetch(lookup, fields, &server); err != nil {
		return "", err
	}
	endpoint, err := url.Parse(server.URL)
	if err != nil || endpoint.Host == "" || endpoint.User != nil || (endpoint.Scheme != "https" && endpoint.Scheme != "http") {
		return "", fmt.Errorf("invalid VK upload URL")
	}
	attachment.Name = cmp.Or(attachment.Name, "attachment.dat")
	body, contentType, err := singleFileAttachmentBody(formFields{}, partName, attachment, true)
	if err != nil {
		return "", err
	}
	var uploaded struct {
		Photo  string      `json:"photo"`
		Server json.Number `json:"server"`
		Hash   string      `json:"hash"`
		File   string      `json:"file"`
	}
	err = sendPushRequest(RequestSpec{
		Method: http.MethodPost, URL: endpoint.String(), Body: body,
		Headers: map[string]string{"User-Agent": "Apprise", "Content-Type": contentType},
	}, func(response *http.Response) error {
		if err := requirePushStatus(response, http.StatusOK); err != nil {
			return err
		}
		if json.NewDecoder(response.Body).Decode(&uploaded) != nil {
			return fmt.Errorf("invalid VK upload response")
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	var saved vkMediaID
	fields = formFields{}
	if photo {
		if uploaded.Photo == "" || uploaded.Photo == "[]" {
			return "", fmt.Errorf("VK upload returned no photo")
		}
		fields.Set("photo", uploaded.Photo)
		if uploaded.Server != "" {
			fields.Set("server", uploaded.Server.String())
		}
		if uploaded.Hash != "" {
			fields.Set("hash", uploaded.Hash)
		}
		var photos []vkMediaID
		if err := target.fetch("photos.saveMessagesPhoto", fields, &photos); err != nil {
			return "", err
		}
		if len(photos) > 0 {
			saved = photos[0]
		}
	} else {
		if uploaded.File == "" {
			return "", fmt.Errorf("VK upload returned no document")
		}
		fields.Set("file", uploaded.File)
		fields.Set("title", attachment.Name)
		var result struct {
			Doc vkMediaID `json:"doc"`
		}
		if err := target.fetch("docs.save", fields, &result); err != nil {
			return "", err
		}
		saved = result.Doc
	}
	if saved.ID == "" || saved.Owner == "" {
		return "", fmt.Errorf("VK did not return saved media identifiers")
	}
	value := kind + saved.Owner.String() + "_" + saved.ID.String()
	if saved.Access != "" {
		value += "_" + saved.Access
	}
	return value, nil
}
