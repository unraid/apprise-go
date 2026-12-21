package notify

import (
	"context"
	"net/netip"
	"testing"
	"time"
)

func TestNostrDiscoveredEndpointsRequirePublicAddresses(t *testing.T) {
	for _, value := range []string{
		"10.0.0.1", "127.0.0.1", "169.254.169.254", "100.64.0.1",
		"192.0.2.50", "224.0.0.1", "::1", "::ffff:127.0.0.1",
		"fc00::1", "fe80::1", "64:ff9b::7f00:1", "2001:db8::1",
	} {
		if nostrPublicAddress(netip.MustParseAddr(value)) {
			t.Errorf("discovered relay could reach non-public address %s", value)
		}
	}
	for _, value := range []string{"1.1.1.1", "2606:4700:4700::1111"} {
		if !nostrPublicAddress(netip.MustParseAddr(value)) {
			t.Errorf("public address rejected: %s", value)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	conn, err := nostrPublicDial(ctx, "tcp", "127.0.0.1:1", time.Second)
	if conn != nil {
		_ = conn.Close()
	}
	if err == nil || err.Error() != "discovered Nostr endpoint resolved to a non-public address" {
		t.Fatalf("public-only dial did not reject loopback before connecting: %v", err)
	}
}
