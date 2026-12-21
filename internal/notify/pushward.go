package notify

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

const pushwardURL = "https://api.pushward.app/notifications"

// pushwardAPIKey matches the key format the service issues.
var pushwardAPIKey = regexp.MustCompile(`(?i)^hlk_[A-Za-z0-9]+$`)

// pushwardLevels are the delivery levels, longest-prefix matched so short
// forms such as "crit" resolve.
var pushwardLevels = []string{"passive", "active", "time-sensitive", "critical"}

// pushwardDefaultLevels maps a notification type onto its level. Critical is
// never a default: it bypasses the device's silent mode and must be opted into.
var pushwardDefaultLevels = map[NotifyType]string{
	NotifyInfo:    "active",
	NotifySuccess: "active",
	NotifyWarning: "time-sensitive",
	NotifyFailure: "time-sensitive",
}

type PushWardTarget struct {
	apikey        string
	level         string
	levelMap      map[NotifyType]string
	volume        *float64
	ack           bool
	repeat        int
	expire        int
	url           string
	subtitle      string
	thread        string
	collapse      string
	snooze        []int
	encryptionKey []byte
}

// resolvePushWardLevel matches a full or abbreviated level name.
func resolvePushWardLevel(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "" {
		return ""
	}
	for _, level := range pushwardLevels {
		if strings.HasPrefix(level, value) {
			return level
		}
	}
	return ""
}

func NewPushWardTarget(target *ParsedURL) (*PushWardTarget, error) {
	apikey := strings.TrimSpace(target.Query["apikey"])
	if apikey == "" {
		apikey = strings.TrimSpace(target.Host)
	}
	if !pushwardAPIKey.MatchString(apikey) {
		return nil, fmt.Errorf("invalid api key")
	}

	levelMap := map[NotifyType]string{}
	for notifyType, level := range pushwardDefaultLevels {
		if raw := target.Query[string(notifyType)]; raw != "" {
			level = resolvePushWardLevel(raw)
			if level == "" {
				return nil, fmt.Errorf("invalid PushWard level")
			}
		}
		levelMap[notifyType] = level
	}

	result := &PushWardTarget{
		apikey:   apikey,
		level:    resolvePushWardLevel(target.Query["level"]),
		levelMap: levelMap,
		ack:      parseBoolWithDefault(target.Query["ack"], false),
		url:      target.Query["url"],
		subtitle: target.Query["subtitle"],
		thread:   target.Query["thread"],
		collapse: target.Query["collapse"],
	}
	if target.Query["level"] != "" && result.level == "" {
		return nil, fmt.Errorf("invalid PushWard level")
	}

	if raw := strings.TrimSpace(target.Query["volume"]); raw != "" {
		volume, err := strconv.ParseFloat(raw, 64)
		if err != nil || math.IsNaN(volume) || volume < 0 || volume > 1 {
			return nil, fmt.Errorf("invalid PushWard volume")
		}
		result.volume = &volume
	}

	var err error
	result.repeat, err = pushwardDuration(target.Query["repeat"], 60, 30, 3600)
	if err != nil {
		return nil, fmt.Errorf("invalid PushWard repeat interval")
	}
	result.expire, err = pushwardDuration(target.Query["expire"], 3600, 60, 10800)
	if err != nil {
		return nil, fmt.Errorf("invalid PushWard expiration")
	}
	if utf8.RuneCountInString(result.url) > 2048 || utf8.RuneCountInString(result.subtitle) > 256 ||
		utf8.RuneCountInString(result.thread) > 128 || utf8.RuneCountInString(result.collapse) > 64 {
		return nil, fmt.Errorf("PushWard notification option is too long")
	}

	if raw := target.Query["snooze"]; raw != "" {
		values := parseDelimitedList(raw)
		if len(values) < 1 || len(values) > 3 || result.ack {
			return nil, fmt.Errorf("invalid PushWard snooze")
		}
		for _, value := range values {
			minutes, err := strconv.Atoi(value)
			if err != nil || minutes < 1 || minutes > 1440 || slices.Contains(result.snooze, minutes) {
				return nil, fmt.Errorf("invalid PushWard snooze")
			}
			result.snooze = append(result.snooze, minutes)
		}
	}

	var key []byte
	if raw, present := target.Query["key"]; present {
		key, err = hex.DecodeString(strings.Join(strings.Fields(raw), ""))
		if err != nil || len(key) != 32 {
			return nil, fmt.Errorf("invalid PushWard encryption key")
		}
	}
	if raw := target.Query["e2ee"]; parseBoolWithDefault(raw, true) {
		if raw != "" && len(key) == 0 {
			return nil, fmt.Errorf("PushWard e2ee requires an encryption key")
		}
		result.encryptionKey = key
	}

	return result, nil
}

func pushwardDuration(raw string, fallback, minValue, maxValue int) (int, error) {
	if raw == "" {
		return fallback, nil
	}
	value, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || value < minValue || value > maxValue {
		return 0, fmt.Errorf("duration outside allowed range")
	}
	return value, nil
}

func (p *PushWardTarget) BuildRequest(body, title string, notifyType NotifyType) (RequestSpec, error) {
	level := p.level
	if level == "" {
		level = p.levelMap[notifyType]
	}

	if title == "" {
		title = appriseAppDesc
	}
	payload := map[string]any{
		"level":               level,
		"source":              "apprise",
		"source_display_name": "Apprise",
	}
	fields := pushwardText{Title: title, Subtitle: p.subtitle, Body: body, URL: p.url}
	if len(p.encryptionKey) != 0 {
		encrypted, err := encryptPushwardText(p.encryptionKey, fields)
		if err != nil {
			return RequestSpec{}, err
		}
		payload["encrypted"] = encrypted
	} else {
		payload["title"] = title
		payload["body"] = body
		if p.url != "" {
			payload["url"] = p.url
		}
		if p.subtitle != "" {
			payload["subtitle"] = p.subtitle
		}
	}
	if p.ack && level != "passive" {
		payload["acknowledge"] = map[string]int{"repeat_seconds": p.repeat, "expire_seconds": p.expire}
	}
	if p.thread != "" {
		payload["thread_id"] = p.thread
	}
	if p.collapse != "" {
		payload["collapse_id"] = p.collapse
	}
	if len(p.snooze) != 0 {
		payload["snooze"] = p.snooze
	}
	// Upstream always attaches the themed icon; there is no image toggle.
	if icon := appriseImageURL(notifyType, "128x128"); icon != "" {
		payload["icon_url"] = icon
	}
	// Volume only applies to a critical alert.
	if level == "critical" && p.volume != nil {
		payload["volume"] = *p.volume
	}

	data, err := json.Marshal(payload)
	if err != nil {
		return RequestSpec{}, err
	}

	return RequestSpec{
		Method: "POST",
		URL:    pushwardURL,
		Headers: map[string]string{
			"User-Agent":    "Apprise",
			"Accept":        "*/*",
			"Content-Type":  "application/json; charset=utf-8",
			"Authorization": "Bearer " + p.apikey,
		},
		Body: string(data),
	}, nil
}

func (p *PushWardTarget) Send(body, title string, notifyType NotifyType) error {
	spec, err := p.BuildRequest(body, title, notifyType)
	if err != nil {
		return err
	}

	return SendRequest(spec)
}

func init() {
	RegisterSchemaEntryOrdered(148, SchemaEntry{
		"attachment_support": false,
		"category":           "native",
		"details": map[string]any{
			"args": map[string]any{
				"ack":      map[string]any{"default": false, "map_to": "ack", "name": "Acknowledge", "private": false, "required": false, "type": "bool"},
				"repeat":   map[string]any{"default": 60, "map_to": "repeat", "max": 3600, "min": 30, "name": "Repeat Interval", "private": false, "required": false, "type": "int"},
				"expire":   map[string]any{"default": 3600, "map_to": "expire", "max": 10800, "min": 60, "name": "Expire", "private": false, "required": false, "type": "int"},
				"url":      map[string]any{"map_to": "supplemental_url", "name": "URL", "private": false, "required": false, "type": "string"},
				"subtitle": map[string]any{"map_to": "subtitle", "name": "Subtitle", "private": false, "required": false, "type": "string"},
				"thread":   map[string]any{"map_to": "thread_id", "name": "Thread ID", "private": false, "required": false, "type": "string"},
				"collapse": map[string]any{"map_to": "collapse_id", "name": "Collapse ID", "private": false, "required": false, "type": "string"},
				"snooze":   map[string]any{"delim": []any{",", " "}, "group": []any{}, "map_to": "snooze", "name": "Snooze", "private": false, "required": false, "type": "list:int"},
				"key":      map[string]any{"map_to": "encryption_key", "name": "Encryption Key", "private": true, "required": false, "type": "string"},
				"e2ee":     map[string]any{"default": true, "map_to": "e2ee", "name": "E2EE", "private": false, "required": false, "type": "bool"},
				"apikey": map[string]any{
					"alias_of": "apikey",
				},
				"cto": map[string]any{
					"default":  4,
					"map_to":   "cto",
					"name":     "Socket Connect Timeout",
					"private":  false,
					"required": false,
					"type":     "float",
				},
				"emojis": map[string]any{
					"default":  false,
					"map_to":   "emojis",
					"name":     "Interpret Emojis",
					"private":  false,
					"required": false,
					"type":     "bool",
				},
				"failure": map[string]any{
					"default":  "time-sensitive",
					"map_to":   "failure",
					"name":     "Failure Level",
					"private":  false,
					"required": false,
					"type":     "choice:string",
					"values":   []any{"passive", "active", "time-sensitive", "critical"},
				},
				"format": map[string]any{
					"default":   "text",
					"map_to":    "format",
					"name":      "Notify Format",
					"private":   false,
					"required":  false,
					"supported": []any{"text"},
					"type":      "choice:string",
					"values":    []any{"html", "markdown", "text"},
				},
				"info": map[string]any{
					"default":  "active",
					"map_to":   "info",
					"name":     "Info Level",
					"private":  false,
					"required": false,
					"type":     "choice:string",
					"values":   []any{"passive", "active", "time-sensitive", "critical"},
				},
				"level": map[string]any{
					"map_to":   "level",
					"name":     "Level",
					"private":  false,
					"required": false,
					"type":     "choice:string",
					"values":   []any{"passive", "active", "time-sensitive", "critical"},
				},
				"optional": map[string]any{
					"default":  false,
					"map_to":   "optional",
					"name":     "Optional Service",
					"private":  false,
					"required": false,
					"type":     "bool",
				},
				"overflow": map[string]any{
					"default":  "upstream",
					"map_to":   "overflow",
					"name":     "Overflow Mode",
					"private":  false,
					"required": false,
					"type":     "choice:string",
					"values":   []any{"split", "truncate", "upstream"},
				},
				"redirect": map[string]any{
					"default":  true,
					"map_to":   "redirect",
					"name":     "Follow Redirects",
					"private":  false,
					"required": false,
					"type":     "bool",
				},
				"retry": map[string]any{
					"default":  0,
					"map_to":   "retry",
					"max":      10,
					"min":      0,
					"name":     "Service Retry",
					"private":  false,
					"required": false,
					"type":     "int",
				},
				"rto": map[string]any{
					"default":  4,
					"map_to":   "rto",
					"name":     "Socket Read Timeout",
					"private":  false,
					"required": false,
					"type":     "float",
				},
				"store": map[string]any{
					"default":  true,
					"map_to":   "store",
					"name":     "Persistent Storage",
					"private":  false,
					"required": false,
					"type":     "bool",
				},
				"success": map[string]any{
					"default":  "active",
					"map_to":   "success",
					"name":     "Success Level",
					"private":  false,
					"required": false,
					"type":     "choice:string",
					"values":   []any{"passive", "active", "time-sensitive", "critical"},
				},
				"tz": map[string]any{
					"default":  nil,
					"map_to":   "tz",
					"name":     "Timezone",
					"private":  false,
					"required": false,
					"type":     "string",
				},
				"verify": map[string]any{
					"default":  true,
					"map_to":   "verify",
					"name":     "Verify SSL",
					"private":  false,
					"required": false,
					"type":     "bool",
				},
				"volume": map[string]any{
					"map_to":   "volume",
					"max":      1,
					"min":      0,
					"name":     "Volume",
					"private":  false,
					"required": false,
					"type":     "float",
				},
				"wait": map[string]any{
					"default":  0,
					"map_to":   "wait",
					"max":      20,
					"min":      0,
					"name":     "Inter-Retry Wait",
					"private":  false,
					"required": false,
					"type":     "float",
				},
				"warning": map[string]any{
					"default":  "time-sensitive",
					"map_to":   "warning",
					"name":     "Warning Level",
					"private":  false,
					"required": false,
					"type":     "choice:string",
					"values":   []any{"passive", "active", "time-sensitive", "critical"},
				},
			},
			"kwargs":    map[string]any{},
			"templates": []any{"{schema}://{apikey}"},
			"tokens": map[string]any{
				"apikey": map[string]any{
					"map_to":   "apikey",
					"name":     "Integration Key",
					"private":  true,
					"regex":    []any{"^hlk_[A-Za-z0-9]+$", "i"},
					"required": true,
					"type":     "string",
				},
				"schema": map[string]any{
					"default":  "pushward",
					"map_to":   "schema",
					"name":     "Schema",
					"private":  false,
					"required": true,
					"type":     "choice:string",
					"values":   []any{"pushward"},
				},
			},
		},
		"enabled": true,
		"requirements": map[string]any{
			"details":              "",
			"packages_recommended": []any{"cryptography"},
			"packages_required":    []any{},
		},
		"protocols":        nil,
		"secure_protocols": []string{"pushward"},
		"service_name":     "PushWard",
		"service_url":      "https://pushward.app/",
		"setup_url":        "https://appriseit.com/services/pushward/",
	})
}
