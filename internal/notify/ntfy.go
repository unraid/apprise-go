package notify

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
)

const ntfyCloudURL = "https://ntfy.sh/"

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
	notifyFormat string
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

	mode := NtfyMode(strings.ToLower(strings.TrimSpace(target.Query["mode"])))
	if mode == "" {
		mode = NtfyModeCloud
		if user != "" || password != "" || (validHost && len(pathTopics) != 0) {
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
	topics = sortedUniqueTargets(topics)

	includeImage := parseBool(target.Query["image"], true)
	token := strings.TrimSpace(target.Query["token"])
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

	notifyFormat := normalizeNotifyFormat(targetNotifyFormat(target))
	if notifyFormat == "" {
		notifyFormat = "text"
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
		notifyFormat: notifyFormat,
		priority:     strings.TrimSpace(target.Query["priority"]),
		delay:        strings.TrimSpace(target.Query["delay"]),
		click:        strings.TrimSpace(target.Query["click"]),
		email:        strings.TrimSpace(target.Query["email"]),
		// Upstream renamed this to xtags and keeps tags as a legacy alias.
		tags:     parseDelimitedList(cmp.Or(target.Query["xtags"], target.Query["tags"])),
		actions:  strings.TrimSpace(target.Query["actions"]),
		attach:   strings.TrimSpace(target.Query["attach"]),
		filename: strings.TrimSpace(target.Query["filename"]),
	}, nil
}

func (n *NtfyTarget) BuildRequest(body, title string, notifyType NotifyType) (RequestSpec, error) {
	return n.buildRequest(body, title, notifyType, nil)
}

// buildRequest builds one request. With an attachment the file's bytes are the
// body, the topic moves into the path and the message metadata into the query
// string — ntfy has no envelope to put a file inside.
func (n *NtfyTarget) buildRequest(body, title string, notifyType NotifyType, attachment *Attachment) (RequestSpec, error) {
	if len(n.topics) == 0 {
		return RequestSpec{}, fmt.Errorf("no topics")
	}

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

		urlStr = strings.TrimRight(urlStr, "/") + "/" + n.topics[0] + "?" + query.Encode()
		requestBody = string(attachment.Data)
		contentType = ""
	} else {
		payload := map[string]any{
			"topic":   n.topics[0],
			"title":   title,
			"message": body,
		}
		if n.attach != "" {
			payload["attach"] = n.attach
			if n.filename != "" {
				payload["filename"] = n.filename
			}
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

	_ = notifyType
	if n.includeImage {
		icon := n.avatarURL
		if icon == "" {
			icon = appriseImageURL(notifyType, "256x256")
		}
		headers["X-Icon"] = icon
	}
	if n.notifyFormat == "markdown" {
		headers["X-Markdown"] = "yes"
	}
	if n.priority != "" && strings.ToLower(n.priority) != "default" {
		headers["X-Priority"] = n.priority
	}
	if n.delay != "" {
		headers["X-Delay"] = n.delay
	}
	if n.click != "" {
		headers["X-Click"] = n.click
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

// SendWithAttachments posts one request per file. Only the first carries the
// message text; repeating it under every attachment would notify twice.
func (n *NtfyTarget) SendWithAttachments(body, title string, notifyType NotifyType, attachments []Attachment) error {
	// Upstream keeps going after a failed target; see sendOutcome.
	var outcome sendOutcome
	if len(attachments) == 0 {
		spec, err := n.buildRequest(body, title, notifyType, nil)
		if err != nil {
			return err
		}

		return SendRequest(spec)
	}

	for index := range attachments {
		messageBody, messageTitle := "", ""
		if index == 0 {
			messageBody, messageTitle = body, title
		}

		spec, err := n.buildRequest(messageBody, messageTitle, notifyType, &attachments[index])
		if err != nil {
			return err
		}
		outcome.record(n.sendTrackedRequestFor(spec, "SendWithAttachments:0", body, title, notifyType, attachments, index))
	}

	return outcome.err()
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
		host = fmt.Sprintf("%s:%d", host, n.target.Port)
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
