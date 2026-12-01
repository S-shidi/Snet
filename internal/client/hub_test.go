package client

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/S-shidi/snet/shared/protocol"
)

func TestSetOfficialHubEnableAndDisable(t *testing.T) {
	const nid = "NETWORK1"
	var enabled, disabled int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer tok" {
			t.Errorf("Authorization = %q", got)
		}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/networks/"+nid+"/hub":
			enabled++
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/networks/"+nid:
			_ = json.NewEncoder(w).Encode(protocol.NetworkInfoResp{
				Network: protocol.Network{ID: nid, HubNodeID: "HUB", UseHubNode: true},
				Nodes:   []protocol.Node{{ID: "HUB", NetworkID: nid, IP: "10.88.0.2", IsHub: true}},
			})
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/networks/"+nid+"/members/HUB":
			disabled++
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	d, _ := newTestDaemon(t)
	if d.cfg.Networks == nil {
		d.cfg.Networks = map[string]*NetworkCfg{}
	}
	d.cfg.Networks[nid] = &NetworkCfg{Token: "tok", SnetServURL: srv.URL}

	if err := d.SetOfficialHub(nid, true); err != nil {
		t.Fatalf("enable: %v", err)
	}
	if enabled != 1 {
		t.Fatalf("enable requests = %d, want 1", enabled)
	}
	if err := d.SetOfficialHub(nid, false); err != nil {
		t.Fatalf("disable: %v", err)
	}
	if disabled != 1 {
		t.Fatalf("disable requests = %d, want 1", disabled)
	}
}
