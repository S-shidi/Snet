package client

import (
	"context"
	"errors"
	"log"
	"net"
	"sort"
	"strings"
	"time"

	"github.com/S-shidi/snet/shared/protocol"
)

type routeEgressDNSCache struct {
	IPv4       []string
	IPv6       []string
	ResolvedAt int64
	LastTry    int64
	Err        string
}

type routeEgressApplied struct {
	Sig         string
	IPv6Enabled bool
	Subnet      string
	IPv4        []string
	IPv6        []string
}

var errRouteEgressUnsupported = errors.New("当前系统不支持域名出口网关")

const (
	routeEgressDNSRefresh = 30 * time.Second
	routeEgressDNSGrace   = 5 * time.Minute
)

func (d *Daemon) resolveRouteEgressDomain(nid, domain string) (v4, v6 []string, resolvedAt int64, err error) {
	key := nid + "|" + domain
	now := time.Now()
	d.routeEgressMu.Lock()
	var old routeEgressDNSCache
	hasOld := false
	if d.routeEgressDNS != nil {
		if c := d.routeEgressDNS[key]; c != nil {
			old = *c
			hasOld = true
			if now.Unix()-c.LastTry < int64(routeEgressDNSRefresh/time.Second) {
				v4, v6, resolvedAt, err = append([]string(nil), c.IPv4...), append([]string(nil), c.IPv6...), c.ResolvedAt, errors.New(c.Err)
				if c.Err == "" {
					err = nil
				}
				d.routeEgressMu.Unlock()
				return
			}
		}
	}
	d.routeEgressMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	ips, lookupErr := net.DefaultResolver.LookupIP(ctx, "ip", domain)
	var pub4, pub6 []string
	if lookupErr == nil {
		seen := map[string]bool{}
		for _, ip := range ips {
			cidr := ip.String()
			if ip.To4() != nil {
				cidr += "/32"
			} else {
				cidr += "/128"
			}
			norm, nerr := protocol.NormalizePublicRoutePrefix(cidr)
			if nerr != nil || seen[norm] {
				continue
			}
			seen[norm] = true
			if strings.Contains(norm, ":") {
				pub6 = append(pub6, norm)
			} else {
				pub4 = append(pub4, norm)
			}
		}
	}
	sort.Strings(pub4)
	sort.Strings(pub6)
	resolved := now.Unix()
	var errText string
	if lookupErr != nil {
		errText = lookupErr.Error()
	} else if len(pub4) == 0 && len(pub6) == 0 {
		errText = "未解析到公网 IPv4/IPv6 地址"
	}
	if len(pub4) > 16 {
		pub4 = pub4[:16]
	}
	if len(pub6) > 16 {
		pub6 = pub6[:16]
	}

	if errText != "" && hasOld && len(old.IPv4)+len(old.IPv6) > 0 &&
		now.Unix()-old.ResolvedAt < int64(routeEgressDNSGrace/time.Second) {
		// Transient resolver failures keep the last known public prefixes for
		// a short grace period instead of flapping every member's route.
		v4, v6, resolvedAt, err = append([]string(nil), old.IPv4...), append([]string(nil), old.IPv6...), old.ResolvedAt, nil
		entry := old
		entry.LastTry = now.Unix()
		entry.Err = errText
		d.routeEgressMu.Lock()
		if d.routeEgressDNS == nil {
			d.routeEgressDNS = make(map[string]*routeEgressDNSCache)
		}
		d.routeEgressDNS[key] = &entry
		d.routeEgressMu.Unlock()
		log.Printf("route egress resolve %s (%s): %v; keeping previous prefixes", nid, domain, lookupErr)
		return
	}
	entry := &routeEgressDNSCache{IPv4: append([]string(nil), pub4...), IPv6: append([]string(nil), pub6...), ResolvedAt: resolved, LastTry: now.Unix(), Err: errText}
	d.routeEgressMu.Lock()
	if d.routeEgressDNS == nil {
		d.routeEgressDNS = make(map[string]*routeEgressDNSCache)
	}
	d.routeEgressDNS[key] = entry
	d.routeEgressMu.Unlock()
	if errText != "" {
		return nil, nil, resolved, errors.New(errText)
	}
	return pub4, pub6, resolved, nil
}

func mergePrefixes(groups ...[]string) []string {
	seen := map[string]bool{}
	var out []string
	for _, g := range groups {
		for _, p := range g {
			p = strings.TrimSpace(p)
			if p == "" || seen[p] {
				continue
			}
			seen[p] = true
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}

// syncRouteEgress is called from the poll loop on every network. It only does
// work on a node that is the target of a domain route (or static route it
// serves): it resolves domains, maintains this network's scoped egress nft
// table, and reports the applied prefixes to the server.
func (d *Daemon) syncRouteEgress(nid string, api *apiClient, st protocol.PeersResp) {
	if api == nil || st.TargetRoutes == nil {
		return // old server does not send TargetRoutes
	}
	d.mu.Lock()
	nc := d.cfg.Networks[nid]
	if nc == nil {
		d.mu.Unlock()
		return
	}
	nodeID := nc.NodeID
	subnet := nc.Subnet
	token := nc.Token
	allowRelay := d.cfg.RelayAllowed()
	relayErr := d.relayErr
	relaySupported := relayGatewaySupported()
	d.mu.Unlock()

	var domainRoutes []protocol.Route
	var staticPrefixes []string
	for _, r := range st.TargetRoutes {
		if r.TargetNodeID != nodeID {
			continue
		}
		if r.Domain != "" {
			domainRoutes = append(domainRoutes, r)
			continue
		}
		if r.CIDR != "" {
			staticPrefixes = append(staticPrefixes, r.CIDR)
		}
	}

	if len(domainRoutes) == 0 && len(staticPrefixes) == 0 {
		d.clearRouteEgressIfApplied(nid, subnet)
		return
	}
	// Static routes on hosts without nft are still handled by the legacy relay
	// gateway (when available); do not churn logging every poll. Domain routes
	// still report a clear unsupported error below.
	if len(domainRoutes) == 0 && !routeEgressAvailable() {
		return
	}

	d.mu.Lock()
	nc2 := d.cfg.Networks[nid]
	stillActive := nc2 != nil && nc2.Active
	d.mu.Unlock()
	if !stillActive {
		return
	}

	gatewayReady := allowRelay && relaySupported && relayErr == ""
	var allV4, allV6 []string
	for _, p := range staticPrefixes {
		if strings.Contains(p, ":") {
			allV6 = append(allV6, p)
		} else {
			allV4 = append(allV4, p)
		}
	}
	type resolvedDomain struct {
		route    protocol.Route
		ipv4     []string
		ipv6     []string
		at       int64
		resolveE string
	}
	resolved := make([]resolvedDomain, 0, len(domainRoutes))
	for _, r := range domainRoutes {
		v4, v6, at, err := d.resolveRouteEgressDomain(nid, r.Domain)
		rd := resolvedDomain{route: r, ipv4: v4, ipv6: v6, at: at}
		if err != nil {
			rd.resolveE = err.Error()
		}
		resolved = append(resolved, rd)
		allV4 = append(allV4, v4...)
		allV6 = append(allV6, v6...)
	}
	allV4 = mergePrefixes(allV4)
	allV6 = mergePrefixes(allV6)

	sig := subnet + "|" + strings.Join(allV4, ",") + "|" + strings.Join(allV6, ",")
	var v6Available bool
	var applyErr error
	if !gatewayReady {
		d.clearRouteEgressIfApplied(nid, subnet)
		if relayErr != "" {
			applyErr = errors.New(relayErr)
		} else if !relaySupported {
			applyErr = errRouteEgressUnsupported
		} else {
			applyErr = errors.New("目标节点未开启出口网关")
		}
	} else if len(allV4) == 0 && len(allV6) == 0 {
		applyErr = errors.New("目标节点未解析到可公网转发的地址")
	} else {
		d.routeEgressMu.Lock()
		prev, hadPrev := d.routeEgressApplied[nid]
		d.routeEgressMu.Unlock()
		if hadPrev && prev.Sig == sig && prev.Subnet == subnet {
			v6Available = prev.IPv6Enabled
		} else {
			v6Available, applyErr = applyRouteEgressRules(nid, subnet, allV4, allV6)
			if applyErr == nil {
				d.routeEgressMu.Lock()
				if d.routeEgressApplied == nil {
					d.routeEgressApplied = make(map[string]routeEgressApplied)
				}
				d.routeEgressApplied[nid] = routeEgressApplied{
					Sig: sig, IPv6Enabled: v6Available, Subnet: subnet,
					IPv4: append([]string(nil), allV4...), IPv6: append([]string(nil), allV6...),
				}
				d.routeEgressMu.Unlock()
			} else {
				log.Printf("route egress apply %s: %v", nid, applyErr)
			}
		}
	}

	if len(domainRoutes) == 0 {
		return
	}
	req := protocol.UpdateRouteEgressReq{Reports: make([]protocol.RouteEgressReport, 0, len(resolved))}
	for _, rd := range resolved {
		rep := protocol.RouteEgressReport{
			Domain:         rd.route.Domain,
			IPv4:           rd.ipv4,
			IPv6:           rd.ipv6,
			LastResolvedAt: rd.at,
			Applied:        applyErr == nil && gatewayReady,
			IPv4Status:     protocol.RouteFamilyUnavailable,
			IPv6Status:     protocol.RouteFamilyUnavailable,
		}
		if len(rd.ipv4) > 0 {
			rep.IPv4Status = protocol.RouteFamilyActive
		} else if rd.resolveE != "" {
			rep.IPv4Status = protocol.RouteFamilyError
		}
		if len(rd.ipv6) > 0 {
			if v6Available {
				rep.IPv6Status = protocol.RouteFamilyActive
			} else {
				rep.IPv6Status = protocol.RouteFamilyUnavailable
			}
		} else if rd.resolveE != "" {
			rep.IPv6Status = protocol.RouteFamilyError
		}
		switch {
		case rd.resolveE != "" && len(rd.ipv4)+len(rd.ipv6) == 0:
			rep.Applied = false
			rep.Error = rd.resolveE
		case applyErr != nil:
			rep.Applied = false
			rep.Error = applyErr.Error()
		case len(rd.ipv4)+len(rd.ipv6) == 0:
			rep.Applied = false
			rep.Error = rd.resolveE
			if rep.Error == "" {
				rep.Error = "未解析到公网地址"
			}
		case len(rd.ipv4) == 0 && len(rd.ipv6) > 0 && !v6Available:
			rep.Error = "当前出口设备没有可用的 IPv6 上行"
		}
		req.Reports = append(req.Reports, rep)
	}
	if err := api.SetRouteEgress(nid, token, req); err != nil {
		var se *httpStatusErr
		if !errors.As(err, &se) || se.code != 404 {
			log.Printf("report route egress %s: %v", nid, err)
		}
	}
}

func (d *Daemon) clearRouteEgressIfApplied(nid, subnet string) {
	d.routeEgressMu.Lock()
	_, had := d.routeEgressApplied[nid]
	d.routeEgressMu.Unlock()
	if !had {
		return
	}
	if _, err := applyRouteEgressRules(nid, subnet, nil, nil); err != nil {
		log.Printf("route egress clear %s: %v", nid, err)
		return
	}
	d.routeEgressMu.Lock()
	delete(d.routeEgressApplied, nid)
	if d.routeEgressDNS != nil {
		prefix := nid + "|"
		for k := range d.routeEgressDNS {
			if strings.HasPrefix(k, prefix) {
				delete(d.routeEgressDNS, k)
			}
		}
	}
	d.routeEgressMu.Unlock()
}
