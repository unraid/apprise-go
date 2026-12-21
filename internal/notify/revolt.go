package notify

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var stoatChannelPattern = regexp.MustCompile(`(?i)^[a-z0-9_-]+$`)

type RevoltTarget struct {
	deliveryTracker
	endpoint      string
	throttleUntil time.Time
	botToken      string
	targets       []string
	iconURL       string
	link          string
	format        string
}

func NewRevoltSender(parsed *ParsedURL) (Sender, error) {
	return NewRevoltTarget(parsed)
}

func revoltURLParts(parsed *ParsedURL) (string, string, []string) {
	targets := splitPath(parsed.Path)
	mode := strings.ToLower(strings.TrimSpace(parsed.Query["mode"]))
	if mode == "" {
		mode = "cloud"
		if len(targets) > 1 && isValidHostname(parsed.Host) {
			mode = "private"
		}
	}
	token := parsed.Host
	if mode == "private" {
		token = ""
		if len(targets) != 0 {
			token, targets = targets[0], targets[1:]
		}
	}
	targets = append(targets, parseDelimitedList(parsed.Query["to"])...)
	targets = append(targets, parseDelimitedList(parsed.Query["channel"])...)
	return mode, token, targets
}

func NewRevoltTarget(parsed *ParsedURL) (*RevoltTarget, error) {
	mode, token, targets := revoltURLParts(parsed)
	endpoint := "https://api.stoat.chat/"
	switch mode {
	case "cloud":
	case "private":
		if !isValidHostname(parsed.Host) && net.ParseIP(parsed.Host) == nil {
			return nil, fmt.Errorf("invalid Stoat server hostname")
		}
		domain := strings.ToLower(parsed.Host)
		if domain == "stoat.chat" || domain == "revolt.chat" ||
			strings.HasSuffix(domain, ".stoat.chat") || strings.HasSuffix(domain, ".revolt.chat") {
			break
		}
		protocol := "http"
		if parsed.Scheme == "stoats" || parsed.Scheme == "revolts" {
			protocol = "https"
		}
		host := parsed.Host
		if parsed.Port != 0 {
			host = net.JoinHostPort(host, strconv.Itoa(parsed.Port))
		} else if strings.Contains(host, ":") {
			host = "[" + host + "]"
		}
		path := strings.Trim(cmp.Or(parsed.Query["path"], "/api/"), "/")
		if path != "" {
			path += "/"
		}
		apiURL := url.URL{Scheme: protocol, Host: host, Path: "/" + path}
		endpoint = apiURL.String()
	default:
		return nil, fmt.Errorf("invalid Stoat mode")
	}
	token = strings.TrimSpace(cmp.Or(parsed.Query["bot_token"], token))
	if token == "" || strings.ContainsAny(token, "\r\n") {
		return nil, fmt.Errorf("invalid Stoat bot token")
	}
	var channels []string
	for _, id := range sortedUniqueTargets(targets) {
		if stoatChannelPattern.MatchString(id) {
			channels = append(channels, id)
		}
	}
	return &RevoltTarget{
		endpoint: endpoint, botToken: token, targets: channels,
		iconURL: strings.TrimSpace(parsed.Query["icon_url"]),
		link:    strings.TrimSpace(parsed.Query["url"]),
		format:  targetNotifyFormat(parsed),
	}, nil
}

func (r *RevoltTarget) Send(body, title string, notifyType NotifyType) error {
	spec, err := r.BuildRequest(body, title, notifyType)
	if err != nil {
		return err
	}
	var outcome sendOutcome
	for _, target := range r.targets {
		if r.isDelivered(target) {
			continue
		}
		spec.URL = r.endpoint + "channels/" + target + "/messages"
		err := r.sendMessage(spec)
		outcome.record(err)
		if err == nil {
			r.markDelivered(target)
		}
	}
	return outcome.err()
}

func (r *RevoltTarget) sendMessage(spec RequestSpec) error {
	var err error
	for range 2 {
		if delay := time.Until(r.throttleUntil); delay > 0 {
			if deadline := currentNotificationDeadline(); !deadline.IsZero() && time.Until(deadline) <= delay {
				return fmt.Errorf("rate limit from Stoat exceeds notification deadline")
			}
			time.Sleep(delay)
		}
		retry := false
		err = sendPushRequest(spec, func(response *http.Response) error {
			remaining := response.Header.Get("X-RateLimit-Remaining")
			reset, parseErr := strconv.ParseInt(response.Header.Get("X-RateLimit-Reset-After"), 10, 32)
			if remaining == "0" && parseErr == nil && reset > 0 {
				r.throttleUntil = time.Now().Add(time.Duration(reset)*time.Millisecond + 2*time.Second)
			} else {
				r.throttleUntil = time.Time{}
			}
			retry = response.StatusCode == http.StatusTooManyRequests
			return requirePushStatus(response, http.StatusOK, http.StatusNoContent)
		})
		if !retry {
			return err
		}
	}
	return err
}

func (r *RevoltTarget) BuildRequest(body, title string, notifyType NotifyType) (RequestSpec, error) {
	if len(r.targets) == 0 {
		return RequestSpec{}, fmt.Errorf("missing targets")
	}

	iconURL := r.iconURL
	if iconURL == "" {
		iconURL = appriseImageURL(notifyType, "256x256")
	}

	content := body
	if strings.TrimSpace(title) != "" {
		content = title + "\n" + body
	}
	payload := map[string]any{
		"content": content,
	}
	if r.format == "markdown" {
		embed := map[string]any{
			"title":       nil,
			"description": body,
			"colour":      appriseColor(notifyType),
			"replies":     nil,
		}
		if strings.TrimSpace(title) != "" {
			title = runePrefix(title, 100)
			embed["title"] = title
		}
		if iconURL != "" {
			embed["icon_url"] = iconURL
		}
		if r.link != "" {
			embed["url"] = r.link
		}
		payload = map[string]any{
			"embeds": []any{embed},
		}
	}

	data, err := json.Marshal(payload)
	if err != nil {
		return RequestSpec{}, err
	}

	endpoint := r.endpoint + "channels/" + r.targets[0] + "/messages"

	return RequestSpec{
		Method: "POST",
		URL:    endpoint,
		Headers: map[string]string{
			"User-Agent":   "Apprise",
			"Accept":       "application/json; charset=utf-8",
			"Content-Type": "application/json; charset=utf-8",
			"X-Bot-Token":  r.botToken,
		},
		Body: string(data),
	}, nil
}
