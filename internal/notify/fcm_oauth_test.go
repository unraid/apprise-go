package notify

import (
	"encoding/json"
	"maps"
	"testing"
)

func TestFCMOAuthPushHeadersByPriority(t *testing.T) {
	cases := []struct {
		name    string
		android string
		apns    map[string]string
		webPush string
	}{
		{name: "unset"},
		{name: "min", android: "NORMAL", apns: map[string]string{"apns-priority": "5"}, webPush: "very-low"},
		{name: "low", android: "NORMAL", apns: map[string]string{"apns-priority": "5"}, webPush: "low"},
		{name: "normal", android: "NORMAL", apns: map[string]string{"apns-priority": "5"}, webPush: "normal"},
		{name: "high", android: "HIGH", apns: map[string]string{"apns-priority": "10", "apns-push-type": "alert"}, webPush: "high"},
		{name: "max", android: "HIGH", apns: map[string]string{"apns-priority": "10", "apns-push-type": "alert"}, webPush: "high"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			const color = "#0033cc"
			target := FCMTarget{project: "test", hasColor: true, color: color}
			if tc.name != "unset" {
				target.priority = tc.name
			}

			spec, err := target.buildOAuthSpec("body", "title", NotifyInfo, "device", "access")
			if err != nil {
				t.Fatal(err)
			}
			var payload struct {
				Message struct {
					Android struct {
						Priority     string
						Notification map[string]string
					}
					APNS    struct{ Headers map[string]string }
					WebPush struct{ Headers map[string]string }
				}
			}
			if err := json.Unmarshal([]byte(spec.Body), &payload); err != nil {
				t.Fatal(err)
			}
			message := payload.Message
			if !maps.Equal(message.APNS.Headers, tc.apns) {
				t.Errorf("APNS headers = %v, want %v", message.APNS.Headers, tc.apns)
			}
			if message.Android.Priority != tc.android {
				t.Errorf("Android priority = %q, want %q", message.Android.Priority, tc.android)
			}
			if message.Android.Notification["color"] != color {
				t.Errorf("Android notification color = %q, want %q", message.Android.Notification["color"], color)
			}
			if urgency := message.WebPush.Headers["Urgency"]; urgency != tc.webPush {
				t.Errorf("WebPush urgency = %q, want %q", urgency, tc.webPush)
			}
		})
	}
}
