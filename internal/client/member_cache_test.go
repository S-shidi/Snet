package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/S-shidi/snet/shared/protocol"
)

func TestPeersContextUsesCacheWithoutUpstream(t *testing.T) {
	cfg := &Config{Networks: map[string]*NetworkCfg{
		"n1": {NodeID: "self", Token: "tok", SnetServURL: "http://127.0.0.1:1"},
	}}
	d := NewDaemonAt(cfg, "")
	want := protocol.PeersResp{Self: &protocol.Node{ID: "self", IP: "10.0.0.1"}, Peers: []protocol.Node{{ID: "p1", IP: "10.0.0.2"}}}
	d.cachePeerSnapshot("n1", "tok", want)
	got, err := d.PeersContext(context.Background(), "n1")
	if err != nil {
		t.Fatalf("PeersContext: %v", err)
	}
	if got.Self == nil || got.Self.ID != "self" || len(got.Peers) != 1 || got.Peers[0].ID != "p1" {
		t.Fatalf("cached peers = %+v", got)
	}
}

func TestInfoContextFreshFallsBackToCache(t *testing.T) {
	cfg := &Config{Networks: map[string]*NetworkCfg{
		"n1": {NodeID: "self", Token: "tok", SnetServURL: "http://127.0.0.1:1"},
	}}
	d := NewDaemonAt(cfg, "")
	want := protocol.NetworkInfoResp{Network: protocol.Network{ID: "n1", Name: "cached"}, Nodes: []protocol.Node{{ID: "self"}}}
	d.cacheInfoSnapshot("n1", "tok", want)
	got, err := d.InfoContextFresh(context.Background(), "n1", true)
	if err != nil {
		t.Fatalf("InfoContextFresh fallback: %v", err)
	}
	if got.ID != "n1" || got.Name != "cached" {
		t.Fatalf("fallback info = %+v", got)
	}
}

func TestCacheInvalidatedWhenTokenChanges(t *testing.T) {
	cfg := &Config{Networks: map[string]*NetworkCfg{"n1": {Token: "old"}}}
	d := NewDaemonAt(cfg, "")
	d.cachePeerSnapshot("n1", "old", protocol.PeersResp{Self: &protocol.Node{ID: "self"}})
	cfg.Networks["n1"].Token = "new"
	if _, _, ok := d.cachedPeerSnapshot("n1"); ok {
		t.Fatal("cache from old token must not be reused")
	}
}

func TestAPIClientRetriesIdempotentGetAfterConnectionClose(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if hits == 1 {
			if hj, ok := w.(http.Hijacker); ok {
				conn, _, err := hj.Hijack()
				if err == nil {
					_ = conn.Close()
					return
				}
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]bool{"exists": true})
	}))
	defer srv.Close()
	c := newAPIClient(srv.URL, context.Background())
	var out struct{ Exists bool }
	if err := c.do(http.MethodGet, "/exists", "", nil, &out); err != nil {
		t.Fatalf("GET retry failed: %v", err)
	}
	if !out.Exists || hits != 2 {
		t.Fatalf("exists=%v hits=%d, want retry success", out.Exists, hits)
	}
}

func TestResolveUDPHostCachedUsesPinnedHostIP(t *testing.T) {
	setServerDialIP("https://snet.uizhi.eu.org:8090", "203.0.113.10")
	defer setServerDialIP("https://snet.uizhi.eu.org:8090", "")
	addr, err := resolveUDPHostCached("snet.uizhi.eu.org:8092")
	if err != nil {
		t.Fatalf("resolveUDPHostCached: %v", err)
	}
	if addr.IP.String() != "203.0.113.10" || addr.Port != 8092 {
		t.Fatalf("resolved = %v", addr)
	}
}
