package client

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"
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

func TestServiceProbeForceAndCancel(t *testing.T) {
	d, _ := newTestDaemon(t)
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	target := ServiceProbeTarget{IP: "127.0.0.1", Port: port}
	if res := d.ProbeServices(context.Background(), []ServiceProbeTarget{target}); len(res) != 1 || !res[0].OK {
		t.Fatalf("initial probe = %+v", res)
	}
	_ = ln.Close()
	// Cached result is reused for normal requests.
	if res := d.ProbeServices(context.Background(), []ServiceProbeTarget{target}); len(res) != 1 || !res[0].OK {
		t.Fatalf("cached probe = %+v", res)
	}
	// Explicit refresh bypasses the daemon cache.
	if res := d.ProbeServices(context.Background(), []ServiceProbeTarget{target}, true); len(res) != 1 || res[0].OK {
		t.Fatalf("forced probe = %+v", res)
	}

	ln2, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln2.Close()
	port2 := ln2.Addr().(*net.TCPAddr).Port
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_ = d.ProbeServices(ctx, []ServiceProbeTarget{{IP: "127.0.0.1", Port: port2}}, true)
	// A canceled probe must not poison the cache for the next request.
	res := d.ProbeServices(context.Background(), []ServiceProbeTarget{{IP: "127.0.0.1", Port: port2}}, true)
	if len(res) != 1 || !res[0].OK {
		t.Fatalf("probe after cancel = %+v", res)
	}
	time.Sleep(10 * time.Millisecond)
}

func TestFileTransferSendFailureReason(t *testing.T) {
	if got := fileTransferSendFailureReason("发送文件失败", context.DeadlineExceeded); !strings.Contains(got, "超时") {
		t.Fatalf("timeout reason = %q", got)
	}
	if got := fileTransferSendFailureReason("接收方拒绝了文件数据", context.DeadlineExceeded); got != "接收方拒绝了文件数据" {
		t.Fatalf("non-network reason changed: %q", got)
	}
}
