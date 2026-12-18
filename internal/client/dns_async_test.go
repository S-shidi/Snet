package client

import (
	"path/filepath"
	"testing"
	"time"
)

func TestSyncDNSConfigsDoesNotBlockCaller(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	finished := make(chan struct{})
	orig := applyDNSConfigsFn
	applyDNSConfigsFn = func([]dnsSetting) error {
		close(started)
		<-release
		close(finished)
		return nil
	}
	t.Cleanup(func() {
		applyDNSConfigsFn = orig
		close(release)
		select {
		case <-finished:
		case <-time.After(time.Second):
		}
	})

	dir := t.TempDir()
	cfg := &Config{
		DeviceID: "TESTDEVICE123",
		Networks: map[string]*NetworkCfg{
			"N1": {
				Name:      "dns",
				NodeID:    "NODE12345678",
				Token:     "token",
				Subnet:    "10.7.86.0/24",
				Active:    true,
				DNSDomain: "demo.snet",
				DNSIP:     "10.7.86.1",
			},
		},
	}
	d := NewDaemonAt(cfg, filepath.Join(dir, "config.json"))
	d.SetDeviceIDFile("")
	defer d.Close()

	start := time.Now()
	d.syncDNSConfigs()
	if elapsed := time.Since(start); elapsed > 300*time.Millisecond {
		t.Fatalf("syncDNSConfigs blocked for %s", elapsed)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("DNS worker did not start")
	}

	statusDone := make(chan error, 1)
	go func() {
		_, err := d.Status()
		statusDone <- err
	}()
	select {
	case err := <-statusDone:
		if err != nil {
			t.Fatalf("Status: %v", err)
		}
	case <-time.After(300 * time.Millisecond):
		t.Fatal("Status blocked while DNS config was being applied")
	}
}
