package client

import "testing"

func TestSetLanguagePersists(t *testing.T) {
	d, cfgPath := newTestDaemon(t)
	if got := d.Language(); got != "" {
		t.Fatalf("initial Language = %q, want empty", got)
	}
	if err := d.SetLanguage("zh-TW"); err != nil {
		t.Fatalf("SetLanguage: %v", err)
	}
	cfg, err := LoadConfigAt(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Language != "zh-TW" {
		t.Fatalf("persisted Language = %q", cfg.Language)
	}
	if err := d.SetLanguage("fr"); err == nil {
		t.Fatal("SetLanguage accepted an unsupported language")
	}
}
