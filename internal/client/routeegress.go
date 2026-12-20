package client

import (
	"context"
	"errors"
	"fmt"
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
	routeEgressDNSRefresh      = 30 * time.Second
	routeEgressDNSGrace        = 5 * time.Minute
	routeEgressReportHeartbeat = 30 * time.Second
	routeEgressRetryMin        = 15 * time.Second
	routeEgressRetryMax        = 60 * time.Second
)

// routeEgressReportState rate-limits route-egress reports per network. The
// same report is sent at most once per heartbeat; a failed report is retried
// with exponential backoff instead of hammering the control plane every poll.
type routeEgressReportState struct {
	Sig         string
	AttemptSig  string
	LastSuccess time.Time
	RetryAt     time.Time
	Backoff     time.Duration
	LastErr     string
}

func routeEgressReportsSignature(req protocol.UpdateRouteEgressReq) string {
	reports := append([]protocol.RouteEgressReport(nil), req.Reports...)
	sort.Slice(reports, func(i, j int) bool {
		a, b := reports[i], reports[j]
		if a.Domain != b.Domain {
			return a.Domain < b.Domain
		}
		if a.IPv4Status != b.IPv4Status {
			return a.IPv4Status < b.IPv4Status
		}
		if a.IPv6Status != b.IPv6Status {
			return a.IPv6Status < b.IPv6Status
		}
		if a.Applied != b.Applied {
			return !a.Applied
		}
		return a.Error < b.Error
	})
	var b strings.Builder
	for _, r := range reports {
		fmt.Fprintf(&b, "%s\x00%s\x00%s\x00%s\x00%s\x00%t\x00%s\n",
			r.Domain, strings.Join(r.IPv4, ","), strings.Join(r.IPv6, ","),
			r.IPv4Status, r.IPv6Status, r.Applied, r.Error)
	}
	return b.String()
}

func routeEgressReportDue(st *routeEgressReportState, sig string, now time.Time) bool {
	if st == nil {
		return true
	}
	if sig != st.AttemptSig {
		return true
	}
	if !st.RetryAt.IsZero() {
		return !now.Before(st.RetryAt)
	}
	if st.Sig == sig && !st.LastSuccess.IsZero() && now.Sub(st.LastSuccess) < routeEgressReportHeartbeat {
		return false
	}
	return true
}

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
	localIP := nc.IP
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

	validDynamic := make(map[string]bool)
	for _, r := range domainRoutes {
		validDynamic[r.Domain] = true
	}
	d.pruneRouteEgressDynamic(nid, validDynamic)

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
		// Dynamic prefixes learned by on-demand DNS queries belong in the
		// target's firewall/NAT rules, but must not be broadcast in the root
		// domain's periodic report: every member learns only the names it
		// actually queries, and the report stays below the server prefix cap.
		dv4, dv6 := d.activeDynamicRouteEgress(nid, r.Domain)
		nftV4 := mergePrefixes(nil, v4, dv4)
		nftV6 := mergePrefixes(nil, v6, dv6)
		if len(nftV4)+len(nftV6) > 0 {
			err = nil
		}
		rd := resolvedDomain{route: r, ipv4: v4, ipv6: v6, at: at}
		if err != nil {
			rd.resolveE = err.Error()
		}
		resolved = append(resolved, rd)
		allV4 = append(allV4, nftV4...)
		allV6 = append(allV6, nftV6...)
	}
	allV4 = mergePrefixes(allV4)
	allV6 = mergePrefixes(allV6)

	dnsListenPort := 0
	if len(domainRoutes) > 0 {
		dnsListenPort = d.suffixDNSListenPort(nid)
	}
	sig := fmt.Sprintf("%s|%d|%s|%s", subnet, dnsListenPort, strings.Join(allV4, ","), strings.Join(allV6, ","))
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
		d.routeEgressApplyMu.Lock()
		d.routeEgressMu.Lock()
		prev, hadPrev := d.routeEgressApplied[nid]
		d.routeEgressMu.Unlock()
		if hadPrev && prev.Sig == sig && prev.Subnet == subnet {
			v6Available = prev.IPv6Enabled
		} else {
			v6Available, applyErr = applyRouteEgressRules(nid, subnet, localIP, dnsListenPort, allV4, allV6)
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
		d.routeEgressApplyMu.Unlock()
	}

	// Restore host firewall rules if Docker or a host firewall reloaded and
	// flushed them. Forced reconciliation already happens whenever a table or
	// rule set changes; this periodic pass is rate-limited inside the manager.
	d.routeEgressApplyMu.Lock()
	if err := reconcileRouteEgressHostFirewall(false); err != nil {
		if applyErr == nil {
			applyErr = fmt.Errorf("同步主机出口防火墙失败: %w", err)
		}
		log.Printf("route egress host firewall %s: %v", nid, err)
	}
	d.routeEgressApplyMu.Unlock()

	if len(domainRoutes) == 0 {
		return
	}
	dnsHealth := d.suffixDNSHealthError(nid, len(domainRoutes) > 0)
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
		if dnsHealth != "" {
			rep.Applied = false
			if rep.Error == "" {
				rep.Error = dnsHealth
			}
		}
		req.Reports = append(req.Reports, rep)
	}
	reportSig := routeEgressReportsSignature(req)
	now := time.Now()
	d.routeEgressMu.Lock()
	if d.routeEgressReports == nil {
		d.routeEgressReports = make(map[string]*routeEgressReportState)
	}
	rs := d.routeEgressReports[nid]
	if !routeEgressReportDue(rs, reportSig, now) {
		d.routeEgressMu.Unlock()
		return
	}
	d.routeEgressMu.Unlock()

	reportErr := api.SetRouteEgress(nid, token, req)
	done := time.Now()
	var logMsg string
	d.routeEgressMu.Lock()
	if rs == nil {
		rs = &routeEgressReportState{}
		d.routeEgressReports[nid] = rs
	}
	rs.AttemptSig = reportSig
	if reportErr == nil {
		rs.Sig = reportSig
		rs.LastSuccess = done
		rs.RetryAt = time.Time{}
		rs.Backoff = 0
		rs.LastErr = ""
	} else {
		var se *httpStatusErr
		if errors.As(reportErr, &se) && se.code == 404 {
			// The rule may have been deleted while the report was in flight.
			rs.Sig = reportSig
			rs.LastSuccess = done
			rs.RetryAt = time.Time{}
			rs.Backoff = 0
			rs.LastErr = ""
		} else {
			if rs.Backoff <= 0 {
				rs.Backoff = routeEgressRetryMin
			} else {
				rs.Backoff *= 2
				if rs.Backoff > routeEgressRetryMax {
					rs.Backoff = routeEgressRetryMax
				}
			}
			rs.RetryAt = done.Add(rs.Backoff)
			msg := reportErr.Error()
			if rs.LastErr != msg {
				rs.LastErr = msg
				logMsg = fmt.Sprintf("report route egress %s: %v", nid, reportErr)
			}
		}
	}
	d.routeEgressMu.Unlock()
	if logMsg != "" {
		log.Print(logMsg)
	}
}

func (d *Daemon) clearRouteEgressIfApplied(nid, subnet string) {
	d.routeEgressMu.Lock()
	_, had := d.routeEgressApplied[nid]
	d.routeEgressMu.Unlock()
	if !had {
		return
	}
	d.routeEgressApplyMu.Lock()
	_, err := applyRouteEgressRules(nid, subnet, "", 0, nil, nil)
	d.routeEgressApplyMu.Unlock()
	if err != nil {
		log.Printf("route egress clear %s: %v", nid, err)
		return
	}
	d.routeEgressMu.Lock()
	delete(d.routeEgressApplied, nid)
	delete(d.routeEgressDynamic, nid)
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
