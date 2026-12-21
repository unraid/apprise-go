package notify

import (
	"fmt"
	"regexp"
	"strings"
)

var opushKeyPattern = regexp.MustCompile(`^[0-9A-Za-z]{22}$`)

type opushTarget struct {
	deliveryTracker
	parsed    *ParsedURL
	endpoints []string
	image     bool
	options   map[string]string
}

func NewOpushTarget(parsed *ParsedURL) (Sender, error) {
	targets := append([]string{parsed.Host}, splitPath(parsed.Path)...)
	targets = sortedUniqueTargets(append(targets, parseDelimitedList(parsed.Query["to"])...))
	if len(targets) == 0 {
		return nil, fmt.Errorf("missing Opush target")
	}
	var devices, channels []string
	for _, target := range targets {
		key := strings.TrimPrefix(target, "#")
		channel := key != target
		if strings.HasPrefix(key, "%23") {
			key, channel = key[3:], true
		}
		if opushKeyPattern.MatchString(key) {
			if channel {
				channels = append(channels, "c/"+key)
			} else {
				devices = append(devices, key)
			}
		}
	}
	options := make(map[string]string)
	for field, query := range map[string]string{"group": "group", "sound": "sound", "url": "click"} {
		if value := strings.TrimSpace(parsed.Query[query]); value != "" {
			options[field] = value
		}
	}
	if raw := parsed.Query["level"]; raw != "" {
		levels := []string{"active", "timeSensitive", "passive", "critical"}
		index := matchPushChoice(raw, levels)
		if index == -1 {
			return nil, fmt.Errorf("invalid Opush level")
		}
		options["level"] = levels[index]
	}
	return &opushTarget{parsed: parsed, endpoints: append(devices, channels...),
		image: parseBoolWithDefault(parsed.Query["image"], true), options: options}, nil
}

func (target *opushTarget) Send(body, title string, notifyType NotifyType) error {
	if len(target.endpoints) == 0 {
		return fmt.Errorf("no valid Opush targets")
	}
	payload := make(map[string]string, len(target.options)+3)
	for key, value := range target.options {
		payload[key] = value
	}
	bodyField := "body"
	if targetNotifyFormat(target.parsed) == "markdown" {
		bodyField = "markdown"
	}
	payload[bodyField] = body
	if title != "" {
		payload["title"] = title
	}
	if target.image {
		if icon := appriseImageURL(notifyType, "128x128"); icon != "" {
			payload["icon"] = icon
		}
	}
	var outcome sendOutcome
	for _, endpoint := range target.endpoints {
		if target.isDelivered(endpoint) {
			continue
		}
		err := postPushJSON("https://opu.sh/"+endpoint, newPushHeaders(), payload, nil)
		outcome.record(err)
		if err == nil {
			target.markDelivered(endpoint)
		}
	}
	return outcome.err()
}
