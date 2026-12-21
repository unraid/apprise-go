package notify

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const kakaoAuthURL = "https://kauth.kakao.com/oauth/token"
const kakaoMeURL = "https://kapi.kakao.com/v2/api/talk/memo/default/send"
const kakaoFriendURL = "https://kapi.kakao.com/v1/api/talk/friends/message/default/send"

var kakaoCredential = regexp.MustCompile(`(?i)^[a-z0-9]+$`)
var kakaoToken = regexp.MustCompile(`(?i)^[a-z0-9_-]+$`)

type KakaoTalkTarget struct {
	deliveryTracker
	clientID, secret, refreshToken, link string
	recipients                           []string
	store                                Store
}

func NewKakaoTalkTarget(parsed *ParsedURL) (*KakaoTalkTarget, error) {
	path := splitPath(parsed.Path)
	if !kakaoCredential.MatchString(parsed.Host) || len(path) == 0 || !kakaoToken.MatchString(path[0]) {
		return nil, fmt.Errorf("invalid KakaoTalk client ID or refresh token")
	}
	secret := cmp.Or(parsed.Query["secret"], parsed.User)
	if secret != "" && !kakaoCredential.MatchString(secret) {
		return nil, fmt.Errorf("invalid KakaoTalk client secret")
	}
	target := &KakaoTalkTarget{clientID: parsed.Host, secret: secret, refreshToken: path[0],
		link:  cmp.Or(strings.TrimSpace(parsed.Query["link"]), "https://developers.kakao.com"),
		store: StoreFor(parsed)}
	entries := append(path[1:], parseDelimitedList(strings.NewReplacer("/", ",", "|", ",").Replace(parsed.Query["to"]))...)
	for _, recipient := range sortedUniqueTargets(entries) {
		if strings.EqualFold(recipient, "me") {
			target.recipients = append(target.recipients, "me")
		} else if kakaoToken.MatchString(recipient) {
			target.recipients = append(target.recipients, recipient)
		}
	}
	if len(entries) == 0 {
		target.recipients = []string{"me"}
	}
	return target, nil
}

func (target *KakaoTalkTarget) storedString(key string) string {
	var token string
	if data, found := target.store.Get(key); found {
		_ = json.Unmarshal(data, &token)
	}
	return token
}

func kakaoExpiry(raw json.RawMessage, fallback time.Duration) time.Duration {
	seconds, err := strconv.ParseInt(strings.Trim(string(raw), `"`), 10, 32)
	if err != nil || seconds <= 0 {
		return fallback
	}
	return time.Duration(seconds) * time.Second
}

func (target *KakaoTalkTarget) accessToken() (string, error) {
	if token := target.storedString("access_token"); token != "" {
		return token, nil
	}
	form := url.Values{
		"grant_type": {"refresh_token"}, "client_id": {target.clientID},
		"refresh_token": {cmp.Or(target.storedString("refresh_token"), target.refreshToken)},
	}
	if target.secret != "" {
		form.Set("client_secret", target.secret)
	}
	request := kakaoRequest(kakaoAuthURL, "", form)
	response, err := request.HTTPRequest()
	if err != nil {
		return "", err
	}
	result, err := httpClient().Do(response)
	if err != nil {
		return "", err
	}
	defer result.Body.Close()
	if result.StatusCode != http.StatusOK {
		return "", &HTTPStatusError{StatusCode: result.StatusCode}
	}
	var tokens struct {
		AccessToken      string          `json:"access_token"`
		RefreshToken     string          `json:"refresh_token"`
		AccessExpiresIn  json.RawMessage `json:"expires_in"`
		RefreshExpiresIn json.RawMessage `json:"refresh_token_expires_in"`
	}
	if err := json.NewDecoder(result.Body).Decode(&tokens); err != nil {
		return "", fmt.Errorf("invalid KakaoTalk token response: %w", err)
	}
	if tokens.AccessToken == "" {
		return "", fmt.Errorf("missing KakaoTalk access token")
	}
	if tokens.RefreshToken != "" {
		if err := target.store.Set("refresh_token", tokens.RefreshToken, kakaoExpiry(tokens.RefreshExpiresIn, 0)); err != nil {
			return "", fmt.Errorf("store rotated KakaoTalk token: %w", err)
		}
	}
	ttl := max(time.Minute, kakaoExpiry(tokens.AccessExpiresIn, 12*time.Hour)-time.Minute)
	if err := target.store.Set("access_token", tokens.AccessToken, ttl); err != nil {
		return "", fmt.Errorf("store KakaoTalk access token: %w", err)
	}
	return tokens.AccessToken, nil
}

func (target *KakaoTalkTarget) Send(body, title string, _ NotifyType) error {
	body = mergeTitleBody(title, body)
	if len(target.recipients) == 0 {
		return fmt.Errorf("missing KakaoTalk recipients")
	}
	token, err := target.accessToken()
	if err != nil {
		return err
	}
	text, err := json.Marshal(body)
	if err != nil {
		return err
	}
	link, err := json.Marshal(target.link)
	if err != nil {
		return err
	}
	template := fmt.Sprintf(`{"object_type": "text", "text": %s, "link": {"web_url": %s, "mobile_web_url": %s}}`, text, link, link)
	var outcome sendOutcome
	for _, recipient := range target.recipients {
		if target.isDelivered(recipient) {
			continue
		}
		form := url.Values{"template_object": {template}}
		endpoint := kakaoMeURL
		if recipient != "me" {
			endpoint = kakaoFriendURL
			form.Set("receiver_uuids", fmt.Sprintf(`["%s"]`, recipient))
		}
		err := sendRequestAccepting(kakaoRequest(endpoint, token, form), http.StatusOK)
		var status *HTTPStatusError
		if errors.As(err, &status) && status.StatusCode == http.StatusUnauthorized {
			if clearErr := target.store.Clear("access_token"); clearErr != nil {
				err = errors.Join(err, clearErr)
			}
		}
		outcome.record(err)
		if err == nil {
			target.markDelivered(recipient)
		}
	}
	return outcome.err()
}

func kakaoRequest(endpoint, token string, form url.Values) RequestSpec {
	headers := map[string]string{"User-Agent": "Apprise", "Accept": "application/json",
		"Content-Type": "application/x-www-form-urlencoded"}
	if token != "" {
		headers["Authorization"] = "Bearer " + token
	}
	return RequestSpec{Method: http.MethodPost, URL: endpoint, Headers: headers, Body: form.Encode()}
}
