package client

import (
	"reflect"
	"sort"
	"testing"

	"github.com/S-shidi/snet/shared/protocol"
)

func TestParseWindowsRouteSubnetsIgnoresSnetActiveAndPersistentRoutes(t *testing.T) {
	const table = "===========================================================================\r\n" +
		"IPv4 Route Table\r\n" +
		"===========================================================================\r\n" +
		"Active Routes:\r\n" +
		"Network Destination        Netmask          Gateway       Interface  Metric\r\n" +
		"          0.0.0.0          0.0.0.0         10.7.86.3        10.7.86.5    281\r\n" +
		"       10.7.86.0    255.255.255.0         On-link         10.7.86.5    281\r\n" +
		"       10.10.1.3  255.255.255.255         On-link        10.10.1.3      0\r\n" +
		"     172.168.100.0    255.255.255.0         On-link        10.10.1.3     26\r\n" +
		"     172.168.101.0    255.255.255.0         On-link        10.10.1.3     26\r\n" +
		"     172.168.102.0    255.255.255.0         On-link        10.10.1.3     26\r\n" +
		"       192.168.1.0    255.255.255.0         10.7.86.1       10.7.86.5    281\r\n" +
		"===========================================================================\r\n" +
		"Persistent Routes:\r\n" +
		"  Network Address          Netmask  Gateway Address  Metric\r\n" +
		"     172.168.100.0    255.255.255.0         On-link       1\r\n" +
		"     172.168.101.0    255.255.255.0         On-link       1\r\n" +
		"     172.168.102.0    255.255.255.0         On-link       1\r\n" +
		"===========================================================================\r\n"
	got := parseWindowsRouteSubnets(table, map[string]bool{"10.10.1.3": true})
	sort.Strings(got)
	want := []string{"10.7.86.0/24", "192.168.1.0/24"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("physical subnets = %v, want %v", got, want)
	}
}

func TestParseWindowsRouteSubnetsWithoutPersistentInterfaceColumn(t *testing.T) {
	// A persistent row has only four columns, so it must never be parsed as a
	// physical connected subnet even when no Snet adapter is present.
	const table = "  Persistent Routes:\n" +
		"     172.168.100.0    255.255.255.0         On-link       1\n"
	if got := parseWindowsRouteSubnets(table, nil); len(got) != 0 {
		t.Fatalf("persistent route parsed as physical subnet: %v", got)
	}
}

func TestNetshRouteCommandsUseActiveStoreAndCleanBothStores(t *testing.T) {
	add := netshRouteAddArgs("ipv4", "172.168.100.0/24", "snet-4ptqjt4m")
	found := false
	for _, arg := range add {
		if arg == "store=active" {
			found = true
		}
		if arg == "store=persistent" {
			t.Fatalf("active add must not request persistent store: %v", add)
		}
	}
	if !found {
		t.Fatalf("route add args missing store=active: %v", add)
	}
	stores := netshRouteDeleteStores()
	if len(stores) != 2 || stores[0] != "persistent" || stores[1] != "active" {
		t.Fatalf("delete stores = %v, want persistent and active", stores)
	}
	for _, store := range stores {
		args := netshRouteDeleteArgs("ipv4", "172.168.100.0/24", "snet-4ptqjt4m", store)
		if args[len(args)-1] != "store="+store {
			t.Fatalf("delete args for %s = %v", store, args)
		}
	}
}

func TestRoutePlannerKeepsThreeTargetRoutesStable(t *testing.T) {
	withPhysicalSubnets(t, []string{"192.168.1.0/24"})
	peers := []protocol.Node{{ID: "gateway", IP: "10.10.1.2"}}
	want := []string{"172.168.100.0/24", "172.168.101.0/24", "172.168.102.0/24"}
	routes := make([]protocol.Route, 0, len(want))
	for _, cidr := range want {
		routes = append(routes, protocol.Route{TargetNodeID: "gateway", CIDR: cidr, Status: protocol.RouteStatusActive})
	}
	p := NewRoutePlanner("self", true)
	for i := 0; i < 5; i++ {
		out := p.Apply(peers, routes)
		if len(out) != 1 || !reflect.DeepEqual(out[0].AllowedIPs, want) {
			t.Fatalf("poll %d: allowed = %+v, want %v", i, out[0].AllowedIPs, want)
		}
		if got := p.Skipped(); len(got) != 0 {
			t.Fatalf("poll %d: skipped = %v, want none", i, got)
		}
	}
}
