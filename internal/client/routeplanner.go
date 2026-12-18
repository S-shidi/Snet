package client

import (
	"strings"

	"github.com/S-shidi/snet/shared/protocol"
)

// routeRuleKey identifies a route rule in local preferences. CIDR rules keep
// the historical CIDR key (including existing routeEnabled entries); domain
// rules use a namespaced normalized domain.
func routeRuleKey(r protocol.Route) string {
	if r.Domain != "" {
		return "domain:" + strings.ToLower(strings.TrimSpace(r.Domain))
	}
	return strings.TrimSpace(r.CIDR)
}

func routeResolvedPrefixes(r protocol.Route) []string {
	if r.Domain == "" {
		return nil
	}
	out := make([]string, 0, len(r.ResolvedIPv4)+len(r.ResolvedIPv6))
	// A family explicitly marked unavailable/error must not be installed:
	// e.g. a target without an IPv6 uplink can still resolve AAAA records.
	// Empty preserves compatibility with older servers that omitted status.
	if r.IPv4Status == "" || r.IPv4Status == protocol.RouteFamilyActive {
		out = append(out, r.ResolvedIPv4...)
	}
	if r.IPv6Status == "" || r.IPv6Status == protocol.RouteFamilyActive {
		out = append(out, r.ResolvedIPv6...)
	}
	return out
}

// expandRelayRoutes turns active enabled domain rules into effective CIDR
// routes and keeps ordinary CIDR rules as-is. The returned slice is consumed
// by RoutePlanner and OS route installation.
func expandRelayRoutes(routes []protocol.Route, allowed func(protocol.Route) bool) []protocol.Route {
	out := make([]protocol.Route, 0, len(routes))
	for _, route := range routes {
		if !allowed(route) {
			continue
		}
		if route.Domain == "" {
			out = append(out, route)
			continue
		}
		if route.Status != protocol.RouteStatusActive {
			continue
		}
		for _, prefix := range routeResolvedPrefixes(route) {
			out = append(out, protocol.Route{
				TargetNodeID: route.TargetNodeID,
				CIDR:         prefix,
				Domain:       route.Domain,
				Status:       protocol.RouteStatusActive,
			})
		}
	}
	return out
}

// RoutePlanner turns the network's delegated relay routes into effective
// peer routing entries.
//
// A delegated route says "node X is the gateway for CIDR C". Every other
// member must therefore send traffic for C through node X's tunnel, exactly
// like a self-advertised subnet: node X's WireGuard AllowedIPs must cover C
// and the host needs an OS route for C via the tunnel. The planner merges the
// delegated CIDRs into the target peer's routing entries so the existing
// AllowedIPs + OS route installation handles them with no further changes.
//
// When useRelay is false the planner ignores every delegated route: the
// network's relay gateways are then not used at all.
type RoutePlanner struct {
	// selfID is the caller's own node ID. Routes delegated to it are skipped:
	// the gateway must not send its own delegated traffic back into the
	// tunnel, it has to forward it towards the LAN.
	selfID string
	// useRelay mirrors the local "use relay gateways" switch.
	useRelay bool
	// skipped holds delegated CIDRs that were not injected because they
	// overlap this machine's physical LAN. The caller surfaces these in the
	// network status so the user knows a route was deliberately ignored.
	skipped []string
}

// NewRoutePlanner returns a planner for the given node and switch state.
func NewRoutePlanner(selfID string, useRelay bool) *RoutePlanner {
	return &RoutePlanner{selfID: selfID, useRelay: useRelay}
}

// Apply returns the peer list with the delegated routes injected. The input
// slice is never modified; a new slice is returned when something changed.
//
// Only routes in the "active" state are applied. A pending route has no
// working gateway yet (the target node has not confirmed it can forward), so
// installing it would blackhole the delegated subnet.
func (p *RoutePlanner) Apply(peers []protocol.Node, routes []protocol.Route) []protocol.Node {
	if p == nil {
		return peers
	}
	p.skipped = nil
	if !p.useRelay || len(routes) == 0 || len(peers) == 0 {
		return peers
	}
	byTarget := make(map[string][]string)
	for _, r := range routes {
		if r.Status != protocol.RouteStatusActive {
			continue
		}
		if r.CIDR == "" || r.TargetNodeID == "" {
			continue
		}
		if r.TargetNodeID == p.selfID {
			continue
		}
		if localLANConflict(r.CIDR) {
			p.skipped = append(p.skipped, r.CIDR)
			continue
		}
		byTarget[r.TargetNodeID] = append(byTarget[r.TargetNodeID], r.CIDR)
	}
	if len(byTarget) == 0 {
		return peers
	}
	out := make([]protocol.Node, len(peers))
	copy(out, peers)
	changed := false
	for i := range out {
		cidrs, ok := byTarget[out[i].ID]
		if !ok {
			continue
		}
		merged := mergeCIDRs(out[i].AllowedIPs, cidrs)
		if len(merged) != len(out[i].AllowedIPs) {
			changed = true
		}
		out[i].AllowedIPs = merged
	}
	if !changed {
		return peers
	}
	return out
}

// Skipped returns the delegated CIDRs that were rejected because they overlap
// this machine's physical LAN. It is only populated by the most recent Apply.
func (p *RoutePlanner) Skipped() []string {
	if p == nil {
		return nil
	}
	return p.skipped
}

// ServedBySelf returns the CIDRs that are delegated to this node itself. The
// node forwards them towards the LAN instead of back into the tunnel, so
// they are not part of its own routing entries — but knowing them makes the
// gateway role visible in the logs.
func (p *RoutePlanner) ServedBySelf(routes []protocol.Route) []string {
	if p == nil {
		return nil
	}
	out := make([]string, 0, len(routes))
	for _, r := range routes {
		if r.Status != protocol.RouteStatusActive {
			continue
		}
		if r.CIDR == "" || r.TargetNodeID == "" || r.TargetNodeID != p.selfID {
			continue
		}
		out = append(out, r.CIDR)
	}
	return out
}

// mergeCIDRs appends the extra CIDRs to the base list, skipping duplicates
// and preserving the original order.
func mergeCIDRs(base, extra []string) []string {
	if len(extra) == 0 {
		return base
	}
	seen := make(map[string]bool, len(base)+len(extra))
	out := make([]string, 0, len(base)+len(extra))
	for _, c := range base {
		if c == "" || seen[c] {
			continue
		}
		seen[c] = true
		out = append(out, c)
	}
	for _, c := range extra {
		if c == "" || seen[c] {
			continue
		}
		seen[c] = true
		out = append(out, c)
	}
	return out
}
