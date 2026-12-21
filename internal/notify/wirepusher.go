package notify

import (
	"cmp"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
)

var wirePusherIDPattern = regexp.MustCompile(`(?i)^[a-z0-9]{4,32}$`)
var wirePusherEncoding = base64.NewEncoding("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-.").WithPadding('_')

type wirePusherTarget struct {
	deliveryTracker
	targets   []string
	kind      string
	emergency bool
	callback  string
	action    string
	image     string
	password  string
}

func NewWirePusherTarget(parsed *ParsedURL) (Sender, error) {
	var targets []string
	entries := append([]string{parsed.Host}, splitPath(parsed.Path)...)
	for _, entry := range sortedUniqueTargets(append(entries, parseDelimitedList(parsed.Query["to"])...)) {
		if wirePusherIDPattern.MatchString(entry) {
			targets = append(targets, entry)
		}
	}
	emergency := false
	if priority := parsed.Query["priority"]; priority != "" {
		index := matchPushChoice(priority, []string{"normal", "emergency"})
		if index < 0 {
			return nil, fmt.Errorf("invalid WirePusher priority")
		}
		emergency = index == 1
	}
	return &wirePusherTarget{
		targets: targets, kind: strings.TrimSpace(parsed.Query["type"]), emergency: emergency,
		callback: parsed.Query["callback"], action: cmp.Or(parsed.Query["action"], parsed.Query["click"]),
		image: parsed.Query["image_url"], password: parsed.Query["password"],
	}, nil
}

func (target *wirePusherTarget) Send(body, title string, _ NotifyType) error {
	if len(target.targets) == 0 {
		return fmt.Errorf("no valid WirePusher targets")
	}
	var fields formFields
	title = cmp.Or(title, "Apprise Notifications")
	if target.password != "" {
		iv := make([]byte, aes.BlockSize)
		if _, err := rand.Read(iv); err != nil {
			return err
		}
		fields.Set("iv", hex.EncodeToString(iv))
		title = encryptWirePusher(title, target.password, iv)
		body = encryptWirePusher(body, target.password, iv)
	}
	fields.Set("title", title)
	fields.Set("message", body)
	if target.kind != "" {
		fields.Set("type", target.kind)
	}
	if target.emergency {
		fields.Set("priority", "emergency")
		if target.callback != "" {
			fields.Set("callback", target.callback)
		}
	}
	if target.action != "" {
		fields.Set("action", target.action)
	}
	if target.image != "" {
		fields.Set("image_url", target.image)
	}

	var pending []string
	for _, id := range target.targets {
		if !target.isDelivered(id) {
			pending = append(pending, id)
		}
	}
	var outcome sendOutcome
	for batch := range slices.Chunk(pending, 5) {
		fields.Set("id", strings.Join(batch, ","))
		err := sendPushRequest(RequestSpec{
			Method: http.MethodPost, URL: "https://wirepusher.com/send",
			Headers: map[string]string{"User-Agent": "Apprise", "Content-Type": "application/x-www-form-urlencoded"},
			Body:    fields.Encode(),
		}, func(response *http.Response) error {
			if err := requirePushStatus(response, http.StatusOK); err != nil {
				return err
			}
			var result struct {
				Results map[string]string `json:"results"`
			}
			if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
				return fmt.Errorf("invalid WirePusher response")
			}
			failed := 0
			for _, id := range batch {
				if result.Results[id] == "success" {
					target.markDelivered(id)
				} else {
					failed++
				}
			}
			if failed > 0 {
				return fmt.Errorf("WirePusher did not confirm delivery to %d targets", failed)
			}
			return nil
		})
		outcome.record(err)
	}
	return outcome.err()
}

// WirePusher defines the derivation, padding and ciphertext alphabet on the
// wire. Use the standard AES implementation with the recipient app's format.
func encryptWirePusher(value, password string, iv []byte) string {
	key := sha1.Sum([]byte(password))
	block, _ := aes.NewCipher(key[:aes.BlockSize])
	data := []byte(value)
	padding := aes.BlockSize - len(data)%aes.BlockSize
	for range padding {
		data = append(data, byte(padding))
	}
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(data, data)
	return wirePusherEncoding.EncodeToString(data)
}
