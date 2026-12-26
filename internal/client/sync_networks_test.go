// SPDX-License-Identifier: BSD-3-Clause
package client

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/S-shidi/snet/shared/protocol"
)

func newSyncTestDaemon(local map[string]*NetworkCfg, server, recovery string) *Daemon {
	cfg := &Config{
		DeviceID:       "synctestdevice",
		PrivateKey:     "00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff",
		Networks:       local,
		RecoveryTokens: map[string]string{server: recovery},
	}
	return NewDaemonAt(cfg, "")
}

func TestSyncNetworksRestoresNetworkFromExtraServer(t *testing.T) {
	var gotKnown string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/networks"):
			gotKnown = r.URL.Query().Get("known")
			json.NewEncoder(w).Encode(protocol.DeviceNetworksResp{Networks: []protocol.DeviceNetworkDetail{{
				Network: protocol.Network{ID: "ARF38UYW", Name: "HomeNET", Subnet: "10.1.0.0/24"},
				NodeID:  "QHP6BCKN",
				IP:      "10.1.0.1",
				Token:   "new-token",
				Owner:   true,
			}}})
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer srv.Close()

	// Another server's local network must not prevent the recovery-token
	// server from being synced and restoring HomeNET.
	local := map[string]*NetworkCfg{
		"G5MRG7MU": {
			Name:        "other",
			NodeID:      "NODE1",
			Token:       "tok1",
			Subnet:      "10.1.0.0/24",
			Active:      false,
			SnetServURL: "https://other.invalid:8090",
		},
	}
	d := newSyncTestDaemon(local, srv.URL, "recovery-token")
	defer d.Close()
	if err := d.SyncNetworks(); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(gotKnown, "ARF38UYW") {
		t.Fatalf("missing network must not be marked known: %q", gotKnown)
	}
	d.mu.Lock()
	restored := d.cfg.Networks["ARF38UYW"]
	other := d.cfg.Networks["G5MRG7MU"]
	d.mu.Unlock()
	if restored == nil || restored.Token != "new-token" || restored.Name != "HomeNET" {
		t.Fatalf("HomeNET was not restored: %+v", restored)
	}
	if other == nil {
		t.Fatal("unrelated local network was removed")
	}
}

func TestSyncNetworksKeepsNetworkWhenFetchFails(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "temporary outage", http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	local := map[string]*NetworkCfg{
		"N1": {NodeID: "NODE1", Token: "tok1", Subnet: "10.1.0.0/24", SnetServURL: srv.URL},
	}
	d := newSyncTestDaemon(local, srv.URL, "recovery-token")
	defer d.Close()
	_ = d.SyncNetworks()
	d.mu.Lock()
	still := d.cfg.Networks["N1"]
	d.mu.Unlock()
	if still == nil {
		t.Fatal("failed sync must never remove a local network")
	}
}

func TestSyncNetworksRemovesOnlyAbsentFromSuccessfulFetch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/networks") {
			json.NewEncoder(w).Encode(protocol.DeviceNetworksResp{})
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	local := map[string]*NetworkCfg{
		"N1": {NodeID: "NODE1", Token: "tok1", Subnet: "10.1.0.0/24", SnetServURL: srv.URL},
	}
	d := newSyncTestDaemon(local, srv.URL, "recovery-token")
	defer d.Close()
	if err := d.SyncNetworks(); err != nil {
		t.Fatal(err)
	}
	d.mu.Lock()
	still := d.cfg.Networks["N1"]
	d.mu.Unlock()
	if still != nil {
		t.Fatal("network absent from authoritative device sync should be removed")
	}
}

func TestSyncNetworksMigratesCanonicalServerURL(t *testing.T) {
	const newServer = "https://new-coordinator.example:8443"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/networks") {
			json.NewEncoder(w).Encode(protocol.DeviceNetworksResp{Networks: []protocol.DeviceNetworkDetail{{
				Network: protocol.Network{
					ID:          "N1",
					Name:        "local",
					Subnet:      "10.1.0.0/24",
					SnetServURL: newServer,
				},
				NodeID: "NODE1",
				IP:     "10.1.0.1",
			}}})
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	local := map[string]*NetworkCfg{
		"N1": {
			Name:        "local",
			NodeID:      "NODE1",
			Token:       "old-token",
			Subnet:      "10.1.0.0/24",
			SnetServURL: srv.URL,
			SnetServIP:  "10.0.0.9",
		},
	}
	d := newSyncTestDaemon(local, srv.URL, "recovery-token")
	defer d.Close()
	if err := d.SyncNetworks(); err != nil {
		t.Fatal(err)
	}
	d.mu.Lock()
	nc := d.cfg.Networks["N1"]
	token := d.cfg.RecoveryTokens[newServer]
	_, oldTokenExists := d.cfg.RecoveryTokens[srv.URL]
	d.mu.Unlock()
	if nc == nil {
		t.Fatal("network disappeared during server URL migration")
	}
	if nc.SnetServURL != newServer {
		t.Fatalf("SnetServURL = %q, want %q", nc.SnetServURL, newServer)
	}
	if nc.SnetServIP != "" {
		t.Fatalf("SnetServIP = %q, want cleared after server migration", nc.SnetServIP)
	}
	if token != "recovery-token" {
		t.Fatalf("RecoveryTokens[%q] = %q, want migrated token", newServer, token)
	}
	if oldTokenExists {
		t.Fatalf("old recovery token key %q was not removed", srv.URL)
	}
}

func TestSyncNetworksKnownNetworkKeepsToken(t *testing.T) {
	var gotKnown string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/networks") {
			gotKnown = r.URL.Query().Get("known")
			json.NewEncoder(w).Encode(protocol.DeviceNetworksResp{Networks: []protocol.DeviceNetworkDetail{{
				Network: protocol.Network{ID: "N1", Name: "local", Subnet: "10.1.0.0/24"},
				NodeID:  "NODE1",
				IP:      "10.1.0.1",
			}}})
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	local := map[string]*NetworkCfg{
		"N1": {Name: "local", NodeID: "NODE1", Token: "old-token", Subnet: "10.1.0.0/24", SnetServURL: srv.URL},
	}
	d := newSyncTestDaemon(local, srv.URL, "recovery-token")
	defer d.Close()
	if err := d.SyncNetworks(); err != nil {
		t.Fatal(err)
	}
	if gotKnown != "N1" {
		t.Fatalf("known query = %q, want N1", gotKnown)
	}
	d.mu.Lock()
	tok := d.cfg.Networks["N1"].Token
	d.mu.Unlock()
	if tok != "old-token" {
		t.Fatalf("token changed to %q; known network token must be preserved", tok)
	}
}
