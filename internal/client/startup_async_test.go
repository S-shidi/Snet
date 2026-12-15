// SPDX-License-Identifier: BSD-3-Clause
package client

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"
)

func TestStartDoesNotWaitForSlowServer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	dir := t.TempDir()
	cfg := &Config{
		DeviceID: "TESTDEVICE123",
		Networks: map[string]*NetworkCfg{
			"N1": {
				Name:        "slow",
				NodeID:      "NODE12345678",
				Token:       "token",
				Subnet:      "10.7.86.0/24",
				Active:      false,
				SnetServURL: srv.URL,
			},
		},
	}
	d := NewDaemonAt(cfg, filepath.Join(dir, "config.json"))
	d.SetDeviceIDFile(filepath.Join(dir, "device.id"))
	defer d.Close()

	started := time.Now()
	if err := d.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if elapsed := time.Since(started); elapsed > 500*time.Millisecond {
		t.Fatalf("Start blocked for %s on coordination server", elapsed)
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
	case <-time.After(500 * time.Millisecond):
		t.Fatal("Status blocked while startup server call was in flight")
	}

	deadline := time.Now().Add(2 * time.Second)
	for {
		st, err := d.Status()
		if err != nil {
			t.Fatalf("Status: %v", err)
		}
		if starting, _ := st["starting"].(bool); !starting {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("daemon never left starting state")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
