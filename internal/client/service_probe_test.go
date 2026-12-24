package client

import (
	"context"
	"net"
	"testing"
)

func TestServiceProbeReachableRefusedAndCache(t *testing.T) {
	d, _ := newTestDaemon(t)
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	openPort := ln.Addr().(*net.TCPAddr).Port

	closedLn, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closedPort := closedLn.Addr().(*net.TCPAddr).Port
	_ = closedLn.Close()

	results := d.ProbeServices(context.Background(), []ServiceProbeTarget{
		{IP: "127.0.0.1", Port: openPort},
		{IP: "127.0.0.1", Port: closedPort},
		{IP: "not-an-ip", Port: 80},
		{IP: "127.0.0.1", Port: 0},
	})
	if len(results) != 4 {
		t.Fatalf("results len = %d", len(results))
	}
	if !results[0].OK || results[0].Code != "" {
		t.Fatalf("open port result = %+v", results[0])
	}
	if results[1].OK || results[1].Code == "" || results[1].Error == "" {
		t.Fatalf("closed port result = %+v", results[1])
	}
	if results[2].Code != "invalid" || results[3].Code != "invalid" {
		t.Fatalf("invalid results = %+v %+v", results[2], results[3])
	}

	// The short cache should preserve the successful result even after the
	// listener closes.
	_ = ln.Close()
	cached := d.ProbeServices(context.Background(), []ServiceProbeTarget{{IP: "127.0.0.1", Port: openPort}})
	if len(cached) != 1 || !cached[0].OK {
		t.Fatalf("cached probe = %+v", cached)
	}
}
