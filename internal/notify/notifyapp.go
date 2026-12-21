package notify

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"unicode"
)

var notifyAppDevicePattern = regexp.MustCompile(`(?i)^[a-z0-9_-]+$`)

type notifyAppTarget struct {
	device string
	token  string
	thread string
	image  bool
	urgent bool
}

func NewNotifyAppTarget(parsed *ParsedURL) (Sender, error) {
	if !notifyAppDevicePattern.MatchString(parsed.Host) {
		return nil, fmt.Errorf("invalid Notify! device")
	}
	parts := splitPath(parsed.Path)
	token := parsed.Query["token"]
	if len(parts) != 0 {
		token = cmp.Or(token, parts[0])
	}
	if token == "" || strings.TrimLeftFunc(token, unicode.IsSpace) != token {
		return nil, fmt.Errorf("invalid Notify! token")
	}
	return &notifyAppTarget{
		device: parsed.Host, token: strings.TrimSpace(token),
		thread: strings.TrimSpace(parsed.Query["thread"]),
		image:  parseBoolWithDefault(parsed.Query["image"], true),
		urgent: parseBoolWithDefault(parsed.Query["urgent"], false),
	}, nil
}

func (target *notifyAppTarget) Send(body, title string, notifyType NotifyType) error {
	payload := map[string]any{"text": body}
	if title != "" {
		payload["title"] = title
	}
	if target.image {
		if icon := appriseImageURL(notifyType, "128x128"); icon != "" {
			payload["iconUrl"] = icon
		}
	}
	if target.thread != "" {
		payload["groupType"] = target.thread
	}
	if target.urgent {
		payload["timeSensitive"] = true
	}
	query := url.Values{"token": {target.token}}
	return postPushJSON("https://push.getnotifyapp.com/notify-json/"+target.device+"?"+query.Encode(), newPushHeaders(), payload, func(response *http.Response) error {
		if err := requirePushStatus(response, http.StatusOK); err != nil {
			return err
		}
		var result struct {
			Failed    int `json:"failureCount"`
			Succeeded int `json:"successCount"`
		}
		if json.NewDecoder(response.Body).Decode(&result) == nil && result.Failed != 0 && result.Succeeded == 0 {
			return fmt.Errorf("no Notify! devices accepted the notification")
		}
		return nil
	})
}
