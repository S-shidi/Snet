package client

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/net/dns/dnsmessage"

	"github.com/S-shidi/snet/shared/protocol"
)

const (
	suffixDNSPort           = 53
	suffixDNSInternalPort   = 15353
	suffixDNSTTL            = 30
	routeEgressDynamicTTL   = 2 * time.Minute
	suffixDNSMaxQueryBytes  = 4096
	suffixDNSForwardTimeout = 4 * time.Second
)

// suffixRouteTarget identifies the target node for a suffix-domain rule.
type suffixRouteTarget struct {
	Domain            string
	IncludeSubdomains bool
	TargetNodeID      string
	TargetIP          string
	Self              bool
	Enabled           bool
}

type suffixDNSServer struct {
	nid  string
	ip   string
	port int
	udp  *net.UDPConn
	tcp  net.Listener
	once sync.Once
}

func (s *suffixDNSServer) Close() {
	if s == nil {
		return
	}
	s.once.Do(func() {
		if s.udp != nil {
			_ = s.udp.Close()
		}
		if s.tcp != nil {
			_ = s.tcp.Close()
		}
	})
}

func listenSuffixDNSPort(ip net.IP, port int) (*net.UDPConn, net.Listener, error) {
	udp, err := net.ListenUDP("udp4", &net.UDPAddr{IP: ip, Port: port})
	if err != nil {
		return nil, nil, err
	}
	ln, err := net.Listen("tcp4", net.JoinHostPort(ip.String(), fmt.Sprint(port)))
	if err != nil {
		_ = udp.Close()
		return nil, nil, err
	}
	return udp, ln, nil
}

// startSuffixDNSServer prefers the standard DNS port. On hosts where a local
// resolver (for example OpenWrt dnsmasq) already owns the tun address on port
// 53, it falls back to an internal port. The nftables egress table then
// redirects member queries from port 53 to that internal port, so members and
// older clients keep using the standard protocol.
func startSuffixDNSServer(nid, ip string, handler func([]byte, bool) []byte) (*suffixDNSServer, error) {
	return startSuffixDNSServerWith(nid, ip, handler, listenSuffixDNSPort)
}

func startSuffixDNSServerWith(nid, ip string, handler func([]byte, bool) []byte, listen func(net.IP, int) (*net.UDPConn, net.Listener, error)) (*suffixDNSServer, error) {
	parsed := net.ParseIP(strings.TrimSpace(ip))
	if parsed == nil || parsed.To4() == nil {
		return nil, fmt.Errorf("无效的 Snet DNS 监听地址 %q", ip)
	}
	port := suffixDNSPort
	udp, ln, err := listen(parsed, port)
	if err != nil {
		firstErr := err
		if !errors.Is(err, syscall.EADDRINUSE) {
			return nil, err
		}
		port = suffixDNSInternalPort
		udp, ln, err = listen(parsed, port)
		if err != nil {
			return nil, fmt.Errorf("端口 %d 被占用，备用端口 %d 也无法监听: %w (原错误: %v)", suffixDNSPort, suffixDNSInternalPort, err, firstErr)
		}
		log.Printf("suffix dns listen %s on %s: port %d busy, using internal port %d with nft redirect", nid, parsed.String(), suffixDNSPort, port)
	}
	s := &suffixDNSServer{nid: nid, ip: parsed.String(), port: port, udp: udp, tcp: ln}
	go func() {
		buf := make([]byte, suffixDNSMaxQueryBytes)
		for {
			n, addr, err := udp.ReadFromUDP(buf)
			if err != nil {
				return
			}
			query := append([]byte(nil), buf[:n]...)
			go func() {
				resp := handler(query, false)
				if len(resp) > 0 {
					_, _ = udp.WriteToUDP(resp, addr)
				}
			}()
		}
	}()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				_ = c.SetDeadline(time.Now().Add(8 * time.Second))
				for {
					var hdr [2]byte
					if _, err := io.ReadFull(c, hdr[:]); err != nil {
						return
					}
					size := int(binary.BigEndian.Uint16(hdr[:]))
					if size <= 0 || size > 65535 {
						return
					}
					query := make([]byte, size)
					if _, err := io.ReadFull(c, query); err != nil {
						return
					}
					resp := handler(query, true)
					if len(resp) == 0 {
						return
					}
					var out [2]byte
					binary.BigEndian.PutUint16(out[:], uint16(len(resp)))
					if _, err := c.Write(append(out[:], resp...)); err != nil {
						return
					}
				}
			}(conn)
		}
	}()
	return s, nil
}

// suffixRouteTargetsSignature serializes suffix rules for change detection.
func suffixRouteTargetsSignature(list []suffixRouteTarget) string {
	sigParts := make([]string, 0, len(list))
	for _, rule := range list {
		sigParts = append(sigParts, fmt.Sprintf("%s|%t|%s|%s|%t|%t", rule.Domain, rule.IncludeSubdomains, rule.TargetNodeID, rule.TargetIP, rule.Self, rule.Enabled))
	}
	return strings.Join(sigParts, ",")
}

// syncSuffixRouteState refreshes the suffix rules known to this client. A
// target keeps rules delegated to itself regardless of its local route
// preference; remote rules are skipped when the effective route planner says
// the target is on this LAN or every resolved prefix was skipped locally.
// sameLAN and skippedPrefixes must come from the same route-planning pass so
// the OS routes and the split-DNS rules cannot disagree.
func (d *Daemon) syncSuffixRouteState(nid string, nc *NetworkCfg, st protocol.PeersResp, sameLAN map[string]bool, skippedPrefixes []string) {
	if nc == nil {
		return
	}
	selfID := nc.NodeID
	selfIP := nc.IP
	if st.Self != nil {
		if st.Self.ID != "" {
			selfID = st.Self.ID
		}
		if st.Self.IP != "" {
			selfIP = st.Self.IP
		}
	}
	nodeIP := make(map[string]string, len(st.Peers)+1)
	for _, p := range st.Peers {
		if p.ID != "" && p.IP != "" {
			nodeIP[p.ID] = p.IP
		}
	}
	if selfIP != "" {
		nodeIP[selfID] = selfIP
	}
	skipped := make(map[string]struct{}, len(skippedPrefixes))
	for _, prefix := range skippedPrefixes {
		if key := canonicalRoutePrefix(prefix); key != "" {
			skipped[key] = struct{}{}
		}
	}
	byDomain := make(map[string]suffixRouteTarget)
	for _, r := range st.TargetRoutes {
		if r.Domain == "" || r.TargetNodeID != selfID || selfIP == "" {
			continue
		}
		byDomain[r.Domain] = suffixRouteTarget{
			Domain: r.Domain, IncludeSubdomains: r.IncludeSubdomains,
			TargetNodeID: selfID, TargetIP: selfIP, Self: true, Enabled: true,
		}
	}
	d.mu.Lock()
	for _, r := range st.Routes {
		if r.Domain == "" || r.Status != protocol.RouteStatusActive || r.TargetNodeID == selfID {
			continue
		}
		if sameLAN[r.TargetNodeID] {
			continue
		}
		if prefixes := routeResolvedPrefixes(r); len(prefixes) > 0 {
			allSkipped := true
			for _, prefix := range prefixes {
				if _, ok := skipped[canonicalRoutePrefix(prefix)]; !ok {
					allSkipped = false
					break
				}
			}
			if allSkipped {
				continue
			}
		}
		ip := nodeIP[r.TargetNodeID]
		if ip == "" {
			continue
		}
		byDomain[r.Domain] = suffixRouteTarget{
			Domain: r.Domain, IncludeSubdomains: r.IncludeSubdomains,
			TargetNodeID: r.TargetNodeID, TargetIP: ip,
			Enabled: d.cfg.RouteAllowed(nid, routeRuleKey(r)),
		}
	}
	list := make([]suffixRouteTarget, 0, len(byDomain))
	for _, rule := range byDomain {
		list = append(list, rule)
	}
	sort.Slice(list, func(i, j int) bool {
		if len(list[i].Domain) != len(list[j].Domain) {
			return len(list[i].Domain) > len(list[j].Domain)
		}
		return list[i].Domain < list[j].Domain
	})
	sig := suffixRouteTargetsSignature(list)
	changed := d.suffixRoutesSig[nid] != sig
	if d.suffixRoutes == nil {
		d.suffixRoutes = make(map[string][]suffixRouteTarget)
	}
	if d.suffixRoutesSig == nil {
		d.suffixRoutesSig = make(map[string]string)
	}
	d.suffixRoutes[nid] = list
	d.suffixRoutesSig[nid] = sig
	d.pruneLearnedRoutesLocked(nid, list)
	d.mu.Unlock()
	if changed {
		parts := make([]string, 0, len(list))
		for _, rule := range list {
			mode := "disabled"
			if rule.Self {
				mode = "self"
			} else if rule.Enabled {
				mode = "enabled"
			}
			parts = append(parts, fmt.Sprintf("%s->%s@%s[%s]", rule.Domain, rule.TargetNodeID, rule.TargetIP, mode))
		}
		if len(parts) == 0 {
			log.Printf("suffix dns rules %s: none", nid)
		} else {
			log.Printf("suffix dns rules %s: %s", nid, strings.Join(parts, ", "))
		}
		d.syncSuffixDNSServers()
	}
}

// reconcileSuffixRouteStateLocked removes split-DNS immediately when a route
// is disabled or its target is known to share this LAN. Enabling is applied by
// the next successful poll so the OS route and the DNS/NRPT rule become active
// together. Caller must hold d.mu. It returns whether the rule set changed.
func (d *Daemon) reconcileSuffixRouteStateLocked(nid string) bool {
	rules := d.suffixRoutes[nid]
	if len(rules) == 0 {
		return false
	}
	sameLAN := d.sameLANPeers[nid]
	out := make([]suffixRouteTarget, 0, len(rules))
	for _, rule := range rules {
		if rule.Self {
			out = append(out, rule)
			continue
		}
		if sameLAN[rule.TargetNodeID] {
			continue
		}
		if !d.cfg.RouteAllowed(nid, routeRuleKey(protocol.Route{Domain: rule.Domain})) {
			rule.Enabled = false
		}
		out = append(out, rule)
	}
	sig := suffixRouteTargetsSignature(out)
	changed := d.suffixRoutesSig[nid] != sig
	if d.suffixRoutes == nil {
		d.suffixRoutes = make(map[string][]suffixRouteTarget)
	}
	if d.suffixRoutesSig == nil {
		d.suffixRoutesSig = make(map[string]string)
	}
	d.suffixRoutes[nid] = out
	d.suffixRoutesSig[nid] = sig
	if changed {
		d.pruneLearnedRoutesLocked(nid, out)
	}
	return changed
}

func hasUsableSuffixRules(rules []suffixRouteTarget) bool {
	for _, rule := range rules {
		if rule.Self || rule.Enabled {
			return true
		}
	}
	return false
}

func (d *Daemon) syncSuffixDNSServers() {
	d.mu.Lock()
	defer d.mu.Unlock()
	for nid, rt := range d.nets {
		if rt == nil || rt.tun == nil {
			continue
		}
		ip := strings.TrimSpace(rt.tun.ip)
		if !hasUsableSuffixRules(d.suffixRoutes[nid]) || ip == "" {
			if rt.dnsSrv != nil {
				rt.dnsSrv.Close()
				rt.dnsSrv = nil
			}
			rt.dnsErr = ""
			rt.dnsAttempt = time.Time{}
			continue
		}
		if rt.dnsSrv != nil && rt.dnsSrv.ip == ip {
			rt.dnsErr = ""
			rt.dnsAttempt = time.Time{}
			continue
		}
		if rt.dnsErr != "" && time.Since(rt.dnsAttempt) < 10*time.Second {
			continue
		}
		if rt.dnsSrv != nil {
			rt.dnsSrv.Close()
			rt.dnsSrv = nil
		}
		srv, err := startSuffixDNSServer(nid, ip, func(q []byte, tcp bool) []byte {
			return d.handleSuffixDNSQuery(nid, q, tcp)
		})
		if err != nil {
			prev := rt.dnsErr
			rt.dnsErr = err.Error()
			rt.dnsAttempt = time.Now()
			if prev != rt.dnsErr {
				log.Printf("suffix dns listen %s on %s: %v", nid, ip, err)
			}
			continue
		}
		rt.dnsSrv = srv
		rt.dnsErr = ""
		rt.dnsAttempt = time.Time{}
	}
}

// suffixDNSListenPort returns the active local DNS listener port, or 0 when
// no listener is running. Caller must not hold d.mu.
func (d *Daemon) suffixDNSListenPort(nid string) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	rt := d.nets[nid]
	if rt == nil || rt.dnsSrv == nil {
		return 0
	}
	return rt.dnsSrv.port
}

func (d *Daemon) matchSuffixRule(nid, host string) (suffixRouteTarget, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, rule := range d.suffixRoutes[nid] {
		if !rule.Self && !rule.Enabled {
			continue
		}
		if protocol.DomainRouteMatches(rule.Domain, rule.IncludeSubdomains, host) {
			return rule, true
		}
	}
	return suffixRouteTarget{}, false
}

type dnsQueryInfo struct {
	id    uint16
	qs    []dnsmessage.Question
	q     dnsmessage.Question
	host  string
	qtype dnsmessage.Type
}

func parseDNSQuery(query []byte) (dnsQueryInfo, error) {
	var p dnsmessage.Parser
	h, err := p.Start(query)
	if err != nil {
		return dnsQueryInfo{}, err
	}
	if h.Response {
		return dnsQueryInfo{}, errors.New("DNS 报文是响应，不是查询")
	}
	qs, err := p.AllQuestions()
	if err != nil || len(qs) == 0 {
		if err == nil {
			err = errors.New("DNS 查询缺少 Question")
		}
		return dnsQueryInfo{}, err
	}
	q := qs[0]
	return dnsQueryInfo{
		id: h.ID, qs: qs, q: q, qtype: q.Type,
		host: strings.TrimSuffix(strings.ToLower(q.Name.String()), "."),
	}, nil
}

func dnsRCodeError(code dnsmessage.RCode) error {
	if code == dnsmessage.RCodeSuccess {
		return nil
	}
	return fmt.Errorf("DNS 上游返回 %s", code.String())
}

func buildDNSResponse(id uint16, qs []dnsmessage.Question, rcode dnsmessage.RCode, answers []dnsmessage.Resource) []byte {
	msg := dnsmessage.Message{
		Header: dnsmessage.Header{
			ID: id, Response: true, Authoritative: true, RecursionAvailable: true, RCode: rcode,
		},
		Questions: qs,
		Answers:   answers,
	}
	out, err := msg.Pack()
	if err != nil {
		return nil
	}
	return out
}

func dnsFailureResponse(info dnsQueryInfo, rcode dnsmessage.RCode) []byte {
	if info.id == 0 && len(info.qs) == 0 && rcode == dnsmessage.RCodeFormatError {
		out := make([]byte, 12)
		out[2] = 0x80
		out[3] = byte(rcode)
		return out
	}
	return buildDNSResponse(info.id, info.qs, rcode, nil)
}

func (d *Daemon) handleSuffixDNSQuery(nid string, query []byte, tcp bool) []byte {
	info, err := parseDNSQuery(query)
	if err != nil {
		return buildDNSResponse(0, nil, dnsmessage.RCodeFormatError, nil)
	}
	rule, ok := d.matchSuffixRule(nid, info.host)
	if !ok {
		return dnsFailureResponse(info, dnsmessage.RCodeRefused)
	}
	if rule.Self {
		return d.resolveSuffixAtTarget(nid, rule, info)
	}
	resp, err := forwardDNSQuery(query, rule.TargetIP, tcp)
	if err != nil {
		d.logSuffixDNSFailure(nid+"|"+rule.Domain+"|"+rule.TargetNodeID,
			"suffix dns forward %s via %s node=%s (%s) q=%s: %v", nid, rule.Domain, rule.TargetNodeID, rule.TargetIP, info.host, err)
		return dnsFailureResponse(info, dnsmessage.RCodeServerFailure)
	}
	v4, v6, _ := dnsAnswerPrefixes(resp)
	prefixes := append(v4, v6...)
	if len(prefixes) > 0 {
		if err := d.installLearnedRoutePrefixes(nid, rule.TargetNodeID, rule.Domain, prefixes); err != nil {
			log.Printf("suffix dns install route %s via %s: %v", nid, rule.Domain, err)
			return dnsFailureResponse(info, dnsmessage.RCodeServerFailure)
		}
	}
	return resp
}

func (d *Daemon) resolveSuffixAtTarget(nid string, rule suffixRouteTarget, info dnsQueryInfo) []byte {
	if !d.routeEgressGatewayReady(nid) || !routeEgressAvailable() {
		return dnsFailureResponse(info, dnsmessage.RCodeServerFailure)
	}
	var wantV4 bool
	switch info.qtype {
	case dnsmessage.TypeA:
		wantV4 = true
	case dnsmessage.TypeAAAA:
		if !routeEgressIPv6Ready() {
			// The target has no usable IPv6 uplink. Suppress AAAA so clients
			// do not leak IPv6 directly while IPv4 exits through the target.
			return buildDNSResponse(info.id, info.qs, dnsmessage.RCodeSuccess, nil)
		}
	default:
		// HTTPS/SVCB and other auxiliary types get a clean NODATA response;
		// clients then fall back to A/AAAA which this resolver owns.
		return buildDNSResponse(info.id, info.qs, dnsmessage.RCodeSuccess, nil)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	fqdn := info.host
	if fqdn != "" && !strings.HasSuffix(fqdn, ".") {
		fqdn += "."
	}
	network := "ip4"
	if !wantV4 {
		network = "ip6"
	}
	ips, err := net.DefaultResolver.LookupIP(ctx, network, fqdn)
	if err != nil {
		return dnsFailureResponse(info, dnsmessage.RCodeServerFailure)
	}
	var v4, v6 []string
	answers := make([]dnsmessage.Resource, 0, len(ips))
	for _, ip := range ips {
		cidr := ip.String()
		if ip.To4() != nil {
			cidr += "/32"
		} else {
			cidr += "/128"
		}
		norm, nerr := protocol.NormalizePublicRoutePrefix(cidr)
		if nerr != nil {
			continue
		}
		hdr := dnsmessage.ResourceHeader{Name: info.q.Name, Type: info.qtype, Class: dnsmessage.ClassINET, TTL: suffixDNSTTL}
		if wantV4 {
			v4ip := ip.To4()
			if v4ip == nil {
				continue
			}
			var a [4]byte
			copy(a[:], v4ip)
			answers = append(answers, dnsmessage.Resource{Header: hdr, Body: &dnsmessage.AResource{A: a}})
			v4 = append(v4, norm)
		} else {
			v6ip := ip.To16()
			if v6ip == nil || ip.To4() != nil {
				continue
			}
			var aaaa [16]byte
			copy(aaaa[:], v6ip)
			answers = append(answers, dnsmessage.Resource{Header: hdr, Body: &dnsmessage.AAAAResource{AAAA: aaaa}})
			v6 = append(v6, norm)
		}
	}
	v4 = mergePrefixes(nil, v4)
	v6 = mergePrefixes(nil, v6)
	if len(v4)+len(v6) == 0 {
		return buildDNSResponse(info.id, info.qs, dnsmessage.RCodeSuccess, nil)
	}
	if err := d.addDynamicRouteEgress(nid, rule.Domain, v4, v6); err != nil {
		log.Printf("route egress dynamic %s (%s): %v", nid, rule.Domain, err)
		return dnsFailureResponse(info, dnsmessage.RCodeServerFailure)
	}
	return buildDNSResponse(info.id, info.qs, dnsmessage.RCodeSuccess, answers)
}

func (d *Daemon) routeEgressGatewayReady(nid string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	nc := d.cfg.Networks[nid]
	if nc == nil || !nc.Active || !d.cfg.RelayAllowed() || d.relayErr != "" || !relayGatewaySupported() {
		return false
	}
	return true
}

func forwardDNSQuery(query []byte, targetIP string, tcp bool) ([]byte, error) {
	host := strings.TrimSpace(targetIP)
	if host == "" {
		return nil, errors.New("目标节点地址为空")
	}
	addr := net.JoinHostPort(host, fmt.Sprint(suffixDNSPort))
	doUDP := func() ([]byte, error) {
		conn, err := net.DialTimeout("udp4", addr, suffixDNSForwardTimeout)
		if err != nil {
			return nil, err
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(suffixDNSForwardTimeout))
		if _, err := conn.Write(query); err != nil {
			return nil, err
		}
		buf := make([]byte, suffixDNSMaxQueryBytes)
		n, err := conn.Read(buf)
		if err != nil {
			return nil, err
		}
		return buf[:n], nil
	}
	doTCP := func() ([]byte, error) {
		conn, err := net.DialTimeout("tcp4", addr, suffixDNSForwardTimeout)
		if err != nil {
			return nil, err
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(suffixDNSForwardTimeout))
		var hdr [2]byte
		binary.BigEndian.PutUint16(hdr[:], uint16(len(query)))
		if _, err := conn.Write(append(hdr[:], query...)); err != nil {
			return nil, err
		}
		if _, err := io.ReadFull(conn, hdr[:]); err != nil {
			return nil, err
		}
		n := int(binary.BigEndian.Uint16(hdr[:]))
		if n <= 0 || n > 65535 {
			return nil, errors.New("无效的 DNS TCP 响应长度")
		}
		resp := make([]byte, n)
		_, err = io.ReadFull(conn, resp)
		return resp, err
	}
	if tcp {
		return doTCP()
	}
	resp, udpErr := doUDP()
	if udpErr == nil && !(len(resp) >= 4 && resp[2]&0x02 != 0) {
		return resp, nil
	}
	// Some target hosts/firewalls allow TCP/53 while dropping UDP/53, and
	// truncated UDP answers always need TCP. Try TCP before declaring the
	// target resolver unreachable.
	if tResp, terr := doTCP(); terr == nil {
		return tResp, nil
	} else if udpErr == nil {
		udpErr = terr
	}
	return nil, udpErr
}

func (d *Daemon) logSuffixDNSFailure(key, format string, args ...any) {
	now := time.Now()
	d.suffixDNSLogMu.Lock()
	if d.suffixDNSLogAt == nil {
		d.suffixDNSLogAt = make(map[string]time.Time)
	}
	if last := d.suffixDNSLogAt[key]; !last.IsZero() && now.Sub(last) < 15*time.Second {
		d.suffixDNSLogMu.Unlock()
		return
	}
	d.suffixDNSLogAt[key] = now
	d.suffixDNSLogMu.Unlock()
	log.Printf(format, args...)
}

// suffixDNSHealthError reports whether this node, acting as a domain-route
// gateway, has a usable suffix/exact DNS listener for members. Empty means no
// listener is required or it is ready.
func (d *Daemon) suffixDNSHealthError(nid string, requireListener bool) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	rt := d.nets[nid]
	nc := d.cfg.Networks[nid]
	if rt == nil || rt.tun == nil || nc == nil || !nc.Active {
		return ""
	}
	needs := requireListener
	if !needs {
		for _, rule := range d.suffixRoutes[nid] {
			if rule.Self {
				needs = true
				break
			}
		}
	}
	if !needs || rt.dnsSrv != nil {
		return ""
	}
	if rt.dnsErr != "" {
		return "目标域名 DNS 服务不可用: " + rt.dnsErr
	}
	return "目标域名 DNS 服务尚未就绪"
}

func dnsAnswerPrefixes(resp []byte) (v4, v6 []string, minTTL uint32) {
	var p dnsmessage.Parser
	if _, err := p.Start(resp); err != nil {
		return nil, nil, 0
	}
	if _, err := p.AllQuestions(); err != nil {
		return nil, nil, 0
	}
	minTTL = 0
	setTTL := func(ttl uint32) {
		if minTTL == 0 || ttl < minTTL {
			minTTL = ttl
		}
	}
	for {
		ah, err := p.AnswerHeader()
		if errors.Is(err, dnsmessage.ErrSectionDone) {
			break
		}
		if err != nil {
			break
		}
		switch ah.Type {
		case dnsmessage.TypeA:
			r, rerr := p.AResource()
			if rerr != nil {
				return mergePrefixes(nil, v4), mergePrefixes(nil, v6), minTTL
			}
			ip := net.IP(r.A[:]).String() + "/32"
			if norm, nerr := protocol.NormalizePublicRoutePrefix(ip); nerr == nil {
				v4 = append(v4, norm)
				setTTL(ah.TTL)
			}
		case dnsmessage.TypeAAAA:
			r, rerr := p.AAAAResource()
			if rerr != nil {
				return mergePrefixes(nil, v4), mergePrefixes(nil, v6), minTTL
			}
			ip := net.IP(r.AAAA[:]).String() + "/128"
			if norm, nerr := protocol.NormalizePublicRoutePrefix(ip); nerr == nil {
				v6 = append(v6, norm)
				setTTL(ah.TTL)
			}
		default:
			if err := p.SkipAnswer(); err != nil {
				return mergePrefixes(nil, v4), mergePrefixes(nil, v6), minTTL
			}
		}
	}
	return mergePrefixes(nil, v4), mergePrefixes(nil, v6), minTTL
}

// activeDynamicRouteEgress returns unexpired prefixes for one suffix rule.
func (d *Daemon) activeDynamicRouteEgress(nid, domain string) ([]string, []string) {
	now := time.Now().Unix()
	d.routeEgressMu.Lock()
	defer d.routeEgressMu.Unlock()
	byDomain := d.routeEgressDynamic[nid]
	if byDomain == nil {
		return nil, nil
	}
	prefixes := byDomain[domain]
	var v4, v6 []string
	for p, exp := range prefixes {
		if exp <= now {
			delete(prefixes, p)
			continue
		}
		if strings.Contains(p, ":") {
			v6 = append(v6, p)
		} else {
			v4 = append(v4, p)
		}
	}
	return mergePrefixes(nil, v4), mergePrefixes(nil, v6)
}

func (d *Daemon) pruneRouteEgressDynamic(nid string, valid map[string]bool) {
	d.routeEgressMu.Lock()
	defer d.routeEgressMu.Unlock()
	byDomain := d.routeEgressDynamic[nid]
	if byDomain == nil {
		return
	}
	for domain := range byDomain {
		if !valid[domain] {
			delete(byDomain, domain)
		}
	}
	if len(byDomain) == 0 {
		delete(d.routeEgressDynamic, nid)
	}
}

func (d *Daemon) addDynamicRouteEgress(nid, domain string, v4, v6 []string) error {
	if len(v4)+len(v6) == 0 {
		return nil
	}
	d.mu.Lock()
	nc := d.cfg.Networks[nid]
	subnet, localIP := "", ""
	if nc != nil {
		subnet, localIP = nc.Subnet, nc.IP
	}
	d.mu.Unlock()
	if subnet == "" {
		return errors.New("网络未激活")
	}
	expiry := time.Now().Add(routeEgressDynamicTTL).Unix()
	d.routeEgressApplyMu.Lock()
	defer d.routeEgressApplyMu.Unlock()
	d.routeEgressMu.Lock()
	if d.routeEgressDynamic == nil {
		d.routeEgressDynamic = make(map[string]map[string]map[string]int64)
	}
	if d.routeEgressDynamic[nid] == nil {
		d.routeEgressDynamic[nid] = make(map[string]map[string]int64)
	}
	dm := d.routeEgressDynamic[nid]
	if dm[domain] == nil {
		dm[domain] = make(map[string]int64)
	}
	for _, p := range append(append([]string(nil), v4...), v6...) {
		dm[domain][p] = expiry
	}
	prev, hadPrev := d.routeEgressApplied[nid]
	mergedV4 := mergePrefixes(prev.IPv4, v4)
	mergedV6 := mergePrefixes(prev.IPv6, v6)
	d.routeEgressMu.Unlock()

	dnsPort := d.suffixDNSListenPort(nid)
	v6ok, err := applyRouteEgressRules(nid, subnet, localIP, dnsPort, mergedV4, mergedV6)
	if err != nil {
		d.routeEgressMu.Lock()
		for _, p := range v4 {
			delete(dm[domain], p)
		}
		for _, p := range v6 {
			delete(dm[domain], p)
		}
		d.routeEgressMu.Unlock()
		return err
	}
	sig := fmt.Sprintf("%s|%d|%s|%s", subnet, dnsPort, strings.Join(mergedV4, ","), strings.Join(mergedV6, ","))
	d.routeEgressMu.Lock()
	if d.routeEgressApplied == nil {
		d.routeEgressApplied = make(map[string]routeEgressApplied)
	}
	d.routeEgressApplied[nid] = routeEgressApplied{
		Sig: sig, IPv6Enabled: v6ok, Subnet: subnet,
		IPv4: append([]string(nil), mergedV4...), IPv6: append([]string(nil), mergedV6...),
	}
	_ = hadPrev
	d.routeEgressMu.Unlock()
	return nil
}

func cloneProtocolNodes(peers []protocol.Node) []protocol.Node {
	out := make([]protocol.Node, len(peers))
	copy(out, peers)
	for i := range out {
		out[i].AllowedIPs = append([]string(nil), out[i].AllowedIPs...)
	}
	return out
}

func mergeLearnedPeerRoutes(peers []protocol.Node, learned map[string][]string) []protocol.Node {
	if len(learned) == 0 {
		return peers
	}
	out := cloneProtocolNodes(peers)
	for i := range out {
		extra := learned[out[i].ID]
		if len(extra) == 0 {
			continue
		}
		out[i].AllowedIPs = mergeCIDRs(out[i].AllowedIPs, extra)
	}
	return out
}

func (d *Daemon) activeLearnedPrefixesLocked(nid string) map[string][]string {
	now := time.Now().Unix()
	byKey := d.learnedRoutePrefixes[nid]
	if len(byKey) == 0 {
		return nil
	}
	allowed := make(map[string]bool)
	for _, rule := range d.suffixRoutes[nid] {
		if !rule.Self && rule.Enabled {
			allowed[rule.TargetNodeID+"|"+rule.Domain] = true
		}
	}
	out := make(map[string][]string)
	for key, prefixes := range byKey {
		if !allowed[key] {
			delete(byKey, key)
			continue
		}
		parts := strings.SplitN(key, "|", 2)
		if len(parts) != 2 {
			delete(byKey, key)
			continue
		}
		target := parts[0]
		var keep []string
		for p, exp := range prefixes {
			if exp <= now {
				delete(prefixes, p)
				continue
			}
			keep = append(keep, p)
		}
		if len(prefixes) == 0 {
			delete(byKey, key)
			continue
		}
		out[target] = mergePrefixes(out[target], keep)
	}
	return out
}

func (d *Daemon) pruneLearnedRoutesLocked(nid string, rules []suffixRouteTarget) {
	allowed := make(map[string]bool)
	for _, rule := range rules {
		if !rule.Self && rule.Enabled {
			allowed[rule.TargetNodeID+"|"+rule.Domain] = true
		}
	}
	byKey := d.learnedRoutePrefixes[nid]
	for key := range byKey {
		if !allowed[key] {
			delete(byKey, key)
		}
	}
}

// installLearnedRoutePrefixes adds host routes learned from a target DNS
// answer and reapplies the WireGuard peer config before the DNS response is
// returned to the application.
func (d *Daemon) installLearnedRoutePrefixes(nid, targetID, domain string, prefixes []string) error {
	if len(prefixes) == 0 {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	rt := d.nets[nid]
	nc := d.cfg.Networks[nid]
	if rt == nil || rt.tun == nil || nc == nil {
		return errors.New("网络隧道未就绪")
	}
	allowed := false
	for _, rule := range d.suffixRoutes[nid] {
		if !rule.Self && rule.Enabled && rule.TargetNodeID == targetID && rule.Domain == domain {
			allowed = true
			break
		}
	}
	if !allowed {
		return nil
	}
	if d.learnedRoutePrefixes == nil {
		d.learnedRoutePrefixes = make(map[string]map[string]map[string]int64)
	}
	if d.learnedRoutePrefixes[nid] == nil {
		d.learnedRoutePrefixes[nid] = make(map[string]map[string]int64)
	}
	key := targetID + "|" + domain
	if d.learnedRoutePrefixes[nid][key] == nil {
		d.learnedRoutePrefixes[nid][key] = make(map[string]int64)
	}
	expiry := time.Now().Add(routeEgressDynamicTTL).Unix()
	for _, p := range prefixes {
		if p != "" {
			d.learnedRoutePrefixes[nid][key][p] = expiry
		}
	}
	base := d.plannedBasePeers[nid]
	if len(base) == 0 {
		return nil
	}
	peers := mergeLearnedPeerRoutes(cloneProtocolNodes(base), d.activeLearnedPrefixesLocked(nid))
	if err := rt.tun.ApplyPeers(peers, nc.Subnet, d.routeApplyFallback[nid]); err != nil {
		log.Printf("apply learned routes %s: %v", nid, err)
		return err
	}
	return nil
}
