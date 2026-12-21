package notify

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var textbeeKey = regexp.MustCompile("(?i)^[a-z0-9_-]{1,128}$")
var textbeeDevice = regexp.MustCompile("(?i)^[0-9a-f]{24}$")
var textbeeDuration = regexp.MustCompile("(?i)^(?:([0-9]{1,5})d)?(?:([0-9]{1,5})h)?(?:([0-9]{1,5})m)?(?:([0-9]{1,5})s)?$")
var textbeeDateTime = regexp.MustCompile(`(?i)^([0-9]{4}-[0-9]{2}-[0-9]{2})[T ]([0-9]{2}:[0-9]{2})(?::([0-9]{2})(?:\.([0-9]+))?)?(Z|[+-][0-9]{2}:?[0-9]{2})?$`)

type TextbeeTarget struct {
	deliveryTracker
	key, device, scheduledAt string
	simSlot                  *int
	batchSize                int
	targets                  []string
	delay                    time.Duration
	fixedDate                time.Time
}

func NewTextbeeTarget(parsed *ParsedURL) (*TextbeeTarget, error) {
	entries := splitPath(parsed.Path)
	host := parsed.Host
	official := strings.EqualFold(strings.TrimSuffix(host, "."), "api.textbee.dev")
	key := parsed.Query["key"]
	switch {
	case key != "":
		if !official {
			entries = append([]string{host}, entries...)
		}
	case !official:
		key = host
	case len(entries) > 0:
		key, entries = entries[0], entries[1:]
	}
	if !textbeeKey.MatchString(key) {
		return nil, fmt.Errorf("invalid textbee API key")
	}
	device := strings.ToLower(strings.TrimSpace(parsed.Query["device"]))
	if device != "" && !textbeeDevice.MatchString(device) {
		return nil, fmt.Errorf("invalid textbee device ID")
	}

	target := &TextbeeTarget{key: key, device: device, batchSize: 1, targets: smsPhones(append(entries, parsed.Query["to"]), 3, true)}
	if parseBool(parsed.Query["batch"], true) {
		target.batchSize = 50
	}
	if raw := strings.TrimSpace(parsed.Query["sim"]); raw != "" {
		sim, err := strconv.Atoi(raw)
		if err != nil || strings.HasPrefix(raw, "+") || sim < 1 || sim > 8 {
			return nil, fmt.Errorf("invalid textbee SIM")
		}
		slot := sim - 1
		target.simSlot = &slot
	}

	if raw := strings.TrimSpace(cmp.Or(parsed.Query["delay"], parsed.Query["schedule"])); raw != "" {
		delay, date := parseTextbeeDelay(raw, parsed.Query["tz"])
		if delay <= 0 && date.IsZero() {
			return nil, fmt.Errorf("invalid textbee delay")
		}
		target.delay = delay
		target.fixedDate = date
	}
	return target, nil
}

func parseTextbeeDelay(raw, timezone string) (time.Duration, time.Time) {
	if parts := textbeeDuration.FindStringSubmatch(raw); parts != nil {
		units := []time.Duration{24 * time.Hour, time.Hour, time.Minute, time.Second}
		var total uint64
		for i, unit := range units {
			value, _ := strconv.Atoi(parts[i+1])
			total += uint64(value) * uint64(unit)
		}
		if total <= uint64(1<<63-1) {
			return time.Duration(total), time.Time{}
		}
		return 0, time.Time{}
	}
	parts := textbeeDateTime.FindStringSubmatch(raw)
	if parts == nil {
		return 0, time.Time{}
	}
	date := parts[1] + "T" + parts[2] + ":" + cmp.Or(parts[3], "00")
	if parts[4] != "" {
		date += "." + parts[4]
	}
	offset := strings.ToUpper(parts[5])
	if len(offset) == 5 {
		offset = offset[:3] + ":" + offset[3:]
	}
	if offset != "" {
		when, _ := time.Parse(time.RFC3339Nano, date+offset)
		return 0, when
	}
	location := time.Local
	if timezone != "" {
		var err error
		location, err = time.LoadLocation(timezone)
		if err != nil {
			return 0, time.Time{}
		}
	}
	when, _ := time.ParseInLocation("2006-01-02T15:04:05", date, location)
	return 0, when
}

func (target *TextbeeTarget) beginNotification(retries bool) {
	target.deliveryTracker.beginNotification(retries)
	target.scheduledAt = ""
}

func (target *TextbeeTarget) Send(body, title string, _ NotifyType) error {
	body = mergeTitleBody(title, body)
	if len(target.targets) == 0 {
		return fmt.Errorf("no textbee recipients")
	}
	if target.scheduledAt == "" && (target.delay > 0 || !target.fixedDate.IsZero()) {
		now := fixedTime()
		when := target.fixedDate
		if target.delay > 0 {
			when = now.Add(target.delay)
		}
		if !when.After(now) {
			return fmt.Errorf("textbee scheduled delivery time has passed")
		}
		target.scheduledAt = when.UTC().Format("2006-01-02T15:04:05.000Z")
	}
	var outcome sendOutcome
	for index := 0; index < len(target.targets); index += target.batchSize {
		batch := target.targets[index:min(index+target.batchSize, len(target.targets))]
		key := strconv.Itoa(index)
		if target.isDelivered(key) {
			continue
		}
		err := target.sendBatch(key, batch, body)
		outcome.record(err)
		if err == nil {
			target.markDelivered(key)
		}
	}
	return outcome.err()
}

func (target *TextbeeTarget) sendBatch(key string, recipients []string, body string) error {
	data, err := json.Marshal(struct {
		Message     string   `json:"message"`
		Recipients  []string `json:"recipients"`
		Device      string   `json:"deviceId,omitempty"`
		SIM         *int     `json:"simSlotIndex,omitempty"`
		ScheduledAt string   `json:"scheduledAt,omitempty"`
	}{body, recipients, target.device, target.simSlot, target.scheduledAt})
	if err != nil {
		return err
	}
	idempotency := target.recall(key)
	if idempotency == "" {
		idempotency = newUUIDv4()
		target.remember(key, idempotency)
	}
	spec := RequestSpec{
		Method: http.MethodPost,
		URL:    "https://api.textbee.dev/api/v1/gateway/send-sms",
		Headers: map[string]string{
			"User-Agent":      "Apprise",
			"x-api-key":       target.key,
			"Idempotency-Key": idempotency,
			"Content-Type":    "application/json",
			"Accept":          "application/json",
		},
		Body: string(data),
	}
	req, err := spec.HTTPRequest()
	if err != nil {
		return err
	}
	resp, err := httpClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return &HTTPStatusError{StatusCode: resp.StatusCode}
	}
	var result struct {
		Data struct {
			Success bool `json:"success"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return fmt.Errorf("invalid textbee response: %w", err)
	}
	if !result.Data.Success {
		return fmt.Errorf("textbee rejected the message")
	}
	return nil
}
