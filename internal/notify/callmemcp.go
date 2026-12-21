package notify

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
)

var callMeMCPNumber = regexp.MustCompile(`^[1-9][0-9]{9}$`)
var callMeMCPSeparators = regexp.MustCompile(`[\s().-]+`)

type CallMeMCPTarget struct {
	number string
}

func NewCallMeMCPTarget(parsed *ParsedURL) (*CallMeMCPTarget, error) {
	number := callMeMCPSeparators.ReplaceAllString(cmp.Or(parsed.Query["to"], parsed.Host), "")
	if !callMeMCPNumber.MatchString(number) {
		return nil, fmt.Errorf("invalid CallMeMCP number: expected ten digits")
	}
	return &CallMeMCPTarget{number: number}, nil
}

func (target *CallMeMCPTarget) Send(body, title string, _ NotifyType) error {
	body = mergeTitleBody(title, body)
	payload, err := json.Marshal(map[string]string{"to": target.number, "body": body, "from": "Apprise"})
	if err != nil {
		return err
	}
	spec := RequestSpec{
		Method: http.MethodPost,
		URL:    "https://callmemcp.com/text",
		Headers: map[string]string{
			"User-Agent": "Apprise", "Accept": "application/json", "Content-Type": "application/json",
		},
		Body: string(payload),
	}
	request, err := spec.HTTPRequest()
	if err != nil {
		return err
	}
	response, err := httpClient().Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return &HTTPStatusError{StatusCode: response.StatusCode}
	}

	var result struct {
		Delivered bool `json:"delivered"`
	}
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		return fmt.Errorf("invalid CallMeMCP response: %w", err)
	}
	if !result.Delivered {
		return fmt.Errorf("message was stored by CallMeMCP but delivery was unconfirmed")
	}
	return nil
}
