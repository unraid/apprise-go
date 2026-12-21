package notify

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
)

func newPushHeaders() map[string]string {
	return map[string]string{
		"Accept":       "application/json",
		"Content-Type": "application/json",
		"User-Agent":   "Apprise",
	}
}

// postPushJSON sends an endpoint-specific request and consumes the response
// within the target's shared HTTP policy.
func postPushJSON(endpoint string, headers map[string]string, payload any, handle func(*http.Response) error) error {
	return sendPushJSON(http.MethodPost, endpoint, headers, payload, handle)
}

func sendPushJSON(method, endpoint string, headers map[string]string, payload any, handle func(*http.Response) error) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	spec := RequestSpec{Method: method, URL: endpoint, Headers: headers, Body: string(data)}
	return sendPushRequest(spec, handle)
}

func sendPushRequest(spec RequestSpec, handle func(*http.Response) error) error {
	request, err := spec.HTTPRequest()
	if err != nil {
		return withoutPushURL(err)
	}
	response, err := httpClient().Do(request)
	if err != nil {
		return withoutPushURL(err)
	}
	defer response.Body.Close()
	if handle == nil {
		return requirePushStatus(response, http.StatusOK)
	}
	return handle(response)
}

// Push tokens can occupy the path or query of the request URL.
func withoutPushURL(err error) error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return urlErr.Err
	}
	return err
}

func requirePushStatus(response *http.Response, statuses ...int) error {
	for _, status := range statuses {
		if response.StatusCode == status {
			return nil
		}
	}
	return &HTTPStatusError{StatusCode: response.StatusCode}
}

func matchPushChoice(value string, choices []string) int {
	value = strings.ToLower(strings.TrimSpace(value))
	if value != "" {
		for index, choice := range choices {
			if strings.HasPrefix(strings.ToLower(choice), value) {
				return index
			}
		}
	}
	return -1
}
