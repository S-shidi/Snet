package client

import "testing"

func TestCoordinationIngressDomainMatches(t *testing.T) {
	server := "https://snet.uizhi.eu.org:8090"
	for _, d := range []string{"uizhi.eu.org", "camera.uizhi.eu.org", "snet.uizhi.eu.org"} {
		if !ingressDomainHitsCoordination(server, d) {
			t.Fatalf("%s should be blocked", d)
		}
	}
	if ingressDomainHitsCoordination(server, "camera.example.com") {
		t.Fatal("unrelated domain should be allowed")
	}
}
