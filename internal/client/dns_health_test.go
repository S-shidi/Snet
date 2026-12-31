package client

import (
	"errors"
	"strings"
	"testing"

	"github.com/S-shidi/snet/shared/protocol"
)

func TestHubDNSProbeStatusAndDiagnostics(t *testing.T) {
	oldProbe := hubDNSProbeAddress
	defer func() { hubDNSProbeAddress = oldProbe }()

	d, _ := newTestDaemon(t)
	if d.cfg.Networks == nil {
		d.cfg.Networks = map[string]*NetworkCfg{}
	}
	d.cfg.Networks["N1"] = &NetworkCfg{
		Name: "Office", Active: true, DNSDomain: "office.snet", DNSIP: "10.88.0.254",
	}
	hubDNSProbeAddress = func(ip, domain string) error { return errors.New("DNS 查询超时") }
	d.probeHubDNSNow("N1", "10.88.0.254", "office.snet")

	status, err := d.Status()
	if err != nil {
		t.Fatal(err)
	}
	netEntry := networkStatusEntry(t, status, "N1")
	if netEntry["dnsReachable"] != false || !strings.Contains(netEntry["dnsError"].(string), "DNS 查询超时") {
		t.Fatalf("unreachable DNS status = %#v", netEntry)
	}
	if summary := d.dnsDiagnosticSummary("N1"); !strings.Contains(summary, "hub-dns-check:") || !strings.Contains(summary, "reachable=false") {
		t.Fatalf("diagnostic summary = %q", summary)
	}

	hubDNSProbeAddress = func(ip, domain string) error { return nil }
	d.probeHubDNSNow("N1", "10.88.0.254", "office.snet")
	status, err = d.Status()
	if err != nil {
		t.Fatal(err)
	}
	netEntry = networkStatusEntry(t, status, "N1")
	if netEntry["dnsReachable"] != true || netEntry["dnsError"] != nil {
		t.Fatalf("recovered DNS status = %#v", netEntry)
	}
}

func TestHubDNSServerErrorWithoutResolverAddress(t *testing.T) {
	d, _ := newTestDaemon(t)
	if d.cfg.Networks == nil {
		d.cfg.Networks = map[string]*NetworkCfg{}
	}
	d.cfg.Networks["N1"] = &NetworkCfg{
		Name: "Office", Active: true, DNSDomain: "office.snet",
	}
	d.peerSnapshots = map[string]peerSnapshot{
		"N1": {resp: protocol.PeersResp{DNSError: "listen udp 0.0.0.0:53: address already in use"}},
	}
	status, err := d.Status()
	if err != nil {
		t.Fatal(err)
	}
	entry := networkStatusEntry(t, status, "N1")
	if entry["dnsReachable"] != false || entry["dnsError"] != "listen udp 0.0.0.0:53: address already in use" {
		t.Fatalf("server DNS error status = %#v", entry)
	}
	if summary := d.dnsDiagnosticSummary("N1"); !strings.Contains(summary, "address already in use") {
		t.Fatalf("diagnostic summary = %q", summary)
	}
}

func networkStatusEntry(t *testing.T, status map[string]any, nid string) map[string]any {
	t.Helper()
	nets, _ := status["networks"].([]map[string]any)
	for _, n := range nets {
		if n["networkId"] == nid {
			return n
		}
	}
	t.Fatalf("network %s missing from status: %#v", nid, status["networks"])
	return nil
}
