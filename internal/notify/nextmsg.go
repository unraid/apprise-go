package notify

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"unicode"
)

var nextmsgKey = regexp.MustCompile("(?i)^nextmsg_live_[0-9a-f]{48}$")
var nextmsgChannel = regexp.MustCompile("^[a-z0-9_-]{1,32}$")
var nextmsgEscapedPunctuation = regexp.MustCompile(`\\[!-/:-@\[-\x60{-~]`)
var nextmsgTitleEscapes = strings.NewReplacer("\\", "\\\\", "*", "\\*", "~", "\\~", "`", "\\`")

type NextMsgTarget struct {
	deliveryTracker
	key      string
	channels []string
}

func NewNextMsgTarget(parsed *ParsedURL) (*NextMsgTarget, error) {
	key := strings.ToLower(strings.TrimSpace(cmp.Or(parsed.Query["key"], parsed.Host)))
	if !nextmsgKey.MatchString(key) {
		return nil, fmt.Errorf("invalid NextMsg key")
	}
	var entries []string
	for _, entry := range append(splitPath(parsed.Path), parsed.Query["channel"], parsed.Query["to"]) {
		entries = append(entries, strings.FieldsFunc(entry, func(r rune) bool {
			return unicode.IsSpace(r) || strings.ContainsRune("/,;|", r)
		})...)
	}
	var channels []string
	for _, entry := range sortedUniqueTargets(entries) {
		channel := strings.ToLower(entry)
		if nextmsgChannel.MatchString(channel) {
			channels = append(channels, channel)
		}
	}
	if len(entries) == 0 {
		channels = []string{""}
	}
	return &NextMsgTarget{key: key, channels: channels}, nil
}

func convertNextMsgDialect(body string) string {
	return nextmsgEscapedPunctuation.ReplaceAllStringFunc(body, func(escape string) string {
		if strings.ContainsRune("*~`\\", rune(escape[1])) {
			return escape
		}
		return escape[1:]
	})
}

func (target *NextMsgTarget) Send(body, title string, _ NotifyType) error {
	if len(target.channels) == 0 {
		return fmt.Errorf("no valid NextMsg channels")
	}
	if title != "" {
		body = "**" + nextmsgTitleEscapes.Replace(title) + "**\n" + body
	}

	var outcome sendOutcome
	for _, channel := range target.channels {
		if target.isDelivered(channel) {
			continue
		}
		err := target.sendMessage(channel, body)
		outcome.record(err)
		if err == nil {
			target.markDelivered(channel)
		}
	}
	return outcome.err()
}

func (target *NextMsgTarget) sendMessage(channel, body string) error {
	payload, err := json.Marshal(struct {
		Message string `json:"message"`
		Channel string `json:"channel,omitempty"`
	}{Message: body, Channel: channel})
	if err != nil {
		return err
	}
	spec := RequestSpec{
		Method: http.MethodPost,
		URL:    "https://api.nextmsg.app/v1/send",
		Headers: map[string]string{
			"User-Agent":    "Apprise",
			"Authorization": "Bearer " + target.key,
			"Content-Type":  "application/json",
			"Accept":        "application/json",
		},
		Body: string(payload),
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
