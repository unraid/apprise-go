package notify

import (
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

var callMeBotModes = []string{"whatsapp", "signal", "messenger", "telegram", "call"}
var callMeBotURLs = map[string]string{
	"whatsapp":  "https://api.callmebot.com/whatsapp.php",
	"signal":    "https://signal.callmebot.com/signal/send.php",
	"messenger": "https://api.callmebot.com/facebook/send.php",
	"telegram":  "https://api.callmebot.com/text.php",
	"call":      "https://api.callmebot.com/start.php",
}
var callMeBotUUID = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
var callMeBotUser = regexp.MustCompile(`(?i)^@?([a-z][a-z0-9_]{4,31})$`)
var callMeBotErrors = []string{
	"apikey is invalid", "account is paused", "permission denied", "calls disabled",
	"not activated", "as spam", "too many requests", "there was an error",
}

type CallMeBotTarget struct {
	deliveryTracker
	apiKey, mode string
	preview      bool
	callOptions  url.Values
	recipients   []string
}

func NewCallMeBotTarget(parsed *ParsedURL) (*CallMeBotTarget, error) {
	mode := strings.ToLower(strings.TrimSpace(parsed.Query["mode"]))
	if mode != "" {
		var ok bool
		mode, ok = resolveChoiceValue(mode, choiceArgRule{Values: callMeBotModes})
		if !ok {
			return nil, fmt.Errorf("invalid CallMeBot mode")
		}
	}
	host := parsed.Host
	if parsed.HasUser && parsed.User == "" && host != "" {
		host = "@" + host
	}
	entries := splitPath(parsed.Path)
	if host != "" {
		entries = append([]string{host}, entries...)
	}
	apiKey := parsed.Query["apikey"]
	if apiKey == "" && len(entries) > 0 && !strings.HasPrefix(entries[0], "@") && mode != "telegram" && mode != "call" {
		apiKey, entries = entries[0], entries[1:]
	}

	var recipients []string
	for _, raw := range append(entries, parsed.Query["to"]) {
		for _, part := range strings.FieldsFunc(raw, callMeBotDivider) {
			words := strings.Fields(part)
			allUsers := len(words) > 0
			for _, word := range words {
				allUsers = allUsers && (callMeBotUUID.MatchString(word) || callMeBotUser.MatchString(word))
			}
			if allUsers {
				recipients = append(recipients, words...)
			} else {
				recipients = append(recipients, strings.TrimSpace(part))
			}
		}
	}
	if mode == "" {
		switch {
		case apiKey == "":
			mode = "telegram"
		case len(recipients) == 0:
			mode = "messenger"
		default:
			mode = "signal"
			for _, recipient := range recipients {
				if !callMeBotUUID.MatchString(recipient) {
					mode = "whatsapp"
					break
				}
			}
		}
	}
	keyless := mode == "telegram" || mode == "call"
	if !keyless && (apiKey == "" || utf8.RuneCountInString(apiKey) > 128 || strings.ContainsFunc(apiKey, unicode.IsSpace)) {
		return nil, fmt.Errorf("missing valid CallMeBot API key")
	}

	target := &CallMeBotTarget{mode: mode, apiKey: apiKey, preview: parseBool(parsed.Query["preview"], false), callOptions: url.Values{}}
	for _, option := range []struct {
		query, field string
		max          int
	}{{"repeat", "rpt", 3}, {"timeout", "timeout", 0}} {
		if raw := strings.TrimSpace(parsed.Query[option.query]); raw != "" {
			number, err := strconv.Atoi(raw)
			if err != nil || number < 1 || (option.max != 0 && number > option.max) {
				return nil, fmt.Errorf("invalid CallMeBot %s", option.query)
			}
			target.callOptions.Set(option.field, strconv.Itoa(number))
		}
	}
	if lang := strings.TrimSpace(parsed.Query["lang"]); lang != "" {
		target.callOptions.Set("lang", lang)
	}
	if cc := strings.TrimSpace(parsed.Query["cc"]); cc != "" {
		value, ok := resolveChoiceValue(cc, choiceArgRule{Values: []string{"yes", "no", "missed", "only"}})
		if !ok {
			return nil, fmt.Errorf("invalid CallMeBot voice call cc")
		}
		target.callOptions.Set("cc", value)
	}

	for _, recipient := range recipients {
		if mode == "whatsapp" || mode == "signal" || mode == "call" {
			if number, ok := normalizePhone(recipient); ok {
				target.recipients = append(target.recipients, "+"+number)
				continue
			}
		}
		if mode == "signal" && callMeBotUUID.MatchString(recipient) {
			target.recipients = append(target.recipients, strings.ToLower(recipient))
		} else if keyless {
			if match := callMeBotUser.FindStringSubmatch(recipient); match != nil {
				target.recipients = append(target.recipients, "@"+match[1])
			}
		}
	}
	return target, nil
}

func callMeBotDivider(r rune) bool {
	return strings.ContainsRune(",;/|[]", r)
}

func (target *CallMeBotTarget) Send(body, title string, _ NotifyType) error {
	body = mergeTitleBody(title, body)
	if target.mode == "messenger" {
		return target.sendRequest(url.Values{"apikey": {target.apiKey}, "text": {body}})
	}
	if len(target.recipients) == 0 {
		return fmt.Errorf("no CallMeBot recipients")
	}
	if target.mode == "telegram" {
		links := "no"
		if target.preview {
			links = "yes"
		}
		return target.sendRequest(url.Values{"user": {strings.Join(target.recipients, "|")}, "text": {body}, "links": {links}})
	}
	return sendSMSRecipients(&target.deliveryTracker, target.recipients, "CallMeBot", func(recipient string) error {
		fields := url.Values{"text": {body}}
		if target.mode == "call" {
			for key, values := range target.callOptions {
				fields[key] = values
			}
			fields.Set("user", recipient)
		} else {
			fields.Set("phone", recipient)
			fields.Set("apikey", target.apiKey)
		}
		return target.sendRequest(fields)
	})
}

func (target *CallMeBotTarget) sendRequest(fields url.Values) error {
	spec := RequestSpec{Method: http.MethodGet, URL: callMeBotURLs[target.mode] + "?" + fields.Encode(),
		Headers: map[string]string{"User-Agent": "Apprise"}}
	req, err := spec.HTTPRequest()
	if err != nil {
		return fmt.Errorf("could not prepare CallMeBot request")
	}
	resp, err := httpClient().Do(req)
	if err != nil {
		return fmt.Errorf("could not reach CallMeBot")
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNonAuthoritativeInfo || resp.StatusCode == http.StatusAlreadyReported ||
		resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return &HTTPStatusError{StatusCode: resp.StatusCode}
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("could not read CallMeBot response")
	}
	page := strings.ToLower(string(data))
	text := strings.ToLower(fields.Get("text"))
	said := func(phrase string) bool {
		return strings.Count(page, phrase) > max(strings.Count(text, phrase), strings.Count(html.EscapeString(text), phrase))
	}
	for _, failure := range callMeBotErrors {
		if said(failure) {
			return fmt.Errorf("message rejected by CallMeBot: %s", failure)
		}
	}
	if target.mode == "whatsapp" && !said("message queued") {
		return fmt.Errorf("message unconfirmed by CallMeBot")
	}
	return nil
}
