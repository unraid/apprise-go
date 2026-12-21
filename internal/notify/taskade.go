package notify

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

var taskadeTokenPattern = regexp.MustCompile(`(?i)^[a-z0-9_.-]+$`)
var taskadeProjectPattern = regexp.MustCompile(`(?i)^[a-z0-9_-]+$`)

type taskadeTarget struct {
	deliveryTracker
	parsed   *ParsedURL
	token    string
	projects []string
}

func NewTaskadeTarget(parsed *ParsedURL) (Sender, error) {
	token := parsed.Host
	targets := splitPath(parsed.Path)
	if queryToken := parsed.Query["token"]; queryToken != "" {
		token = queryToken
		targets = append(targets, parsed.Host)
	}
	if len(token) < 8 || len(token) > 1024 || !taskadeTokenPattern.MatchString(token) {
		return nil, fmt.Errorf("invalid Taskade access token")
	}
	var projects []string
	for _, id := range sortedUniqueTargets(append(targets, parseDelimitedList(parsed.Query["to"])...)) {
		if taskadeProjectPattern.MatchString(id) {
			projects = append(projects, id)
		}
	}
	return &taskadeTarget{parsed: parsed, token: token, projects: projects}, nil
}

func (target *taskadeTarget) Send(body, title string, _ NotifyType) error {
	if len(target.projects) == 0 {
		return fmt.Errorf("no valid Taskade projects")
	}
	bodyType := "text/plain"
	if targetNotifyFormat(target.parsed) == "markdown" {
		bodyType = "text/markdown"
		if !target.parsed.dialectApplied {
			body = commonMarkHeadingsToBold(body)
		}
	}
	taskType := bodyType
	lines := taskadeLines(body)
	task := ""
	if title != "" {
		task = strings.Join(taskadeLines(title), " ")
		taskType = "text/plain"
	} else if len(lines) != 0 {
		task, lines = lines[0], lines[1:]
	} else {
		return fmt.Errorf("no Taskade task content")
	}
	note := strings.Join(lines, " ")
	const maxTaskLength = 2000
	if runes := []rune(task); len(runes) > maxTaskLength {
		task = string(runes[:maxTaskLength])
		note = strings.TrimSpace(string(runes[maxTaskLength:]) + " " + note)
	}
	headers := newPushHeaders()
	headers["Authorization"] = "Bearer " + target.token
	var outcome sendOutcome
	for _, project := range target.projects {
		if target.isDelivered(project) {
			continue
		}
		endpoint := "https://www.taskade.com/api/v1/projects/" + project + "/tasks/"
		taskID := target.recall(project)
		if taskID == "" {
			var err error
			taskID, err = createTaskadeTask(endpoint, headers, task, taskType)
			outcome.record(err)
			if err != nil {
				continue
			}
			target.remember(project, taskID)
		}
		if note != "" {
			err := sendPushJSON(http.MethodPut, endpoint+url.PathEscape(taskID)+"/note", headers, map[string]string{"type": bodyType, "value": note}, nil)
			outcome.record(err)
			if err != nil {
				continue
			}
		}
		target.markDelivered(project)
	}
	return outcome.err()
}

func createTaskadeTask(endpoint string, headers map[string]string, task, taskType string) (string, error) {
	payload := map[string]any{"tasks": []map[string]string{{"contentType": taskType, "content": task, "placement": "beforeend"}}}
	var id string
	err := postPushJSON(endpoint, headers, payload, func(response *http.Response) error {
		if err := requirePushStatus(response, http.StatusOK); err != nil {
			return err
		}
		var result struct {
			Item []struct {
				ID string `json:"id"`
			} `json:"item"`
		}
		if err := json.NewDecoder(response.Body).Decode(&result); err != nil || len(result.Item) == 0 || result.Item[0].ID == "" {
			return fmt.Errorf("missing task ID in Taskade response")
		}
		id = result.Item[0].ID
		return nil
	})
	return id, err
}

func taskadeLines(value string) []string {
	var lines []string
	for _, line := range strings.FieldsFunc(value, func(r rune) bool { return strings.ContainsRune("\r\n\v\f\x1c\x1d\x1e\u0085\u2028\u2029", r) }) {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			lines = append(lines, trimmed)
		}
	}
	return lines
}
