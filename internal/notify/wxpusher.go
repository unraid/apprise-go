package notify

import (
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const wxpusherURL = "https://wxpusher.zjiecode.com/api/send/message"

var wxpusherTokenRe = regexp.MustCompile(`(?i)^AT_[^\s]+$`)
var wxpusherTopicRe = regexp.MustCompile(`^[1-9][0-9]{0,20}$`)
var wxpusherUserRe = regexp.MustCompile(`(?i)^UID_[^\s]+$`)

const (
	wxPusherContentText = 1
	wxPusherContentHTML = 2
	wxPusherContentMD   = 3
)

type WxPusherTarget struct {
	deliveryTracker
	token       string
	contentType int
	topics      []int
	users       []string
}

func NewWxPusherTarget(target *ParsedURL) (*WxPusherTarget, error) {
	token := strings.TrimSpace(target.Host)
	hostTarget := ""
	if rawToken := strings.TrimSpace(target.Query["token"]); rawToken != "" {
		token = rawToken
		hostTarget = strings.TrimSpace(target.Host)
	}
	if token == "" {
		return nil, fmt.Errorf("missing token")
	}
	if !wxpusherTokenRe.MatchString(token) {
		return nil, fmt.Errorf("invalid token")
	}

	contentType := wxPusherContentText
	if rawFormat := strings.ToLower(strings.TrimSpace(targetNotifyFormat(target))); rawFormat != "" {
		switch rawFormat {
		case "html":
			contentType = wxPusherContentHTML
		case "markdown", "md":
			contentType = wxPusherContentMD
		default:
			contentType = wxPusherContentText
		}
	}

	entries := []string{}
	if hostTarget != "" {
		entries = append(entries, hostTarget)
	}
	entries = append(entries, splitPath(target.Path)...)
	if toValue := strings.TrimSpace(target.Query["to"]); toValue != "" {
		entries = append(entries, parseDelimitedList(toValue)...)
	}

	sortedEntries := normalizeWxPusherEntries(entries)

	users := []string{}
	topics := []int{}
	for _, entry := range sortedEntries {
		if wxpusherUserRe.MatchString(entry) {
			users = append(users, entry)
			continue
		}
		if wxpusherTopicRe.MatchString(entry) {
			value, err := strconv.Atoi(entry)
			if err != nil {
				continue
			}
			topics = append(topics, value)
		}
	}

	// An empty target list is not refused here. Upstream builds the object
	// and reports the failure when the send is attempted; both make no
	// request and both report failure, so matching upstream keeps the rest
	// of a configuration file behaving identically either way. The guard
	// lives on the send path instead.
	return &WxPusherTarget{
		token:       token,
		contentType: contentType,
		topics:      topics,
		users:       users,
	}, nil
}

func (w *WxPusherTarget) BuildRequest(body, title string, notifyType NotifyType) (RequestSpec, error) {
	if len(w.users) == 0 && len(w.topics) == 0 {
		return RequestSpec{}, fmt.Errorf("missing targets")
	}

	spec, err := w.buildRequest(body, title)
	if err != nil {
		return RequestSpec{}, err
	}

	_ = notifyType

	return spec, nil
}

func (w *WxPusherTarget) Send(body, title string, notifyType NotifyType) error {
	// A batch may be partially accepted. Keep the original targets for the
	// next notification, but omit acknowledged ones on retries of this piece.
	batch := *w
	batch.users = make([]string, 0, len(w.users))
	batch.topics = make([]int, 0, len(w.topics))
	pending := make(map[string]bool)
	for _, user := range w.users {
		if !w.isDelivered(user) {
			pending[user] = true
			batch.users = append(batch.users, user)
		}
	}
	for _, topic := range w.topics {
		key := strconv.Itoa(topic)
		if !w.isDelivered(key) {
			pending[key] = true
			batch.topics = append(batch.topics, topic)
		}
	}
	spec, err := batch.BuildRequest(body, title, notifyType)
	if err != nil {
		return err
	}
	req, err := spec.HTTPRequest()
	if err != nil {
		return fmt.Errorf("invalid WxPusher request")
	}

	// The JSON body contains the app token. Do not replay it at a redirect.
	currentHTTPOptionsMu.RLock()
	options := currentHTTPOptions
	currentHTTPOptionsMu.RUnlock()
	options.followRedirect = false
	// Direct Send calls may lack a dispatch deadline. ResponseHeaderTimeout
	// alone does not cover reading the acknowledgment body.
	if options.deadline.IsZero() {
		options.deadline = time.Now().Add(options.connectTimeout + options.readTimeout)
	}
	resp, err := httpClientForOptions(options).Do(req)
	if err != nil {
		return fmt.Errorf("WxPusher request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return &HTTPStatusError{StatusCode: resp.StatusCode}
	}
	const maxReply = 1 << 20
	reply, err := io.ReadAll(io.LimitReader(resp.Body, maxReply+1))
	if err != nil || len(reply) > maxReply {
		return fmt.Errorf("invalid WxPusher response")
	}
	return w.checkResponse(reply, pending)
}

// encoding/json normally lets the last occurrence of a field win. Reject
// ambiguous acknowledgments before recording any recipient for retries.
type wxPusherField[T any] struct {
	present bool
	value   T
}

func (f *wxPusherField[T]) UnmarshalJSON(raw []byte) error {
	if f.present {
		return fmt.Errorf("duplicate WxPusher response field")
	}
	f.present = true
	return json.Unmarshal(raw, &f.value)
}

type wxPusherAck struct {
	Code    wxPusherField[json.RawMessage] `json:"code"`
	Success wxPusherField[json.RawMessage] `json:"success"`
}

func (a wxPusherAck) accepted() bool {
	if a.Success.present && string(a.Success.value) != "true" {
		return false
	}
	if len(a.Code.value) > 64 {
		return false
	}
	code := string(a.Code.value)
	if code == "1000" {
		return true
	}
	// Keep equivalent JSON numbers such as 1000.0 and 1e3, but never
	// accept a nearby value rounded to 1000. Bound work for huge exponents.
	if n, err := strconv.ParseFloat(code, 64); err != nil || n != 1000 {
		return false
	}
	n, ok := new(big.Rat).SetString(code)
	return ok && n.Cmp(big.NewRat(1000, 1)) == 0
}

type wxPusherEntry struct {
	wxPusherAck
	UID     wxPusherField[string] `json:"uid"`
	TopicID wxPusherField[int]    `json:"topicId"`
}

func (w *WxPusherTarget) checkResponse(reply []byte, pending map[string]bool) error {
	var result struct {
		wxPusherAck
		Data wxPusherField[[]wxPusherEntry] `json:"data"`
	}
	if json.Unmarshal(reply, &result) != nil || !result.accepted() {
		return fmt.Errorf("WxPusher did not acknowledge the request")
	}
	// Upstream accepts a code-only reply. When target results are present,
	// match by identifier rather than assuming the order of a mixed batch.
	if !result.Data.present {
		return nil
	}
	entries := result.Data.value
	if len(entries) == 0 {
		return fmt.Errorf("invalid WxPusher target results")
	}
	seen := make(map[string]bool, len(entries))
	for _, entry := range entries {
		key := entry.UID.value
		if entry.TopicID.value > 0 && key == "" {
			key = strconv.Itoa(entry.TopicID.value)
		} else if entry.TopicID.value != 0 || !wxpusherUserRe.MatchString(key) {
			return fmt.Errorf("invalid WxPusher target")
		}
		if _, duplicate := seen[key]; duplicate || !pending[key] {
			return fmt.Errorf("unexpected WxPusher target")
		}
		seen[key] = entry.accepted()
	}
	for key, accepted := range seen {
		if accepted {
			w.markDelivered(key)
			delete(pending, key)
		}
	}
	if len(pending) != 0 {
		return fmt.Errorf("WxPusher did not acknowledge all targets")
	}
	return nil
}

func (w *WxPusherTarget) buildRequest(body, title string) (RequestSpec, error) {
	payload := map[string]any{
		"appToken":    w.token,
		"content":     body,
		"summary":     title,
		"contentType": w.contentType,
		"topicIds":    w.topics,
		"uids":        w.users,
		"url":         nil,
	}

	data, err := json.Marshal(payload)
	if err != nil {
		return RequestSpec{}, err
	}

	return RequestSpec{
		Method: "POST",
		URL:    wxpusherURL,
		Headers: map[string]string{
			"User-Agent":   "Apprise",
			"Content-Type": "application/json",
			"Accept":       "application/json",
		},
		Body: string(data),
	}, nil
}

func normalizeWxPusherEntries(entries []string) []string {
	if len(entries) == 0 {
		return nil
	}

	unique := map[string]struct{}{}
	for _, entry := range entries {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		unique[entry] = struct{}{}
	}

	if len(unique) == 0 {
		return nil
	}

	sorted := make([]string, 0, len(unique))
	for entry := range unique {
		sorted = append(sorted, entry)
	}
	sort.Strings(sorted)
	return sorted
}

func init() {
	RegisterSchemaEntryOrdered(112, SchemaEntry{
		"attachment_support": false,
		"category":           "native",
		"details": map[string]any{
			"args": map[string]any{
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
				"to": map[string]any{
					"alias_of": "targets",
					"delim":    []any{",", " "},
				},
				"token": map[string]any{
					"alias_of": "token",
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
			},
			"kwargs":    map[string]any{},
			"templates": []any{"{schema}://{token}/{targets}"},
			"tokens": map[string]any{
				"schema": map[string]any{
					"default":  "wxpusher",
					"map_to":   "schema",
					"name":     "Schema",
					"private":  false,
					"required": true,
					"type":     "choice:string",
					"values":   []any{"wxpusher"},
				},
				"target_topic": map[string]any{
					"map_to":   "targets",
					"name":     "Target Topic",
					"private":  false,
					"required": false,
					"type":     "int",
				},
				"target_user": map[string]any{
					"map_to":   "targets",
					"name":     "Target User ID",
					"private":  false,
					"regex":    []any{"^UID_[^\\s]+$", "i"},
					"required": false,
					"type":     "string",
				},
				"targets": map[string]any{
					"delim":    []any{"/"},
					"group":    []any{"target_topic", "target_user"},
					"map_to":   "targets",
					"name":     "Targets",
					"private":  false,
					"required": true,
					"type":     "list:string",
				},
				"token": map[string]any{
					"map_to":   "token",
					"name":     "App Token",
					"private":  true,
					"regex":    []any{"^AT_[^\\s]+$", "i"},
					"required": true,
					"type":     "string",
				},
			},
		},
		"enabled":   true,
		"protocols": nil,
		"requirements": map[string]any{
			"details":              "",
			"packages_recommended": []any{},
			"packages_required":    []any{},
		},
		"secure_protocols": []string{"wxpusher"},
		"service_name":     "WxPusher",
		"service_url":      "https://wxpusher.zjiecode.com/",
		"setup_url":        "https://appriseit.com/services/wxpusher/",
	})
}
