package main

import "testing"

func TestParseTrayRoutesSupportsCIDRAndDomain(t *testing.T) {
	enabled := false
	got := parseTrayRoutes([]trayRouteWire{
		{CIDR: "192.168.50.0/24", Status: "active"},
		{Domain: "Example.COM", Status: "pending", Enabled: &enabled},
		{Domain: "example.com", Status: "active"},
		{},
	})
	if len(got) != 2 {
		t.Fatalf("routes = %+v", got)
	}
	byKey := map[string]trayRoute{}
	for _, r := range got {
		byKey[r.Key] = r
	}
	if r, ok := byKey["192.168.50.0/24"]; !ok || r.Label != "192.168.50.0/24" || !r.Enabled || !r.Active {
		t.Fatalf("cidr route = %+v", r)
	}
	if r, ok := byKey["domain:example.com"]; !ok || r.Label != "example.com" || r.Enabled || r.Active {
		t.Fatalf("domain route = %+v", r)
	}
}

func TestTrayShortIDIs16Chars(t *testing.T) {
	id := "769a1a1ac0266aaf3f38ca3f07e916b0"
	if got := trayShortID(id); got != id[:16] || len(got) != 16 {
		t.Fatalf("trayShortID = %q", got)
	}
}
