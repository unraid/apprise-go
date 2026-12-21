package notify

import (
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const vikunjaCacheLifetime = 6 * time.Hour

var vikunjaTokenPattern = regexp.MustCompile(`(?i)^[a-z0-9_.-]+$`)
var vikunjaIDPattern = regexp.MustCompile(`^[1-9][0-9]{0,18}$`)
var vikunjaDurationPattern = regexp.MustCompile(`(?i)^([0-9]{1,4})\s*([smhdw]?)$`)
var vikunjaHTMLBlock = regexp.MustCompile(`(?i)^\s*<(p|h[1-6]|ul|ol|pre|blockquote|table|div|hr)\b`)
var vikunjaPrioritySpace = regexp.MustCompile(`[\s_-]+`)

type vikunjaRecipient struct {
	name string
	task bool
}

type vikunjaTarget struct {
	deliveryTracker
	endpoint, token, update   string
	targets                   []vikunjaRecipient
	labelNames, assigneeNames []string
	priority                  int
	color                     bool
	due                       time.Duration
	reminders                 []time.Duration
	timezone                  *time.Location
	store                     Store
	cacheNamespace            string
}

func NewVikunjaTarget(parsed *ParsedURL) (Sender, error) {
	token := cmp.Or(parsed.Query["token"], parsed.User)
	host := parsed.Host
	if override := parsed.Query["host"]; override != "" {
		token = cmp.Or(token, host)
		host = override
	}
	mode := "cloud"
	if raw := parsed.Query["mode"]; raw != "" {
		modes := []string{"cloud", "private"}
		index := matchPushChoice(raw, modes)
		if index < 0 {
			return nil, fmt.Errorf("invalid Vikunja mode")
		}
		mode = modes[index]
	} else if token != "" && host != "" {
		mode = "private"
	}
	endpoint := "https://app.vikunja.cloud/api/v1/"
	if mode == "cloud" {
		token = cmp.Or(token, host)
	} else {
		if !isValidHostname(host) && net.ParseIP(host) == nil {
			return nil, fmt.Errorf("invalid Vikunja server hostname")
		}
		port := parsed.Port
		if raw := parsed.Query["port"]; raw != "" {
			var err error
			port, err = strconv.Atoi(raw)
			if err != nil || port < 1 || port > 65535 {
				return nil, fmt.Errorf("invalid Vikunja server port")
			}
		}
		if port != 0 {
			host = net.JoinHostPort(host, strconv.Itoa(port))
		} else if strings.Contains(host, ":") {
			host = "[" + host + "]"
		}
		protocol := "http"
		if parsed.Scheme == "vikunjas" {
			protocol = "https"
		}
		base := url.URL{Scheme: protocol, Host: host, Path: "/api/v1/"}
		endpoint = base.String()
	}
	if len(token) < 8 || len(token) > 1024 || !vikunjaTokenPattern.MatchString(token) {
		return nil, fmt.Errorf("invalid Vikunja API token")
	}
	target := &vikunjaTarget{
		endpoint: endpoint, token: token, update: "comment", color: parseBoolWithDefault(parsed.Query["color"], true),
		timezone: parseTimezone(parsed.Query["tz"]), store: StoreFor(parsed),
		cacheNamespace: fmt.Sprintf("%x/", sha256.Sum256([]byte(endpoint+"\x00"+token))),
	}
	if raw := parsed.Query["update"]; raw != "" {
		updates := []string{"comment", "append", "timestamp", "replace"}
		index := matchPushChoice(raw, updates)
		if index < 0 {
			return nil, fmt.Errorf("invalid Vikunja update mode")
		}
		target.update = updates[index]
	}
	if raw := parsed.Query["priority"]; raw != "" {
		choices := []string{"low", "medium", "high", "urgent", "now", "donow", "1", "2", "3", "4", "5"}
		values := []int{1, 2, 3, 4, 5, 5, 1, 2, 3, 4, 5}
		index := matchPushChoice(vikunjaPrioritySpace.ReplaceAllString(raw, ""), choices)
		if index < 0 {
			return nil, fmt.Errorf("invalid Vikunja priority")
		}
		target.priority = values[index]
	}
	if raw := parsed.Query["due"]; strings.TrimSpace(raw) != "" {
		target.due = vikunjaDuration(raw)
		if target.due == 0 {
			return nil, fmt.Errorf("invalid Vikunja due date offset")
		}
	}
	for _, raw := range parseDelimitedList(parsed.Query["remind"]) {
		delay := vikunjaDuration(raw)
		if delay < time.Minute {
			return nil, fmt.Errorf("reminder offset is less than one minute")
		}
		target.reminders = append(target.reminders, delay)
	}
	target.labelNames = vikunjaNames(parsed.Query["labels"])
	for _, name := range append(vikunjaNames(parsed.Query["assignees"]), vikunjaNames(parsed.Query["assign"])...) {
		target.assigneeNames = append(target.assigneeNames, strings.TrimPrefix(name, "@"))
	}
	for _, entry := range append(splitPath(parsed.Path), vikunjaNames(parsed.Query["to"])...) {
		for _, name := range vikunjaNames(entry) {
			if vikunjaIDPattern.MatchString(name) {
				target.targets = append(target.targets, vikunjaRecipient{name: name, task: true})
			} else if project := strings.TrimSpace(strings.TrimPrefix(name, "#")); project != "" {
				target.targets = append(target.targets, vikunjaRecipient{name: project})
			}
		}
	}
	return target, nil
}

func vikunjaDuration(raw string) time.Duration {
	match := vikunjaDurationPattern.FindStringSubmatch(strings.TrimSpace(raw))
	if match == nil {
		return 0
	}
	value, _ := strconv.Atoi(match[1])
	units := map[string]time.Duration{"": time.Minute, "s": time.Second, "m": time.Minute, "h": time.Hour, "d": 24 * time.Hour, "w": 7 * 24 * time.Hour}
	return time.Duration(value) * units[strings.ToLower(match[2])]
}

func vikunjaNames(raw string) []string {
	var names []string
	for part := range strings.SplitSeq(raw, ",") {
		if value := strings.TrimSpace(part); value != "" {
			names = append(names, value)
		}
	}
	return names
}

func (target *vikunjaTarget) Send(body, title string, notifyType NotifyType) error {
	return target.SendWithAttachments(body, title, notifyType, nil)
}

func (target *vikunjaTarget) SendWithAttachments(body, title string, notifyType NotifyType, attachments []Attachment) error {
	if len(target.targets) == 0 {
		return fmt.Errorf("no valid Vikunja projects or tasks")
	}
	var outcome sendOutcome
	for _, destination := range target.targets {
		key := "project/" + destination.name
		if destination.task {
			key = "task/" + destination.name
		}
		if target.isDelivered(key) {
			continue
		}
		id := destination.name
		var err error
		if destination.task {
			err = target.updateTask(key, id, body, title)
		} else {
			id, err = target.newTask(key, destination.name, body, title, notifyType)
		}
		if err == nil {
			err = target.attach(key, id, attachments)
		}
		outcome.record(err)
		if err == nil {
			target.markDelivered(key)
		}
	}
	return outcome.err()
}

func (target *vikunjaTarget) updateTask(key, id, body, title string) error {
	updateKey := "update/" + key
	if target.isDelivered(updateKey) || (strings.TrimSpace(body) == "" && strings.TrimSpace(title) == "") {
		return nil
	}
	message := body
	if title != "" {
		message = "<p><strong>" + escapeHTML(title, false, false) + "</strong></p>" + body
	}
	var err error
	path := "tasks/" + id
	if target.update == "comment" {
		err = target.doJSON(http.MethodPut, path+"/comments", map[string]string{"comment": message}, nil)
	} else {
		var task map[string]any
		if err = target.doJSON(http.MethodGet, path, nil, &task); err != nil {
			return err
		}
		if task == nil {
			return fmt.Errorf("task missing from Vikunja response")
		}
		if target.update == "replace" {
			if title != "" {
				task["title"] = runePrefix(title, 250)
			}
			if body != "" {
				task["description"] = body
			}
		} else {
			if !vikunjaHTMLBlock.MatchString(message) {
				message = "<p>" + message + "</p>"
			}
			if target.update == "timestamp" {
				now := fixedTime()
				if target.timezone != nil {
					now = now.In(target.timezone)
				}
				message = "<p><strong>" + now.Format("2006-01-02 15:04:05") + ":</strong></p>" + message
			}
			description, _ := task["description"].(string)
			task["description"] = description + message
		}
		err = target.doJSON(http.MethodPost, path, task, nil)
	}
	if err == nil {
		target.markDelivered(updateKey)
	}
	return err
}

func (target *vikunjaTarget) newTask(key, name, body, title string, notifyType NotifyType) (string, error) {
	project, err := target.projectID(name)
	if err != nil {
		return "", err
	}
	var labels, users []json.Number
	if len(target.labelNames) > 0 && !target.isDelivered("labels/"+key) {
		labels, err = target.labelIDs()
		if err != nil {
			return "", err
		}
	}
	if len(target.assigneeNames) > 0 && !target.isDelivered("assignees/"+key) {
		users, err = target.assigneeIDs(project)
		if err != nil {
			return "", err
		}
	}
	id := target.recall(key)
	if id == "" {
		id, err = target.createTask(project, body, title, notifyType)
		if err != nil {
			_ = target.store.Clear(target.cacheKey("project", name))
			return "", err
		}
		target.remember(key, id)
	}
	for _, bulk := range []struct {
		kind      string
		ids       []json.Number
		names     []string
		cacheKind string
	}{
		{"labels", labels, target.labelNames, "label"},
		{"assignees", users, target.assigneeNames, "user"},
	} {
		if len(bulk.ids) == 0 {
			continue
		}
		ids := make([]map[string]json.Number, 0, len(bulk.ids))
		for _, value := range bulk.ids {
			ids = append(ids, map[string]json.Number{"id": value})
		}
		err := target.doJSON(http.MethodPost, "tasks/"+id+"/"+bulk.kind+"/bulk", map[string]any{bulk.kind: ids}, nil)
		if err != nil {
			for _, name := range bulk.names {
				_ = target.store.Clear(target.cacheKey(bulk.cacheKind, name))
			}
			if bulk.kind == "assignees" {
				_ = target.store.Clear(target.cacheKey("users", project))
			}
			return "", err
		}
		target.markDelivered(bulk.kind + "/" + key)
	}
	return id, nil
}

func (target *vikunjaTarget) createTask(project, body, title string, notifyType NotifyType) (string, error) {
	if title == "" {
		lines := taskadeLines(htmlToText(body))
		if len(lines) > 0 {
			title = lines[0]
		} else {
			title = appriseAppDesc
		}
	}
	priority := target.priority
	if priority == 0 {
		priority = 1
		switch notifyType {
		case NotifyWarning:
			priority = 3
		case NotifyFailure:
			priority = 4
		}
	}
	payload := map[string]any{"title": runePrefix(title, 250), "description": body, "priority": priority}
	if target.color {
		payload["hex_color"] = strings.TrimPrefix(appriseColor(notifyType), "#")
	}
	now := fixedTime()
	if target.due != 0 {
		payload["due_date"] = now.Add(target.due).Format(time.RFC3339)
	}
	if len(target.reminders) > 0 {
		reminders := make([]map[string]string, 0, len(target.reminders))
		for _, delay := range target.reminders {
			reminders = append(reminders, map[string]string{"reminder": now.Add(delay).Format(time.RFC3339)})
		}
		payload["reminders"] = reminders
	}
	var task struct {
		ID json.Number `json:"id"`
	}
	if err := target.doJSON(http.MethodPut, "projects/"+project+"/tasks", payload, &task); err != nil {
		return "", err
	}
	if !vikunjaIDPattern.MatchString(task.ID.String()) {
		return "", fmt.Errorf("new task ID missing from Vikunja response")
	}
	return task.ID.String(), nil
}

func (target *vikunjaTarget) projectID(name string) (string, error) {
	if vikunjaIDPattern.MatchString(name) {
		return name, nil
	}
	id, err := target.findID("project", name, "projects", "title", "identifier")
	if err != nil {
		return "", err
	}
	if id == "" {
		return "", fmt.Errorf("project was not found in Vikunja")
	}
	return id.String(), nil
}

type vikunjaEntry struct {
	ID         json.Number `json:"id"`
	Title      string      `json:"title"`
	Identifier string      `json:"identifier"`
	Username   string      `json:"username"`
	Name       string      `json:"name"`
	Email      string      `json:"email"`
}

func (target *vikunjaTarget) cacheKey(kind, name string) string {
	return fmt.Sprintf("%s%s/%x", target.cacheNamespace, kind, sha256.Sum256([]byte(strings.ToLower(name))))
}

func vikunjaMatch(entries []vikunjaEntry, name string, fields ...string) json.Number {
	for _, field := range fields {
		for _, entry := range entries {
			values := map[string]string{"name": entry.Name, "title": entry.Title, "username": entry.Username, "identifier": entry.Identifier, "email": entry.Email}
			if strings.EqualFold(values[field], name) && vikunjaIDPattern.MatchString(entry.ID.String()) {
				return entry.ID
			}
		}
	}
	return ""
}

func (target *vikunjaTarget) findID(kind, name, path string, fields ...string) (json.Number, error) {
	key := target.cacheKey(kind, name)
	var id json.Number
	if storeGetJSON(target.store, key, &id) && vikunjaIDPattern.MatchString(id.String()) {
		return id, nil
	}
	entries, err := target.list(kind, path, name)
	if err != nil {
		return "", err
	}
	id = vikunjaMatch(entries, name, fields...)
	if id != "" {
		_ = target.store.Set(key, id, vikunjaCacheLifetime)
	}
	return id, nil
}

func (target *vikunjaTarget) list(kind, path, name string) ([]vikunjaEntry, error) {
	deniedKey := target.cacheKey(kind, "permission-denied")
	var denied bool
	if storeGetJSON(target.store, deniedKey, &denied) && denied {
		return nil, &HTTPStatusError{StatusCode: http.StatusUnauthorized}
	}
	if name != "" {
		query := url.Values{"s": {name}}
		path += "?" + query.Encode()
	}
	var entries []vikunjaEntry
	err := target.doJSON(http.MethodGet, path, nil, &entries)
	var status *HTTPStatusError
	if errors.As(err, &status) && status.StatusCode == http.StatusUnauthorized {
		_ = target.store.Set(deniedKey, true, vikunjaCacheLifetime)
	}
	return entries, err
}

func (target *vikunjaTarget) labelIDs() ([]json.Number, error) {
	var ids []json.Number
	for _, name := range target.labelNames {
		id, err := target.findID("label", name, "labels", "title")
		if err != nil {
			continue
		}
		if id == "" {
			var label struct {
				ID json.Number `json:"id"`
			}
			if err := target.doJSON(http.MethodPut, "labels", map[string]string{"title": name}, &label); err != nil {
				return nil, err
			}
			id = label.ID
			if !vikunjaIDPattern.MatchString(id.String()) {
				return nil, fmt.Errorf("new label ID missing from Vikunja response")
			}
			_ = target.store.Set(target.cacheKey("label", name), id, vikunjaCacheLifetime)
		}
		ids = append(ids, id)
	}
	return ids, nil
}

func (target *vikunjaTarget) assigneeIDs(project string) ([]json.Number, error) {
	path := "projects/" + project + "/projectusers"
	key := target.cacheKey("users", project)
	var entries []vikunjaEntry
	var lookupErr error
	if !storeGetJSON(target.store, key, &entries) {
		entries, lookupErr = target.list("user", path, "")
		if lookupErr == nil {
			_ = target.store.Set(key, entries, vikunjaCacheLifetime)
		}
	}
	var ids []json.Number
	for _, name := range target.assigneeNames {
		var id json.Number
		err := lookupErr
		if strings.Contains(name, "@") {
			id, err = target.findID("user", name, path, "email")
		} else {
			id = vikunjaMatch(entries, name, "username", "name")
		}
		if id == "" && vikunjaIDPattern.MatchString(name) {
			id = json.Number(name)
		}
		if id != "" {
			ids = append(ids, id)
		} else if err == nil {
			_ = target.store.Clear(key)
			return nil, fmt.Errorf("assignee was not found in Vikunja")
		}
	}
	return ids, nil
}

func (target *vikunjaTarget) attach(key, id string, attachments []Attachment) error {
	for index, attachment := range attachments {
		fileKey := "attachment/" + key + "/" + strconv.Itoa(index)
		if target.isDelivered(fileKey) {
			continue
		}
		if attachment.Name == "" {
			attachment.Name = fmt.Sprintf("file%03d.dat", index+1)
		}
		body, contentType, err := singleFileAttachmentBody(formFields{}, "files", attachment, true)
		if err != nil {
			return err
		}
		headers := target.headers()
		headers["Content-Type"] = contentType
		err = sendPushRequest(RequestSpec{Method: http.MethodPut, URL: target.endpoint + "tasks/" + id + "/attachments", Headers: headers, Body: body}, func(response *http.Response) error {
			if err := requirePushStatus(response, http.StatusOK, http.StatusCreated); err != nil {
				return err
			}
			var result struct {
				Errors []json.RawMessage `json:"errors"`
			}
			if json.NewDecoder(response.Body).Decode(&result) == nil && len(result.Errors) > 0 {
				return fmt.Errorf("attachment refused by Vikunja")
			}
			return nil
		})
		if err != nil {
			return err
		}
		target.markDelivered(fileKey)
	}
	return nil
}

func (target *vikunjaTarget) headers() map[string]string {
	headers := newPushHeaders()
	headers["Authorization"] = "Bearer " + target.token
	return headers
}

func (target *vikunjaTarget) doJSON(method, path string, payload, responseData any) error {
	var body []byte
	if payload != nil {
		var err error
		body, err = json.Marshal(payload)
		if err != nil {
			return err
		}
	}
	return sendPushRequest(RequestSpec{Method: method, URL: target.endpoint + path, Headers: target.headers(), Body: string(body)}, func(response *http.Response) error {
		if err := requirePushStatus(response, http.StatusOK, http.StatusCreated); err != nil {
			return err
		}
		if responseData != nil {
			decoder := json.NewDecoder(response.Body)
			decoder.UseNumber()
			return decoder.Decode(responseData)
		}
		return nil
	})
}
