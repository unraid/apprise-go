package notify

import "testing"

func TestWirePusherEncryptionCompatibility(t *testing.T) {
	// Expected values captured from Apprise 2.4.0's WirePusher plugin.
	iv := []byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15}
	for input, expected := range map[string]string{
		"hello":    "F-.cskctwcrwcaMz-KKgfw__",
		"résumé 🔔": "ntpAA402QzQQ8i.5VSXQmw__",
	} {
		if actual := encryptWirePusher(input, "demo-password", iv); actual != expected {
			t.Errorf("WirePusher encrypted form field for %q = %q, want %q", input, actual, expected)
		}
	}
}
