package client

import "testing"

func TestServerDialOverride(t *testing.T) {
	setServerDialIP("https://hub.example:8090", "203.0.113.9")
	defer setServerDialIP("https://hub.example:8090", "")
	if got := dialIPForHost("hub.example"); got != "203.0.113.9" {
		t.Fatalf("dial ip = %q, want 203.0.113.9", got)
	}
	// Literal IPs are dialed directly by the transport; override is keyed by
	// hostname, so an IP host yields nothing here (never consulted).
	setServerDialIP("https://198.51.100.7:8090", "10.0.0.1")
	if got := urlHost("https://198.51.100.7:8090"); got != "198.51.100.7" {
		t.Fatalf("urlHost = %q", got)
	}
}