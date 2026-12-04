package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/S-shidi/snet/shared/protocol"
)

func TestNetworkCreationPolicyAPI(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/v1/network-creation-policy" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(protocol.NetworkCreationPolicy{Mode: "code", CodeRequired: true})
	}))
	defer srv.Close()

	p, err := newAPIClient(srv.URL, context.Background()).NetworkCreationPolicy()
	if err != nil {
		t.Fatal(err)
	}
	if p.Mode != protocol.NetworkCreationCode || !p.CodeRequired {
		t.Fatalf("policy = %+v", p)
	}
}

func TestNetworkCreationPolicyFallsBackOnLegacyServer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer srv.Close()

	p, err := newAPIClient(srv.URL, context.Background()).NetworkCreationPolicy()
	if err != nil {
		t.Fatal(err)
	}
	if p.Mode != protocol.NetworkCreationOpen || p.CodeRequired {
		t.Fatalf("legacy policy = %+v", p)
	}
}

func TestCreateNetworkSendsVerificationCode(t *testing.T) {
	var got protocol.CreateNetworkReq
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/networks" {
			http.NotFound(w, r)
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("decode: %v", err)
		}
		_ = json.NewEncoder(w).Encode(protocol.CreateNetworkResp{NetworkID: "NET1"})
	}))
	defer srv.Close()

	_, err := newAPIClient(srv.URL, context.Background()).CreateNetwork("", "dev-1", "net", "", false, "", nil, "", false, "SNET-TEST-26")
	if err != nil {
		t.Fatal(err)
	}
	if got.CreateCode != "SNET-TEST-26" {
		t.Fatalf("createCode = %q", got.CreateCode)
	}
}

func TestLeaveMarksNodeOffline(t *testing.T) {
	hit := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/v1/networks/NET1/nodes/offline" && r.Header.Get("Authorization") == "Bearer tok" {
			hit <- struct{}{}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	d, _ := newTestDaemon(t)
	d.cfg.Networks = map[string]*NetworkCfg{
		"NET1": {NodeID: "self", Token: "tok", IP: "10.88.0.2", Subnet: "10.88.0.0/24", Active: true, SnetServURL: srv.URL},
	}
	if err := d.Leave("NET1"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-hit:
	case <-time.After(2 * time.Second):
		t.Fatal("offline endpoint was not called")
	}
}
