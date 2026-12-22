package client

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

func TestLeaveScreenShareUsesLocalNodeWhenTargetEmpty(t *testing.T) {
	const nid = "NETWORK1"
	var mu sync.Mutex
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete {
			http.Error(w, "method", http.StatusMethodNotAllowed)
			return
		}
		if got := r.Header.Get("Authorization"); got != "Bearer tok" {
			http.Error(w, "auth", http.StatusUnauthorized)
			return
		}
		mu.Lock()
		paths = append(paths, r.URL.Path)
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	d, _ := newTestDaemon(t)
	if d.cfg.Networks == nil {
		d.cfg.Networks = map[string]*NetworkCfg{}
	}
	d.cfg.Networks[nid] = &NetworkCfg{NodeID: "SELFNODE", Token: "tok", SnetServURL: srv.URL}

	if err := d.LeaveScreenShare(nid, ""); err != nil {
		t.Fatalf("leave self: %v", err)
	}
	if err := d.LeaveScreenShare(nid, "OTHERVIEWER"); err != nil {
		t.Fatalf("leave explicit target: %v", err)
	}
	mu.Lock()
	got := append([]string(nil), paths...)
	mu.Unlock()
	want := []string{
		"/api/v1/networks/" + nid + "/screen-share/viewers/SELFNODE",
		"/api/v1/networks/" + nid + "/screen-share/viewers/OTHERVIEWER",
	}
	if len(got) != len(want) {
		t.Fatalf("requests = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("request %d = %q, want %q", i, got[i], want[i])
		}
	}
}
