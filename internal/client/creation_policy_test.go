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

	_, err := newAPIClient(srv.URL, context.Background()).CreateNetwork("", "dev-1", "net", "", false, "", nil, "", false, "SNET-TEST-26", "", false)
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

func TestSavedCreateCodeConfigRoundTrip(t *testing.T) {
	cfg := &Config{}
	if _, ok := cfg.SavedCreateCode("https://cell.example:8090/"); ok {
		t.Fatal("unexpected saved code")
	}
	if !cfg.SetSavedCreateCode("https://cell.example:8090/", "SNET-TEST-26", 123) {
		t.Fatal("SetSavedCreateCode reported no change")
	}
	saved, ok := cfg.SavedCreateCode("https://cell.example:8090")
	if !ok || saved.Code != "SNET-TEST-26" || saved.UpdatedAt != 123 {
		t.Fatalf("saved = %+v ok=%v", saved, ok)
	}
	if !cfg.ClearSavedCreateCode("https://cell.example:8090/") {
		t.Fatal("ClearSavedCreateCode reported no change")
	}
	if _, ok := cfg.SavedCreateCode("https://cell.example:8090"); ok {
		t.Fatal("saved code not cleared")
	}
}

func TestCreatePolicyReportsSavedCodeForMatchingVersion(t *testing.T) {
	updatedAt := int64(123)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/network-creation-policy" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(protocol.NetworkCreationPolicy{
			Mode: protocol.NetworkCreationCode, CodeRequired: true, UpdatedAt: updatedAt,
		})
	}))
	defer srv.Close()

	d, _ := newTestDaemon(t)
	d.cfg.SetSavedCreateCode(srv.URL, "SNET-TEST-26", updatedAt)
	res, err := d.CreatePolicy(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	if !res.SavedCode {
		t.Fatalf("matching saved code not reported: %+v", res)
	}
	updatedAt = 124
	res, err = d.CreatePolicy(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	if res.SavedCode {
		t.Fatalf("rotated policy should invalidate saved code: %+v", res)
	}
}

func TestVerifyCreateCodeRemembersCode(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/network-creation-policy/verify":
			w.WriteHeader(http.StatusNoContent)
		case "/api/v1/network-creation-policy":
			_ = json.NewEncoder(w).Encode(protocol.NetworkCreationPolicy{
				Mode: protocol.NetworkCreationCode, CodeRequired: true, UpdatedAt: 456,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	d, _ := newTestDaemon(t)
	if err := d.VerifyCreateCode(srv.URL, "SNET-TEST-26"); err != nil {
		t.Fatal(err)
	}
	saved, ok := d.cfg.SavedCreateCode(srv.URL)
	if !ok || saved.Code != "SNET-TEST-26" || saved.UpdatedAt != 456 {
		t.Fatalf("saved = %+v ok=%v", saved, ok)
	}
}
