package client

import (
	"strings"
	"testing"

	"github.com/S-shidi/snet/shared/constants"
)

func TestSetDefaultServerURLNormalizesAndPersists(t *testing.T) {
	d, cfgPath := newTestDaemon(t)

	if got := d.DefaultServerURL(); got != constants.DefaultServer {
		t.Fatalf("initial DefaultServerURL = %q, want %q", got, constants.DefaultServer)
	}
	if err := d.SetDefaultServerURL("cell.example.com:8090/"); err != nil {
		t.Fatalf("SetDefaultServerURL: %v", err)
	}
	if got, want := d.DefaultServerURL(), "https://cell.example.com:8090"; got != want {
		t.Fatalf("DefaultServerURL = %q, want %q", got, want)
	}

	cfg, err := LoadConfigAt(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := cfg.DefaultServerURL, "https://cell.example.com:8090"; got != want {
		t.Fatalf("persisted DefaultServerURL = %q, want %q", got, want)
	}

	if err := d.SetDefaultServerURL("ftp://cell.example.com"); err == nil {
		t.Fatal("SetDefaultServerURL accepted a non-http(s) scheme")
	}
	if err := d.SetDefaultServerURL(""); err != nil {
		t.Fatalf("clear DefaultServerURL: %v", err)
	}
	if got := d.DefaultServerURL(); got != "" {
		t.Fatalf("cleared DefaultServerURL = %q, want empty", got)
	}
	cfg, err = LoadConfigAt(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DefaultServerURL != "" {
		t.Fatalf("cleared DefaultServerURL was re-added on load: %q", cfg.DefaultServerURL)
	}
}

func TestCreateWithoutDefaultServerIsRejected(t *testing.T) {
	d, _ := newTestDaemon(t)
	if err := d.SetDefaultServerURL(""); err != nil {
		t.Fatal(err)
	}
	_, err := d.Create("", 51820, "test", "10.88.0.0/24", false)
	if err == nil || !strings.Contains(err.Error(), "未配置默认协调服务器") {
		t.Fatalf("Create without a server error = %v, want missing default server", err)
	}
}
