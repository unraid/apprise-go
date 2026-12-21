package notify

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
)

var fireHydrantToken = regexp.MustCompile(`(?i)^[A-Z0-9_.=-]+$`)

const fireHydrantPriorityAnnotation = "signals.firehydrant.com/notification-priority"

type FireHydrantTarget struct {
	deliveryTracker
	token, action, level, priority, dedup, click string
	tags                                         []string
	annotations                                  map[string]string
	image                                        bool
}

func NewFireHydrantTarget(parsed *ParsedURL) (*FireHydrantTarget, error) {
	token := cmp.Or(parsed.Query["token"], parsed.Host)
	if !fireHydrantToken.MatchString(token) {
		return nil, fmt.Errorf("invalid FireHydrant token")
	}
	action, err := incidentChoice(parsed.Query["action"], "map", "trigger", "resolve")
	if err != nil {
		return nil, err
	}
	var level, priority string
	if strings.TrimSpace(parsed.Query["level"]) != "" {
		level, err = incidentChoice(parsed.Query["level"], "info", "warn", "error", "fatal")
		if err != nil {
			return nil, err
		}
	}
	if strings.TrimSpace(parsed.Query["priority"]) != "" {
		priority, err = incidentChoice(parsed.Query["priority"], "low", "medium", "high")
		if err != nil {
			return nil, err
		}
	}
	tags := parseDelimitedList(strings.NewReplacer("/", ",", "|", ",").Replace(parsed.Query["tags"]))
	return &FireHydrantTarget{
		token: token, action: action, level: level, priority: priority,
		dedup: strings.TrimSpace(parsed.Query["dedup"]), click: strings.TrimSpace(parsed.Query["click"]),
		tags: sortedUniqueTargets(tags), annotations: parsed.QueryAdd,
		image: parseBoolWithDefault(parsed.Query["image"], true),
	}, nil
}

func (target *FireHydrantTarget) deduplicationKey(title, body string) string {
	if target.dedup != "" {
		return target.dedup
	}
	if target.action == "trigger" {
		if key := target.recall("dedup"); key != "" {
			return key
		}
		key := newUUIDv4()
		target.remember("dedup", key)
		return key
	}
	firstLine, _, _ := strings.Cut(body, "\n")
	sum := sha256.Sum256([]byte(cmp.Or(title, strings.TrimSpace(firstLine))))
	return hex.EncodeToString(sum[:])
}

func (target *FireHydrantTarget) Send(body, title string, notifyType NotifyType) error {
	status := "OPEN"
	if target.action == "resolve" || (target.action == "map" && notifyType == NotifySuccess) {
		status = "CLOSED"
	}
	level := cmp.Or(target.level, map[NotifyType]string{NotifyWarning: "warn", NotifyFailure: "error"}[notifyType], "info")
	payload := map[string]any{
		"summary": cmp.Or(title, truncateByRunes(body, 255)), "body": body,
		"level": strings.ToUpper(level), "status": status, "idempotency_key": target.deduplicationKey(title, body),
	}
	annotations := make(map[string]string, len(target.annotations)+1)
	if target.priority != "" {
		annotations[fireHydrantPriorityAnnotation] = strings.ToUpper(target.priority)
	}
	for name, value := range target.annotations {
		annotations[name] = value
	}
	if len(annotations) != 0 {
		payload["annotations"] = annotations
	}
	if len(target.tags) > 0 {
		payload["tags"] = target.tags
	}
	if target.click != "" {
		payload["links"] = []map[string]string{{"href": target.click, "text": target.click}}
	}
	if target.image {
		if image := appriseImageURL(notifyType, "256x256"); image != "" {
			payload["images"] = []map[string]string{{"src": image, "alt": string(notifyType)}}
		}
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	return sendRequestAccepting(RequestSpec{
		Method: http.MethodPost, URL: "https://signals.firehydrant.com/v1/process/" + target.token,
		Headers: map[string]string{"User-Agent": "Apprise", "Content-Type": "application/json"},
		Body:    string(data),
	}, http.StatusOK, http.StatusCreated, http.StatusAccepted)
}

func sendRequestAccepting(spec RequestSpec, statuses ...int) error {
	request, err := spec.HTTPRequest()
	if err != nil {
		return err
	}
	response, err := httpClient().Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if !slices.Contains(statuses, response.StatusCode) {
		return &HTTPStatusError{StatusCode: response.StatusCode}
	}
	return nil
}

func truncateByRunes(value string, limit int) string {
	for offset := range value {
		if limit == 0 {
			return value[:offset]
		}
		limit--
	}
	return value
}
