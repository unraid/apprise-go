package notify

import (
	"cmp"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"github.com/unraid/apprise-go/internal/version"
)

var anypushTokenPattern = regexp.MustCompile(`(?i)^[a-z2-7]{24,52}$`)
var anypushClickPattern = regexp.MustCompile(`(?i)^https?://\S+$`)

type anypushTarget struct {
	deliveryTracker
	token    string
	priority string
	click    string
}

func NewAnypushTarget(parsed *ParsedURL) (Sender, error) {
	token := cmp.Or(parsed.Query["token"], parsed.Host)
	if !anypushTokenPattern.MatchString(token) {
		return nil, fmt.Errorf("invalid anypush channel token")
	}
	priority := "normal"
	if value := parsed.Query["priority"]; value != "" {
		names := []string{"low", "min", "normal", "default", "moderate", "high", "max", "urgent", "emergency"}
		levels := []string{"low", "low", "normal", "normal", "normal", "high", "high", "high", "high"}
		index := matchPushChoice(value, names)
		if index < 0 {
			return nil, fmt.Errorf("invalid anypush priority")
		}
		priority = levels[index]
	}
	click := parsed.Query["url"]
	if click != "" && !anypushClickPattern.MatchString(click) {
		return nil, fmt.Errorf("invalid anypush link URL")
	}
	return &anypushTarget{token: strings.ToLower(token), priority: priority, click: click}, nil
}

func (target *anypushTarget) Send(body, title string, _ NotifyType) error {
	payload := map[string]string{"message": body, "priority": target.priority}
	if title != "" {
		payload["title"] = title
	}
	if target.click != "" {
		payload["url"] = target.click
	}
	const key = "idempotency_key"
	idempotencyKey := target.recall(key)
	if idempotencyKey == "" {
		idempotencyKey = newUUIDv4()
		target.remember(key, idempotencyKey)
	}
	headers := newPushHeaders()
	headers["User-Agent"] = "anypush-apprise/" + version.UpstreamVersion
	headers["Idempotency-Key"] = idempotencyKey
	return postPushJSON("https://anypush.app/h/"+target.token, headers, payload, func(response *http.Response) error {
		return requirePushStatus(response, http.StatusOK, http.StatusAccepted)
	})
}
