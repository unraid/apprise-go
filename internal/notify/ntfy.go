package notify

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const ntfyCloudURL = "https://ntfy.sh/"
const ntfyJSONSizeLimit = 8000

var ntfyTopicPattern = regexp.MustCompile(`(?i)^[a-z0-9_-]{1,64}$`)

type NtfyMode string

const (
	NtfyModeCloud   NtfyMode = "cloud"
	NtfyModePrivate NtfyMode = "private"
)

type NtfyTarget struct {
	deliveryTracker
	target       *ParsedURL
	mode         NtfyMode
	topics       []string
	includeImage bool
	avatarURL    string
	authType     string
	user         string
	password     string
	token        string
	priority     string
	delay        string
	click        string
	email        string
	tags         []string
	actions      string
	attach       string
	filename     string
}

func NewNtfyTarget(target *ParsedURL) (*NtfyTarget, error) {
	pathTopics := splitPath(target.Path)
	validHost := isValidHostname(strings.TrimSpace(target.Host))
	user := strings.TrimSpace(target.User)
	password := target.Password
	token := strings.TrimSpace(target.Query["token"])

	mode := NtfyMode(strings.ToLower(strings.TrimSpace(target.Query["mode"])))
	if mode == "" {
		mode = NtfyModeCloud
		// A path with a query token can identify a private destination. An
		// invalid server hostname must not reroute its credentials to ntfy.sh.
		if user != "" || password != "" || (len(pathTopics) != 0 && (validHost || token != "")) {
			mode = NtfyModePrivate
		}
	}

	topics := append(pathTopics, parseDelimitedList(target.Query["to"])...)
	switch mode {
	case NtfyModePrivate:
		if !validHost {
			return nil, fmt.Errorf("invalid hostname for a private ntfy server")
		}
	case NtfyModeCloud:
		if target.Host != "" && !strings.Contains(strings.ToLower(target.Host), "ntfy.sh") {
			topics = append(topics, target.Host)
		}
	default:
		return nil, fmt.Errorf("invalid ntfy mode")
	}
	topics = slices.DeleteFunc(sortedUniqueTargets(topics), func(topic string) bool {
		return !ntfyTopicPattern.MatchString(topic)
	})

	includeImage := parseBool(target.Query["image"], true)
	authType := strings.ToLower(strings.TrimSpace(target.Query["auth"]))
	if authType == "" {
		authType = "basic"
		if token != "" || (password == "" && strings.HasPrefix(strings.ToLower(user), "tk_") && len(user) > len("tk_")) {
			authType = "token"
		}
	}
	switch authType {
	case "token":
		token = cmp.Or(token, password, user)
	case "basic":
	default:
		return nil, fmt.Errorf("invalid ntfy authentication type")
	}

	return &NtfyTarget{
		target:       target,
		mode:         mode,
		topics:       topics,
		includeImage: includeImage,
		avatarURL:    strings.TrimSpace(target.Query["avatar_url"]),
		authType:     authType,
		user:         user,
		password:     password,
		token:        token,
		priority:     ntfyPriority(target.Query["priority"]),
		delay:        strings.TrimSpace(target.Query["delay"]),
		click:        strings.TrimSpace(target.Query["click"]),
		email:        strings.TrimSpace(target.Query["email"]),
		// Upstream renamed this to xtags and keeps tags as a legacy alias.
		tags:     sortedUniqueTargets(parseDelimitedList(cmp.Or(target.Query["xtags"], target.Query["tags"]))),
		actions:  strings.TrimSpace(target.Query["actions"]),
		attach:   strings.TrimSpace(target.Query["attach"]),
		filename: strings.TrimSpace(target.Query["filename"]),
	}, nil
}

func (n *NtfyTarget) BuildRequest(body, title string, notifyType NotifyType) (RequestSpec, error) {
	if len(n.topics) == 0 {
		return RequestSpec{}, fmt.Errorf("no ntfy topics")
	}
	return n.buildRequest(n.topics[len(n.topics)-1], body, title, notifyType, nil)
}

// buildRequest builds one request. With an attachment the file's bytes are the
// body, the topic moves into the path and the message metadata into the query
// string — ntfy has no envelope to put a file inside.
func (n *NtfyTarget) buildRequest(topic, body, title string, notifyType NotifyType, attachment *Attachment) (RequestSpec, error) {
	urlStr, err := n.notifyURL()
	if err != nil {
		return RequestSpec{}, err
	}

	requestBody := ""
	contentType := "application/json"

	if attachment != nil {
		query := url.Values{}
		query.Set("filename", attachment.Name)
		if title != "" {
			query.Set("title", title)
		}
		if body != "" {
			query.Set("message", body)
		}

		urlStr = strings.TrimRight(urlStr, "/") + "/" + topic + "?" + query.Encode()
		requestBody = string(attachment.Data)
		contentType = ""
	} else {
		payload := map[string]string{"topic": topic}
		if title != "" {
			payload["title"] = title
		}
		if body != "" {
			payload["message"] = body
		}
		if n.attach != "" {
			payload["attach"] = n.attach
			if n.filename != "" {
				payload["filename"] = n.filename
			}
		}

		if ntfyJSONSize(payload) > ntfyJSONSizeLimit {
			text := body
			if title != "" {
				text = title + "\n" + text
			}
			return n.buildRequest(topic, "", "", notifyType, &Attachment{
				Name: newUUIDv4() + ".txt",
				Data: []byte(text),
			})
		}
		data, err := json.Marshal(payload)
		if err != nil {
			return RequestSpec{}, err
		}
		requestBody = string(data)
	}

	headers := map[string]string{
		"User-Agent": "Apprise",
		"Accept":     "*/*",
	}
	if contentType != "" {
		headers["Content-Type"] = contentType
	}

	if n.authType == "token" {
		if n.token == "" {
			return RequestSpec{}, fmt.Errorf("missing ntfy token")
		}
		headers["Authorization"] = "Bearer " + n.token
	} else if n.user != "" || n.password != "" {
		headers["Authorization"] = basicAuthHeader(n.user, n.password)
	}

	if n.includeImage {
		icon := n.avatarURL
		if icon == "" {
			icon = appriseImageURL(notifyType, "256x256")
		}
		if icon != "" {
			headers["X-Icon"] = icon
		}
	}
	if targetNotifyFormat(n.target) == "markdown" {
		headers["X-Markdown"] = "yes"
	}
	if n.priority != "" {
		headers["X-Priority"] = n.priority
	}
	if n.delay != "" {
		headers["X-Delay"] = n.delay
	}
	if n.click != "" {
		headers["X-Click"] = awsQuote(n.click, ":/?@&=#")
	}
	if n.email != "" {
		headers["X-Email"] = n.email
	}
	if len(n.tags) > 0 {
		headers["X-Tags"] = strings.Join(n.tags, ",")
	}
	if n.actions != "" {
		headers["X-Actions"] = n.actions
	}

	return RequestSpec{
		Method:  "POST",
		URL:     urlStr,
		Headers: headers,
		Body:    requestBody,
	}, nil
}

func (n *NtfyTarget) Send(body, title string, notifyType NotifyType) error {
	return n.SendWithAttachments(body, title, notifyType, nil)
}

// SendWithAttachments delivers every file to each topic. A failure leaves that
// topic's remaining files for a retry and does not interrupt other topics.
func (n *NtfyTarget) SendWithAttachments(body, title string, notifyType NotifyType, attachments []Attachment) error {
	if len(n.topics) == 0 {
		return fmt.Errorf("no ntfy topics")
	}
	var outcome sendOutcome
	for _, topic := range slices.Backward(n.topics) {
		if n.isDelivered(topic) {
			continue
		}
		err := n.sendTopic(topic, body, title, notifyType, attachments)
		outcome.record(err)
		if err == nil {
			n.markDelivered(topic)
		}
	}
	return outcome.err()
}

func (n *NtfyTarget) sendTopic(topic, body, title string, notifyType NotifyType, attachments []Attachment) error {
	if len(attachments) == 0 {
		return n.sendRequest(topic, body, title, notifyType, nil)
	}
	for index := range attachments {
		key := "attachment:" + topic + ":" + strconv.Itoa(index)
		if n.isDelivered(key) {
			continue
		}
		messageBody, messageTitle := "", ""
		if index == 0 {
			messageBody, messageTitle = body, title
		}
		if err := n.sendRequest(topic, messageBody, messageTitle, notifyType, &attachments[index]); err != nil {
			return err
		}
		n.markDelivered(key)
	}
	return nil
}

func (n *NtfyTarget) sendRequest(topic, body, title string, kind NotifyType, attachment *Attachment) error {
	spec, err := n.buildRequest(topic, body, title, kind, attachment)
	if err != nil {
		return err
	}
	request, err := spec.HTTPRequest()
	if err != nil {
		return err
	}
	response, err := httpClient().Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return &HTTPStatusError{StatusCode: response.StatusCode}
	}
	return nil
}

// ntfyJSONSize counts Python's ASCII JSON body, including spaces between
// fields. Unicode escape expansion can trigger the attachment fallback even
// when the UTF-8 message itself fits.
func ntfyJSONSize(payload map[string]string) int {
	size := 2 + 2*(len(payload)-1)
	for key, value := range payload {
		size += len(key) + 6
		for _, char := range value {
			switch {
			case char == '"' || char == '\\' || strings.ContainsRune("\b\f\n\r\t", char):
				size += 2
			case char < 0x20 || char >= 0x7f && char <= 0xffff:
				size += 6
			case char > 0xffff:
				size += 12
			default:
				size++
			}
		}
	}
	return size
}

func ntfyPriority(raw string) string {
	value := strings.ToLower(raw)
	for _, choice := range []struct{ prefix, priority string }{
		{"mi", "min"}, {"ma", "max"}, {"l", "low"}, {"mo", "low"}, {"h", "high"}, {"e", "max"},
		{"1", "min"}, {"2", "low"}, {"4", "high"}, {"5", "max"},
	} {
		if strings.HasPrefix(value, choice.prefix) {
			return choice.priority
		}
	}
	return ""
}

func (n *NtfyTarget) notifyURL() (string, error) {
	if n.mode == NtfyModeCloud {
		return ntfyCloudURL, nil
	}

	scheme := "http"
	if strings.ToLower(n.target.Scheme) == "ntfys" {
		scheme = "https"
	}

	host := n.target.Host
	if host == "" {
		return "", fmt.Errorf("missing host")
	}

	if n.target.Port != 0 {
		host = net.JoinHostPort(host, strconv.Itoa(n.target.Port))
	} else if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}

	u := url.URL{Scheme: scheme, Host: host, Path: "/"}
	return u.String(), nil
}

func parseBool(value string, fallback bool) bool {
	normalized := strings.ToLower(strings.TrimSpace(value))
	switch normalized {
	case "1", "true", "yes", "on", "y":
		return true
	case "0", "false", "no", "off", "n":
		return false
	default:
		return fallback
	}
}
