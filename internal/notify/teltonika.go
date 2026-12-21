package notify

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var teltonikaModem = regexp.MustCompile(`^[0-9][0-9.-]{0,31}$`)

type TeltonikaTarget struct {
	deliveryTracker
	user, password, endpoint, modem string
	recipients                      []string
	store                           Store
}

func NewTeltonikaTarget(parsed *ParsedURL) (*TeltonikaTarget, error) {
	if parsed.User == "" || parsed.Password == "" || !isValidHostname(parsed.Host) {
		return nil, fmt.Errorf("missing Teltonika router host, username or password")
	}
	modem := strings.TrimSpace(parsed.Query["modem"])
	if modem != "" && !teltonikaModem.MatchString(modem) {
		return nil, fmt.Errorf("invalid Teltonika modem")
	}
	scheme := "http"
	if parsed.Scheme == "teltonikas" {
		scheme = "https"
	}
	host := parsed.Host
	if parsed.HasPort && parsed.Port != 0 {
		host = net.JoinHostPort(strings.Trim(host, "[]"), strconv.Itoa(parsed.Port))
	} else if strings.Contains(host, ":") {
		host = "[" + strings.Trim(host, "[]") + "]"
	}

	recipients := smsPhoneTargets(parsed, 10, false)
	for index := range recipients {
		recipients[index] = "+" + recipients[index]
	}
	return &TeltonikaTarget{
		user: parsed.User, password: parsed.Password, endpoint: scheme + "://" + host + "/api",
		modem: modem, recipients: recipients, store: StoreFor(parsed),
	}, nil
}

func (target *TeltonikaTarget) Send(body, title string, _ NotifyType) error {
	body = mergeTitleBody(title, body)
	if len(target.recipients) == 0 {
		return fmt.Errorf("no Teltonika recipients")
	}
	token, err := target.session()
	if err != nil {
		return err
	}
	modem, err := target.modemID(token)
	if err != nil {
		return err
	}

	var outcome sendOutcome
	for _, recipient := range target.recipients {
		if target.isDelivered(recipient) {
			continue
		}
		payload := map[string]any{
			"data": map[string]string{"number": recipient, "message": body, "modem": modem},
		}
		_, err := target.call("/messages/actions/send", token, payload)
		outcome.record(err)
		if isTeltonikaUnauthorized(err) {
			break
		}
		if err == nil {
			target.markDelivered(recipient)
		}
	}
	return outcome.err()
}

func (target *TeltonikaTarget) session() (string, error) {
	var token string
	if storeGetJSON(target.store, "session_token", &token) && token != "" {
		return token, nil
	}
	payload := map[string]string{"username": target.user, "password": target.password}
	result, err := target.call("/login", "", payload)
	if err != nil {
		return "", err
	}
	data, _ := result["data"].(map[string]any)
	token, _ = data["token"].(string)
	if token == "" || strings.ContainsAny(token, "\r\n") {
		return "", fmt.Errorf("invalid session token from Teltonika login")
	}

	expiry := 300
	switch seconds := data["expires"].(type) {
	case float64:
		bounded := math.Min(math.Max(seconds, 0), 86410)
		expiry = int(bounded)
	case string:
		if parsed, err := strconv.Atoi(seconds); err == nil {
			expiry = min(max(parsed, 0), 86410)
		}
	}
	if err := target.store.Set("session_token", token, time.Duration(min(max(expiry-10, 10), 86400))*time.Second); err != nil {
		return "", err
	}
	return token, nil
}

func (target *TeltonikaTarget) modemID(token string) (string, error) {
	if target.modem != "" {
		return target.modem, nil
	}
	var modem string
	if storeGetJSON(target.store, "modem", &modem) && modem != "" {
		return modem, nil
	}
	result, err := target.call("/modems/status", token, nil)
	if err != nil {
		return "", err
	}
	entries, _ := result["data"].([]any)
	for _, entry := range entries {
		data, _ := entry.(map[string]any)
		if id, ok := data["id"].(string); ok && id != "" {
			if modem == "" || hasServiceError(data["primary"]) {
				modem = id
			}
			if hasServiceError(data["primary"]) {
				break
			}
		}
	}
	if modem == "" {
		return "", fmt.Errorf("no modem returned by Teltonika")
	}
	if err := target.store.Set("modem", modem, 24*time.Hour); err != nil {
		return "", err
	}
	return modem, nil
}

func (target *TeltonikaTarget) call(path, token string, payload any) (map[string]any, error) {
	spec := RequestSpec{
		Method:  http.MethodGet,
		URL:     target.endpoint + path,
		Headers: map[string]string{"User-Agent": "Apprise", "Accept": "application/json"},
	}
	if token != "" {
		spec.Headers["Authorization"] = "Bearer " + token
	}
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		spec.Method = http.MethodPost
		spec.Body = string(encoded)
		spec.Headers["Content-Type"] = "application/json"
	}
	result, err := sendSMSRequest(spec, http.StatusOK)
	if isTeltonikaUnauthorized(err) {
		if clearErr := target.store.Clear("session_token"); clearErr != nil {
			err = errors.Join(err, clearErr)
		}
	}
	if err != nil {
		return nil, err
	}
	if result["success"] != true {
		return nil, fmt.Errorf("request rejected by Teltonika")
	}
	return result, nil
}

func isTeltonikaUnauthorized(err error) bool {
	var status *HTTPStatusError
	return errors.As(err, &status) && status.StatusCode == http.StatusUnauthorized
}
