package notify

import (
	"encoding/json"
	"fmt"
	"net/http"
)

func sendSMSRequest(spec RequestSpec, exactSuccess int) (map[string]any, error) {
	request, err := spec.HTTPRequest()
	if err != nil {
		return nil, err
	}
	response, err := httpClient().Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if (exactSuccess != 0 && response.StatusCode != exactSuccess) ||
		response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return nil, &HTTPStatusError{StatusCode: response.StatusCode}
	}
	var data map[string]any
	if json.NewDecoder(response.Body).Decode(&data) != nil {
		return nil, nil // These APIs also acknowledge delivery with a non-JSON response.
	}
	return data, nil
}

func sendSMSRecipients(tracker *deliveryTracker, recipients []string, service string, send func(string) error) error {
	if len(recipients) == 0 {
		return fmt.Errorf("no %s recipients", service)
	}
	var outcome sendOutcome
	for _, recipient := range recipients {
		if tracker.isDelivered(recipient) {
			continue
		}
		err := send(recipient)
		outcome.record(err)
		if err == nil {
			tracker.markDelivered(recipient)
		}
	}
	return outcome.err()
}
