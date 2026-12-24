package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/S-shidi/snet/shared/protocol"
)

func TestSanitizeDiagnosticTextRedactsSecretsAndKeepsTail(t *testing.T) {
	raw := "Authorization: Bearer abc.def.ghi\npassword=supersecret\nsnet://invite-token\nX-File-Transfer-Token: ft-secret-0123456789\nnormal line\n"
	got := sanitizeDiagnosticText(raw)
	for _, banned := range []string{"abc.def.ghi", "supersecret", "invite-token", "ft-secret-0123456789"} {
		if strings.Contains(got, banned) {
			t.Fatalf("sanitized log still contains %q: %q", banned, got)
		}
	}
	if !strings.Contains(got, "normal line") {
		t.Fatalf("normal log line lost: %q", got)
	}
	long := strings.Repeat("x", protocol.DiagnosticLogMaxBytes+128)
	got = sanitizeDiagnosticText(long)
	if len(got) != protocol.DiagnosticLogMaxBytes {
		t.Fatalf("trimmed len = %d, want %d", len(got), protocol.DiagnosticLogMaxBytes)
	}
}

func TestUploadDiagnosticsUsesAuthenticatedNetwork(t *testing.T) {
	var gotAuth, gotPath string
	var req protocol.DiagnosticLogUploadReq
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("decode upload: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"log123","receivedAt":123}`))
	}))
	defer srv.Close()
	cfg := &Config{Networks: map[string]*NetworkCfg{
		"n1": {NodeID: "self", IP: "10.0.0.2", Token: "node-token", Active: true, SnetServURL: srv.URL},
	}}
	d := NewDaemonAt(cfg, "")
	_, _ = LogWriter().Write([]byte("recent diagnostic line\n"))
	res, err := d.UploadDiagnostics(context.Background(), "", "user clicked", "android", "Android 15", "1.6.1")
	if err != nil {
		t.Fatalf("UploadDiagnostics: %v", err)
	}
	if gotAuth != "Bearer node-token" || gotPath != "/api/v1/networks/n1/diagnostic-logs" {
		t.Fatalf("auth=%q path=%q", gotAuth, gotPath)
	}
	if res.ID != "log123" || res.NetworkID != "n1" || res.ReceivedAt != 123 {
		t.Fatalf("result = %+v", res)
	}
	if !strings.Contains(req.Text, "recent diagnostic line") || req.Platform != "android" || req.Reason != "user clicked" {
		t.Fatalf("upload req = %+v", req)
	}
}
