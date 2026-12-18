package client

import (
	"net"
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

// isPublicEgressRoute reports whether a target route sends traffic towards the
// public Internet (a domain rule or a public CIDR), rather than into a private
// network behind the target. Such routes are unnecessary for a member that is
// on the same LAN as the target: the member can use its own LAN gateway and
// going through Snet would NAT-hairpin back into the same LAN.
func isPublicEgressRoute(r protocol.Route) bool {
	if r.Domain != "" {
		return true
	}
	if r.CIDR == "" {
		return false
	}
	ip, _, err := net.ParseCIDR(r.CIDR)
	if err != nil {
		return false
	}
	if ip.IsPrivate() || ip.IsLoopback() || ip.IsUnspecified() || ip.IsMulticast() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
		return false
	}
	if v4 := ip.To4(); v4 != nil && v4[0] == 100 && v4[1] >= 64 && v4[1] <= 127 {
		return false
	}
	return true
}

func nodePublicIPv4(p protocol.Node) net.IP {
	if ip := net.ParseIP(strings.TrimSpace(p.PublicIPv4)); ip != nil && ip.To4() != nil {
		return ip.To4()
	}
	for _, raw := range []string{p.RelayFlow, p.Endpoint, p.DirectEndpoint} {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		host := raw
		if h, _, err := net.SplitHostPort(raw); err == nil {
			host = h
		}
		if ip := net.ParseIP(strings.Trim(host, "[]")); ip != nil && ip.To4() != nil && !ip.IsPrivate() {
			if v4 := ip.To4(); v4[0] != 100 || v4[1] < 64 || v4[1] > 127 {
				return v4
			}
		}
	}
	return nil
}

// peerHasLANEndpoint reports whether the peer advertises a local/direct
// endpoint. DirectEndpoint and LocalEndpoint are LAN/NAT-internal candidates by
// protocol; they may use globally-scoped-looking private ranges such as
// 172.168.x.x, so they cannot be classified by RFC1918 alone.
func peerHasLANEndpoint(p protocol.Node) bool {
	for _, raw := range []string{p.DirectEndpoint, p.LocalEndpoint} {
		if peerDirectAddr(raw) != nil {
			return true
		}
	}
	return false
}

// sameLANPeerIDs returns the target nodes that share a physical LAN with this
// client. A private endpoint inside one of our connected subnets is the
// strongest signal. As a fallback for platforms that cannot enumerate every
// Wi-Fi subnet (notably Android), a private peer endpoint sharing our public
// egress IP is treated as same-LAN too.
func sameLANPeerIDs(peers []protocol.Node, localSubnets []string, selfPublicIP string) map[string]bool {
	nets := parseLocalNets(localSubnets)
	selfPublic := net.ParseIP(strings.TrimSpace(selfPublicIP))
	if v4 := selfPublic.To4(); v4 != nil {
		selfPublic = v4
	} else {
		selfPublic = nil
	}
	out := make(map[string]bool)
	for _, p := range peers {
		if p.ID == "" {
			continue
		}
		subnetMatch := peerLANAddr(p.DirectEndpoint, nets) != nil || peerLANAddr(p.LocalEndpoint, nets) != nil
		peerPublic := nodePublicIPv4(p)
		// A common private subnet such as 192.168.5.0/24 can also exist at a
		// remote site. Require matching public egress when both sides know it,
		// so a remote target with an overlapping private range is not mistaken
		// for a same-LAN peer.
		samePublic := selfPublic == nil || peerPublic == nil || peerPublic.Equal(selfPublic)
		if subnetMatch && samePublic {
			out[p.ID] = true
			continue
		}
		if selfPublic != nil && peerHasLANEndpoint(p) && peerPublic != nil && peerPublic.Equal(selfPublic) {
			out[p.ID] = true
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
	// sameLANPeers marks target nodes that are on the same physical LAN as
	// this client. Public egress routes through them are skipped to avoid
	// NAT hairpinning back into that LAN.
	sameLANPeers map[string]bool
	// skipped holds delegated CIDRs that were not injected because they
	// overlap this machine's physical LAN or target a same-LAN node for
	// public egress. The caller surfaces these in the network status.
	skipped        []string
	skippedSameLAN []string
	// blockedPrefixes maps a canonical CIDR already routed by another active
	// local Snet network to that network's ID. A host route table can only
	// deliver a prefix through one interface, so the other network must skip
	// it instead of failing ApplyPeers every poll with a route conflict.
	blockedPrefixes map[string]string
	conflicts       map[string]string
}

// NewRoutePlanner returns a planner for the given node and switch state.
func NewRoutePlanner(selfID string, useRelay bool) *RoutePlanner {
	return &RoutePlanner{selfID: selfID, useRelay: useRelay}
}

// SetSameLANPeers sets the target node IDs that share this client's LAN.
func (p *RoutePlanner) SetSameLANPeers(ids map[string]bool) {
	if p != nil {
		p.sameLANPeers = ids
	}
}

// SetBlockedPrefixes marks CIDRs already owned by another active local
// network. Canonicalization happens in Apply so callers may pass raw prefixes.
func (p *RoutePlanner) SetBlockedPrefixes(owners map[string]string) {
	if p != nil {
		p.blockedPrefixes = owners
	}
}

// Conflicts returns prefixes skipped in the most recent Apply because another
// active local network already owns their OS route, mapped to that network ID.
func (p *RoutePlanner) Conflicts() map[string]string {
	if p == nil || len(p.conflicts) == 0 {
		return nil
	}
	out := make(map[string]string, len(p.conflicts))
	for prefix, owner := range p.conflicts {
		out[prefix] = owner
	}
	return out
}

func canonicalRoutePrefix(prefix string) string {
	prefix = strings.TrimSpace(prefix)
	if _, ipnet, err := net.ParseCIDR(prefix); err == nil {
		return ipnet.String()
	}
	return prefix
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
	p.skippedSameLAN = nil
	p.conflicts = nil
	if !p.useRelay || len(routes) == 0 || len(peers) == 0 {
		return peers
	}
	blocked := make(map[string]string, len(p.blockedPrefixes))
	for prefix, owner := range p.blockedPrefixes {
		blocked[canonicalRoutePrefix(prefix)] = owner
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
		if p.sameLANPeers[r.TargetNodeID] && isPublicEgressRoute(r) {
			p.skipped = append(p.skipped, r.CIDR)
			p.skippedSameLAN = append(p.skippedSameLAN, r.CIDR)
			continue
		}
		if localLANConflict(r.CIDR) {
			p.skipped = append(p.skipped, r.CIDR)
			continue
		}
		if owner, conflict := blocked[canonicalRoutePrefix(r.CIDR)]; conflict {
			if p.conflicts == nil {
				p.conflicts = make(map[string]string)
			}
			p.conflicts[canonicalRoutePrefix(r.CIDR)] = owner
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

// SkippedSameLAN returns the public egress CIDRs skipped because their target
// node is on the same LAN as this client.
func (p *RoutePlanner) SkippedSameLAN() []string {
	if p == nil {
		return nil
	}
	return p.skippedSameLAN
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
