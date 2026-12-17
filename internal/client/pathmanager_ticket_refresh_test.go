package client

import (
	"context"
	"net"
	"testing"
	"time"
)

func TestNextTicketRefreshBoundedAgainstClockSkew(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		name string
		exp  int64
	}{
		{name: "far future (clock behind)", exp: now.Add(10 * time.Hour).Unix()},
		{name: "already expired (clock ahead)", exp: now.Add(-time.Hour).Unix()},
		{name: "normal one hour ticket", exp: now.Add(time.Hour).Unix()},
		{name: "zero expiry", exp: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := time.Until(nextTicketRefresh(tc.exp))
			if got > relayTicketRefreshInterval+time.Minute {
				t.Fatalf("refresh delay = %s, want <= %s", got, relayTicketRefreshInterval)
			}
			if got < 2*time.Minute {
				t.Fatalf("refresh delay = %s, want >= 2m retry floor", got)
			}
		})
	}
}

func TestPathManagerRequestsTicketRefreshOnHelloTimeout(t *testing.T) {
	pm := NewPathManager(context.Background(), "net-1", &NetworkCfg{NodeID: "node-a", Token: "tok-a", Port: 45000}, "127.0.0.1:9")
	defer pm.Close()
	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	link := &relayLink{
		endpoint: "relay.example:8092",
		conn:     conn,
		attempt:  now.Add(-11 * time.Second),
		nextDial: now.Add(time.Minute),
	}
	pm.mu.Lock()
	pm.relayLinks = []*relayLink{link}
	pm.sessionID = [16]byte{1}
	pm.ticket.Endpoint = "relay.example:8092"
	pm.nextFetch = now.Add(relayTicketRefreshInterval)
	pm.mu.Unlock()

	pm.maintainRelays(now)

	pm.mu.RLock()
	next := pm.nextFetch
	lastRequest := pm.lastTicketRequest
	linkOn := pm.relayLinks[0].conn != nil
	pm.mu.RUnlock()
	if linkOn || !next.IsZero() || lastRequest.IsZero() {
		t.Fatalf("hello timeout did not request ticket refresh: linkOn=%v next=%v lastRequest=%v", linkOn, next, lastRequest)
	}
	if now.Sub(lastRequest) > 2*time.Second {
		t.Fatalf("lastTicketRequest = %v, want about now", lastRequest)
	}
}
