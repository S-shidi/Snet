package client

import "testing"

func TestCoordinationIngressDomainMatches(t *testing.T) {
	server := "https://server.snet.ink:8090"
	for _, d := range []string{"snet.ink", "camera.snet.ink", "server.snet.ink"} {
		if !ingressDomainHitsCoordination(server, d) {
			t.Fatalf("%s should be blocked", d)
		}
	}
	if ingressDomainHitsCoordination(server, "camera.example.com") {
		t.Fatal("unrelated domain should be allowed")
	}
}
