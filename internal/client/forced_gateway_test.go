package client

import "testing"

func TestForcedGatewayForPinsOnlyWhenCIDRCapturesGateway(t *testing.T) {
	orig := defaultRouteInfoFn
	t.Cleanup(func() { defaultRouteInfoFn = orig })
	defaultRouteInfoFn = func() (string, string) { return "10.7.86.1", "en0" }

	gw, dev, ok := forcedGatewayFor("10.7.86.0/24")
	if !ok || gw != "10.7.86.1" || dev != "en0" {
		t.Fatalf("gateway = %q %q %v, want 10.7.86.1 en0 true", gw, dev, ok)
	}
	if _, _, ok := forcedGatewayFor("192.168.1.0/24"); ok {
		t.Fatal("unrelated CIDR must not pin the default gateway")
	}
	if _, _, ok := forcedGatewayFor("10.7.0.0/16"); !ok {
		t.Fatal("a supernet covering the gateway must pin it")
	}

	defaultRouteInfoFn = func() (string, string) { return "", "" }
	if _, _, ok := forcedGatewayFor("10.7.86.0/24"); ok {
		t.Fatal("unknown gateway must not be pinned")
	}
}
