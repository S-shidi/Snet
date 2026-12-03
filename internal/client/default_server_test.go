package client

import (
	"strings"
	"testing"
)

func TestSetDefaultServerURLNormalizesAndPersists(t *testing.T) {
	d, cfgPath := newTestDaemon(t)

	if got := d.DefaultServerURL(); got != "" {
		t.Fatalf("initial DefaultServerURL = %q, want empty", got)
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
}

func TestCreateWithoutDefaultServerIsRejected(t *testing.T) {
	d, _ := newTestDaemon(t)
	_, err := d.Create("", 51820, "test", "10.88.0.0/24", false)
	if err == nil || !strings.Contains(err.Error(), "未配置默认协调服务器") {
		t.Fatalf("Create without a server error = %v, want missing default server", err)
	}
}

func TestCreateRejectsSecondOwnedDefaultNetwork(t *testing.T) {
	d, _ := newTestDaemon(t)
	d.cfg.Networks = map[string]*NetworkCfg{
		"NET1": {Owner: true, SnetServURL: "https://other.example.com:8090"},
	}
	_, err := d.Create("https://cell.example.com:8090", 51820, "second", "10.88.0.0/24", false)
	if err == nil || !strings.Contains(err.Error(), "仅允许创建一个默认网络") {
		t.Fatalf("second Create error = %v, want default-network limit", err)
	}
}
