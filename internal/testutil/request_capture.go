package testutil

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/unraid/apprise-go/internal/notify"
)

type captureTransport struct {
	requests []notify.RequestSpec
}

var captureMu sync.Mutex

func (c *captureTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	body := ""
	if req.Body != nil {
		data, err := io.ReadAll(req.Body)
		if err == nil {
			body = string(data)
		}
		_ = req.Body.Close()
	}

	headers := map[string]string{}
	for key, values := range req.Header {
		headers[key] = strings.Join(values, ",")
	}

	c.requests = append(c.requests, notify.RequestSpec{
		Method:  req.Method,
		URL:     req.URL.String(),
		Headers: headers,
		Body:    body,
	})

	// A test may ask for the first N requests to fail, which is the only way
	// to reach a retry path: every mock here answers 200, so neither
	// implementation ever re-sends without it.
	if failBudget.Add(-1) >= 0 {
		return &http.Response{
			StatusCode: http.StatusInternalServerError,
			Status:     "500 Internal Server Error",
			Body:       io.NopCloser(strings.NewReader(`{"error":"parity forced failure"}`)),
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Request:    req,
		}, nil
	}

	responseBody := "ok"
	statusCode := http.StatusOK
	contentType := "text/plain"
	if strings.HasPrefix(req.URL.Host, "social-messaging.") && req.URL.Path == "/v1/whatsapp/media" {
		responseBody = `{"mediaId":"fixture-media-id"}`
		contentType = "application/json"
	} else if req.URL.Host == "api.callmebot.com" && req.URL.Path == "/whatsapp.php" {
		responseBody = "Message queued"
	} else if req.URL.Hostname() == "sparetext.dev" || req.URL.Hostname() == "sparetext.example" {
		switch req.URL.Path {
		case "/api/v1/media":
			responseBody = `{"media":{"id":"fixture-media"}}`
			statusCode = http.StatusCreated
		case "/api/v1/messages":
			responseBody = `{"batchId":"fixture-batch"}`
			statusCode = http.StatusAccepted
		}
		contentType = "application/json"
	} else if (req.URL.Hostname() == "app.vikunja.cloud" || req.URL.Hostname() == "vikunja.example.org") && strings.HasPrefix(req.URL.Path, "/api/v1/") {
		switch {
		case req.URL.Path == "/api/v1/projects":
			responseBody = `[{"id":21,"title":"Production [Alerts]","identifier":"alerts"}]`
		case req.URL.Path == "/api/v1/labels" && req.Method == http.MethodGet:
			responseBody = `[]`
		case req.URL.Path == "/api/v1/labels" && req.Method == http.MethodPut:
			responseBody = `{"id":9}`
		case strings.HasSuffix(req.URL.Path, "/projectusers"):
			responseBody = `[{"id":7,"username":"alex","name":"Alex Example"}]`
		case strings.HasSuffix(req.URL.Path, "/tasks") && req.Method == http.MethodPut:
			responseBody = `{"id":42}`
		case strings.HasPrefix(req.URL.Path, "/api/v1/tasks/") && req.Method == http.MethodGet:
			responseBody = `{"id":123,"title":"Original title","description":"<p>Old description</p>","done":false,"priority":2}`
		default:
			responseBody = `{}`
		}
		contentType = "application/json"
	} else if req.URL.Hostname() == "teltonika.example" {
		switch req.URL.Path {
		case "/api/login":
			responseBody = `{"success":true,"data":{"token":"fixture-session","expires":300}}`
		case "/api/modems/status":
			responseBody = `{"success":true,"data":[{"id":"1-1"},{"id":"2-1","primary":true}]}`
		case "/api/messages/actions/send":
			responseBody = `{"success":true}`
		}
		contentType = "application/json"
	} else if req.URL.Host == "api.textbee.dev" && req.URL.Path == "/api/v1/gateway/send-sms" {
		responseBody = `{"data":{"success":true}}`
		contentType = "application/json"
	} else if req.URL.Host == "api.vk.ru" {
		switch req.URL.Path {
		case "/method/photos.getMessagesUploadServer":
			responseBody = `{"response":{"upload_url":"https://upload.example.com/vk/photo"}}`
		case "/method/docs.getMessagesUploadServer":
			responseBody = `{"response":{"upload_url":"https://upload.example.com/vk/file"}}`
		case "/method/photos.saveMessagesPhoto":
			responseBody = `{"response":[{"owner_id":1,"id":42,"access_key":"demo"}]}`
		case "/method/docs.save":
			responseBody = `{"response":{"doc":{"owner_id":1,"id":43}}}`
		default:
			responseBody = `{"response":111}`
		}
		contentType = "application/json"
	} else if req.URL.Host == "upload.example.com" && req.URL.Path == "/vk/photo" {
		responseBody = `{"photo":"[123]","server":7,"hash":"hash123"}`
		contentType = "application/json"
	} else if req.URL.Host == "upload.example.com" && req.URL.Path == "/vk/file" {
		responseBody = `{"file":"file123"}`
		contentType = "application/json"
	} else if req.URL.Host == "gate.whapi.cloud" && strings.HasPrefix(req.URL.Path, "/messages/") {
		responseBody = `{"sent":true}`
		contentType = "application/json"
	} else if strings.HasSuffix(req.URL.Host, ".max.ru") && req.URL.Path == "/uploads" {
		responseBody = `{"url":"https://upload.max.ru/upload/demo","token":"token123"}`
		contentType = "application/json"
	} else if req.URL.Host == "wirepusher.com" && req.URL.Path == "/send" {
		values, _ := url.ParseQuery(body)
		results := map[string]string{}
		for _, id := range strings.Split(values.Get("id"), ",") {
			results[id] = "success"
		}
		data, _ := json.Marshal(map[string]any{"results": results})
		responseBody = string(data)
		contentType = "application/json"
	} else if req.URL.Host == "kauth.kakao.com" && req.URL.Path == "/oauth/token" {
		responseBody = `{"access_token":"fixture-kakao-access","expires_in":3600}`
		contentType = "application/json"
	} else if req.Header.Get("Content-Type") == "application/ipp" {
		responseBody = string([]byte{1, 1, 0, 0, 0, 0, 0, 1, 3})
		contentType = "application/ipp"
	} else if req.URL.Host == "callmemcp.com" && req.URL.Path == "/text" {
		responseBody = `{"delivered":true}`
		contentType = "application/json"
	} else if req.URL.Host == "www.taskade.com" && req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/tasks/") {
		responseBody = `{"ok":true,"item":[{"id":"task123"}]}`
		contentType = "application/json"
	} else if req.URL.Host == "api.simplepu.sh" && req.URL.Path == "/v1/user" {
		responseBody = `{"passwordSalt":"account-salt"}`
		contentType = "application/json"
	} else if req.URL.Host == "api.simplepu.sh" && req.URL.Path == "/v1/org/integration/keys" {
		responseBody = `{"scopes":["send"],"enabled":true,"adminPubkeyB64":"AerU8GDWMVAxAcpQ88ahb7m9EYA4tcfGPXJC9BCq5FI=","wrappedKeys":[{"version":1,"blob":"AAECAwQFBgcICQoLDA0ODxAREhMUFRYXWxla8h7qzwxygjDwKeivC0WidcuECuOTsRO4F9p1yETzfCJfL2TJjk9J12Rabt9U"}]}`
		contentType = "application/json"
	} else if req.URL.Host == "api.simplepu.sh" && req.URL.Path == "/v1/tasks/json" {
		var payload struct {
			Files []any `json:"files"`
		}
		_ = json.Unmarshal([]byte(body), &payload)
		created := make([]map[string]string, len(payload.Files))
		for i := range created {
			created[i] = map[string]string{"id": fmt.Sprintf("attachment-%d", i+1)}
		}
		data, _ := json.Marshal(map[string]any{"attachments": created})
		responseBody = string(data)
		contentType = "application/json"
	} else if req.URL.Host == "api.simplepu.sh" && strings.HasSuffix(req.URL.Path, "/upload-url") {
		parts := strings.Split(req.URL.Path, "/")
		responseBody = `{"presignedPutUrl":"https://upload.simplepu.sh/` + parts[len(parts)-2] + `"}`
		contentType = "application/json"
	} else if req.URL.Host == "api.github.com" && req.URL.Path == "/graphql" {
		responseBody = `{"data":{"repository":{"id":"repo-id","discussion":{"id":"discussion-id"},"discussionCategories":{"nodes":[{"id":"general-id","name":"General","slug":"general"},{"id":"ideas-id","name":"Ideas","slug":"ideas"}]}}}}`
		contentType = "application/json"
	} else if req.URL.Host == "api.mobilemessage.com.au" {
		var payload struct {
			Messages []any `json:"messages"`
		}
		_ = json.Unmarshal([]byte(body), &payload)
		results := make([]map[string]string, len(payload.Messages))
		for i := range results {
			results[i] = map[string]string{"status": "success"}
		}
		data, _ := json.Marshal(map[string]any{"status": "complete", "results": results})
		responseBody = string(data)
		contentType = "application/json"
	} else if req.URL.Host == "api.lfg.gm" {
		responseBody = `{"fired":true,"devices":2}`
		contentType = "application/json"
	} else if req.URL.Host == "www.pushplus.plus" {
		responseBody = `{"code":200,"msg":"ok"}`
		contentType = "application/json"
	} else if req.URL.Host == "api.wpush.cn" || req.URL.Host == "sctapi.ftqq.com" ||
		strings.HasSuffix(req.URL.Host, ".push.ft07.com") || strings.HasSuffix(req.URL.Host, ".max.ft07.com") {
		responseBody = `{"code":0}`
		contentType = "application/json"
	} else if req.URL.Host == "files.slack.com" && strings.HasPrefix(req.URL.Path, "/upload/") {
		responseBody = "OK - 70"
	} else if strings.Contains(req.URL.String(), "sendpulse.com/oauth/access_token") {
		responseBody = `{"access_token":"token","expires_in":3600}`
		contentType = "application/json"
	} else if strings.Contains(req.URL.Path, "/api/v4/teams/") && strings.Contains(req.URL.Path, "/channels/name/") {
		responseBody = `{"id":"channelid123"}`
		contentType = "application/json"
	} else if strings.HasSuffix(req.URL.Host, "ringcentral.com") && req.URL.Path == "/restapi/oauth/token" {
		responseBody = `{"access_token":"token","expires_in":3600,"scope":"SMS","owner_id":"owner","endpoint_id":"endpoint"}`
		contentType = "application/json"
	} else if req.URL.Path == "/api/files.getUploadURLExternal" {
		responseBody = `{"ok":true,"file_id":"F123ABC456","upload_url":"https://files.slack.com/upload/v1/ABC123"}`
		contentType = "application/json"
	} else if req.URL.Path == "/api/files.completeUploadExternal" {
		responseBody = `{"ok":true,"files":[{"id":"F123ABC456","title":"pixel.png"}]}`
		contentType = "application/json"
	} else if strings.HasSuffix(req.URL.Path, "/api/v4/files") {
		responseBody = `{"file_infos":[{"id":"fileid123"}]}`
		contentType = "application/json"
	} else if req.URL.Host == "api.x.com" && req.URL.Path == "/2/media/upload" {
		responseBody = `{"data":{"id":"1234567890","media_key":"3_1234567890"}}`
		contentType = "application/json"
	} else if strings.HasSuffix(req.URL.Path, "/xrpc/com.atproto.repo.uploadBlob") {
		responseBody = `{"blob":{"$type":"blob","ref":{"$link":"bafyblob123"},"mimeType":"image/png","size":70}}`
		contentType = "application/json"
	} else if req.URL.Path == "/api/v1/media" {
		responseBody = `{"id":"110001"}`
		contentType = "application/json"
	} else if req.URL.Path == "/api/v3/asset/create" {
		responseBody = `{"code":0,"data":{"url":"https://img.kookapp.cn/assets/pixel.png"}}`
		contentType = "application/json"
	} else if req.URL.Host == "image.groupme.com" {
		responseBody = `{"payload":{"url":"https://i.groupme.com/pixel.png"}}`
		contentType = "application/json"
	} else if strings.Contains(req.URL.Path, "/api/v1/post/container/") {
		responseBody = `{"id":4242}`
		contentType = "application/json"
	} else if req.URL.Path == "/v2/upload-request" {
		responseBody = `{"file_name":"pixel.png","file_type":"image/png","file_url":"https://dl.pushb.com/abc/pixel.png","upload_url":"https://upload.pushbullet.com/upload-legacy/abc"}`
		contentType = "application/json"
	} else if req.URL.Host == "qyapi.weixin.qq.com" && req.URL.Path == "/cgi-bin/gettoken" {
		responseBody = `{"errcode":0,"errmsg":"ok","access_token":"token","expires_in":7200}`
		contentType = "application/json"
	} else if strings.Contains(req.URL.String(), "reddit.com/api/v1/access_token") {
		responseBody = `{"access_token":"token","expires_in":3600}`
		contentType = "application/json"
	} else if req.URL.Host == "public.api.bsky.app" && strings.HasSuffix(req.URL.Path, "/xrpc/com.atproto.identity.resolveHandle") {
		responseBody = `{"did":"did:plc:123"}`
		contentType = "application/json"
	} else if req.URL.Host == "plc.directory" && strings.HasPrefix(req.URL.Path, "/did:plc:") {
		responseBody = `{"service":[{"type":"AtprotoPersonalDataServer","serviceEndpoint":"https://bsky.social"}]}`
		contentType = "application/json"
	} else if strings.Contains(req.URL.Host, "login.microsoftonline.com") && strings.HasSuffix(req.URL.Path, "/oauth2/v2.0/token") {
		responseBody = `{"access_token":"token","expires_in":3600}`
		contentType = "application/json"
	} else if req.URL.Host == "graph.microsoft.com" && strings.HasSuffix(req.URL.Path, "/attachments/createUploadSession") {
		responseBody = `{"uploadUrl":"https://upload.example.com/session123"}`
		contentType = "application/json"
	} else if req.URL.Host == "graph.microsoft.com" && strings.HasSuffix(req.URL.Path, "/messages") && req.Method == http.MethodPost {
		responseBody = `{"id":"draft123"}`
		contentType = "application/json"
	} else if req.URL.Host == "upload.example.com" {
		responseBody = `{}`
		contentType = "application/json"
	} else if req.URL.Host == "graph.microsoft.com" && strings.HasPrefix(req.URL.Path, "/v1.0/users/") && req.Method == http.MethodGet {
		responseBody = `{"mail":"user@example.com","userPrincipalName":"user@example.com","displayName":"Apprise"}`
		contentType = "application/json"
	} else if req.URL.Host == "api.twitter.com" && req.URL.Path == "/2/users/by" {
		names := []string{}
		for _, entry := range req.URL.Query()["usernames"] {
			names = append(names, strings.Split(entry, ",")...)
		}
		if len(names) == 0 {
			names = []string{"user"}
		}
		entries := make([]map[string]string, 0, len(names))
		for _, name := range names {
			entries = append(entries, map[string]string{
				"username": name,
				"id":       "123",
			})
		}
		if data, err := json.Marshal(map[string]any{"data": entries}); err == nil {
			responseBody = string(data)
			contentType = "application/json"
		}
	} else if req.URL.Host == "api.twitter.com" && req.URL.Path == "/2/users/me" {
		responseBody = `{"data":{"id":"123","username":"apprise"}}`
		contentType = "application/json"
	} else if req.URL.Host == "slack.com" && req.URL.Path == "/api/users.lookupByEmail" {
		responseBody = `{"ok":true,"user":{"id":"U123"}}`
		contentType = "application/json"
	} else if req.URL.Host == "slack.com" && req.URL.Path == "/api/chat.postMessage" {
		responseBody = `{"ok":true,"ts":"123.456","channel":"C123456"}`
		contentType = "application/json"
	} else if strings.HasSuffix(req.URL.Path, "/xrpc/com.atproto.server.createSession") {
		responseBody = `{"accessJwt":"token","refreshJwt":"refresh"}`
		contentType = "application/json"
	} else if strings.HasSuffix(req.URL.Path, "/xrpc/com.atproto.repo.createRecord") {
		responseBody = `{"uri":"at://example/post"}`
		contentType = "application/json"
	} else if strings.Contains(req.URL.Path, "/Users/AuthenticateByName") {
		responseBody = `{"AccessToken":"token","Id":"user-id","User":{"Id":"user-id"}}`
		contentType = "application/json"
	} else if req.Method == http.MethodGet && req.URL.Path == "/Sessions" {
		responseBody = `[{"Id":"session-id"}]`
		contentType = "application/json"
	} else if req.URL.Host == "api.twist.com" && strings.HasSuffix(req.URL.Path, "/users/login") {
		responseBody = `{"token":"token","default_workspace":12345}`
		contentType = "application/json"
	} else if req.URL.Host == "api.twist.com" && strings.HasSuffix(req.URL.Path, "/channels/get") {
		responseBody = `[{"id":123,"name":"general","workspace_id":12345}]`
		contentType = "application/json"
	} else if req.URL.Host == "oauth2.googleapis.com" && req.URL.Path == "/token" {
		responseBody = `{"access_token":"token","expires_in":3600}`
		contentType = "application/json"
	} else if req.URL.Path == "/.well-known/matrix/client" {
		scheme := req.URL.Scheme
		if scheme == "" {
			scheme = "https"
		}
		baseURL := fmt.Sprintf("%s://%s", scheme, req.URL.Host)
		responseBody = fmt.Sprintf(`{"m.homeserver":{"base_url":"%s"}}`, baseURL)
		contentType = "application/json"
	} else if strings.HasSuffix(req.URL.Path, "/_matrix/client/versions") {
		responseBody = `{"versions":["r0"]}`
		contentType = "application/json"
	} else if strings.Contains(req.URL.Path, "/_matrix/client/") && strings.HasSuffix(req.URL.Path, "/login") {
		host := req.URL.Hostname()
		if host == "" {
			host = req.URL.Host
		}
		// A device id is what e2ee binds its keys to; without one the flow
		// cannot upload them.
		responseBody = fmt.Sprintf(`{"access_token":"token","home_server":"%s","user_id":"@user:%s","device_id":"APPRISEDEVICE"}`, host, host)
		contentType = "application/json"
	} else if strings.Contains(req.URL.Path, "/_matrix/client/") && strings.HasSuffix(req.URL.Path, "/register") {
		host := req.URL.Hostname()
		if host == "" {
			host = req.URL.Host
		}
		responseBody = fmt.Sprintf(`{"access_token":"token","home_server":"%s","user_id":"@user:%s","device_id":"APPRISEDEVICE"}`, host, host)
		contentType = "application/json"
	} else if strings.Contains(req.URL.Path, "/_matrix/client/") && strings.HasSuffix(req.URL.Path, "/account/whoami") {
		host := req.URL.Hostname()
		responseBody = fmt.Sprintf(`{"user_id":"@user:%s","device_id":"APPRISEDEVICE"}`, host)
		contentType = "application/json"
	} else if strings.Contains(req.URL.Path, "/_matrix/client/") && strings.Contains(req.URL.Path, "/join/") {
		host := req.URL.Hostname()
		if host == "" {
			host = req.URL.Host
		}
		responseBody = fmt.Sprintf(`{"room_id":"!room:%s"}`, host)
		contentType = "application/json"
	} else if strings.Contains(req.URL.Path, "/_matrix/client/") && strings.HasSuffix(req.URL.Path, "/createRoom") {
		host := req.URL.Hostname()
		if host == "" {
			host = req.URL.Host
		}
		responseBody = fmt.Sprintf(`{"room_id":"!room:%s","room_alias":"#room:%s"}`, host, host)
		contentType = "application/json"
	} else if strings.Contains(req.URL.Path, "/_matrix/client/") && strings.Contains(req.URL.Path, "/directory/room/") {
		host := req.URL.Hostname()
		if host == "" {
			host = req.URL.Host
		}
		responseBody = fmt.Sprintf(`{"room_id":"!room:%s"}`, host)
		contentType = "application/json"
	} else if strings.Contains(req.URL.Path, "/_matrix/client/") && strings.HasSuffix(req.URL.Path, "/joined_rooms") {
		host := req.URL.Hostname()
		if host == "" {
			host = req.URL.Host
		}
		responseBody = fmt.Sprintf(`{"joined_rooms":["#room:%s"]}`, host)
		contentType = "application/json"
	} else if strings.HasSuffix(req.URL.Path, "/keys/upload") {
		responseBody = `{"one_time_key_counts":{"signed_curve25519":50}}`
		contentType = "application/json"
	} else if strings.HasSuffix(req.URL.Path, "/keys/query") {
		responseBody = matrixE2EEDeviceKeys()
		contentType = "application/json"
	} else if strings.HasSuffix(req.URL.Path, "/keys/claim") {
		responseBody = matrixE2EEClaimedKey()
		contentType = "application/json"
	} else if strings.Contains(req.URL.Path, "/state/m.room.encryption") {
		responseBody = `{"algorithm":"m.megolm.v1.aes-sha2"}`
		contentType = "application/json"
	} else if strings.HasSuffix(req.URL.Path, "/joined_members") {
		responseBody = `{"joined":{"` + matrixE2EEUserID + `":{"display_name":"target"}}}`
		contentType = "application/json"
	} else if strings.Contains(req.URL.Path, "/sendToDevice/m.room.encrypted") {
		responseBody = `{}`
		contentType = "application/json"
	} else if strings.Contains(req.URL.Path, "/send/m.room.encrypted") {
		responseBody = `{"event_id":"$encrypted"}`
		contentType = "application/json"
	} else if strings.Contains(req.URL.Path, "/_matrix/client/") && strings.Contains(req.URL.Path, "/send/m.room.message") {
		responseBody = `{"event_id":"$event"}`
		contentType = "application/json"
	} else if strings.Contains(req.URL.Path, "/_matrix/client/") && strings.HasSuffix(req.URL.Path, "/logout") {
		responseBody = `{}`
		contentType = "application/json"
	} else if strings.Contains(req.URL.Path, "/_matrix/media/") && strings.HasSuffix(req.URL.Path, "/upload") {
		host := req.URL.Hostname()
		if host == "" {
			host = req.URL.Host
		}
		responseBody = fmt.Sprintf(`{"content_uri":"mxc://%s/abc"}`, host)
		contentType = "application/json"
	} else if strings.HasSuffix(req.URL.Path, "/api/v1/login") {
		responseBody = `{"status":"success","data":{"authToken":"token","userId":"user-id"}}`
		contentType = "application/json"
	} else if strings.HasSuffix(req.URL.Path, "/api/v1/logout") {
		responseBody = `{}`
		contentType = "application/json"
	} else if req.URL.Host == "wxpusher.zjiecode.com" && req.URL.Path == "/api/send/message" {
		responseBody = `{"code":1000,"msg":"ok"}`
		contentType = "application/json"
	} else if strings.HasSuffix(req.URL.Host, "pingram.io") {
		responseBody = `{"ok":true}`
		contentType = "application/json"
	} else if req.URL.Host == "api.sendpulse.com" && strings.HasSuffix(req.URL.Path, "/smtp/emails") {
		responseBody = `{"result":true}`
		contentType = "application/json"
	} else if req.URL.Host == "www.pushsafer.com" && req.URL.Path == "/api" {
		responseBody = `{"status":1,"success":"ok"}`
		contentType = "application/json"
	} else if req.URL.Host == "oauth.reddit.com" && req.URL.Path == "/api/submit" {
		responseBody = `{"json":{"errors":[]}}`
		contentType = "application/json"
	} else if req.URL.Host == "api.simplepush.io" && req.URL.Path == "/send" {
		responseBody = `{"status":"OK","message":"OK"}`
		contentType = "application/json"
	} else if req.URL.Host == "voip.ms" && req.URL.Path == "/api/v1/rest.php" {
		responseBody = `{"status":"success","message":"ok"}`
		contentType = "application/json"
	} else if strings.HasSuffix(req.URL.Path, "/api/message") {
		responseBody = `{"result":true}`
		contentType = "application/json"
	} else if req.URL.Hostname() == "www.hampager.de" && req.URL.Path == "/calls" {
		responseBody = `{"ok":true}`
		contentType = "application/json"
	} else if req.URL.Host == "api.pushy.me" && req.URL.Path == "/push" {
		responseBody = `{"success":true,"id":"id","info":{"devices":1}}`
		contentType = "application/json"
	} else if req.URL.Path == "/jsonrpc/sms" {
		responseBody = `{"result":{"status":"ok"}}`
		contentType = "application/json"
	} else if req.URL.Path == "/v2/alerts" && (req.URL.Host == "api.opsgenie.com" || req.URL.Host == "api.eu.opsgenie.com") {
		responseBody = `{"requestId":"request"}`
		contentType = "application/json"
	} else if req.URL.Host == "www.dmc.sfr-sh.fr" && strings.HasSuffix(req.URL.Path, "/DmcWS/1.5.8/JsonService/MessagesUnitairesWS/addSingleCall") {
		responseBody = `{"success":true}`
		contentType = "application/json"
	} else if strings.Contains(req.URL.Host, "sns.") && strings.Contains(body, "Action=CreateTopic") {
		responseBody = `<CreateTopicResponse><CreateTopicResult><TopicArn>arn:aws:sns:us-east-1:000000000000:topic</TopicArn></CreateTopicResult></CreateTopicResponse>`
		contentType = "application/xml"
	}

	status := statusCode
	if req.URL.Hostname() == "www.hampager.de" && req.URL.Path == "/calls" {
		status = http.StatusCreated
	}
	resp := &http.Response{
		StatusCode: status,
		Body:       io.NopCloser(strings.NewReader(responseBody)),
		Header:     make(http.Header),
		Request:    req,
	}
	resp.Header.Set("Content-Type", contentType)

	return resp, nil
}

func CaptureGoRequests(t *testing.T, send func() error) []notify.RequestSpec {
	t.Helper()

	specs, err := CaptureGoRequestsResult(t, send)
	if err != nil {
		t.Fatalf("send request failed: %v", err)
	}
	return specs
}

func CaptureGoRequestsResult(t *testing.T, send func() error) ([]notify.RequestSpec, error) {
	t.Helper()

	captureMu.Lock()
	defer captureMu.Unlock()

	capture := &captureTransport{}
	previous := http.DefaultTransport
	http.DefaultTransport = capture
	defer func() {
		http.DefaultTransport = previous
	}()

	err := send()
	return capture.requests, err
}

// failBudget counts down the requests that must fail before the mocks answer
// normally. It is a counter rather than a flag so a retry can be observed
// succeeding on the attempt after its budget runs out.
var failBudget atomic.Int64

// FailNextRequests makes the next count requests answer 500. The returned
// function clears the budget, so a test cannot leak one into the next.
func FailNextRequests(count int) func() {
	failBudget.Store(int64(count))

	return func() { failBudget.Store(0) }
}
