package client

import (
	"errors"
	"fmt"
	"log"
	"net"
	"strings"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

const (
	hubDNSProbeTTL    = 30 * time.Second
	hubDNSProbeWindow = 4 * time.Second
)

type hubDNSProbeResult struct {
	IP        string
	Domain    string
	Ready     bool
	Error     string
	CheckedAt int64
	ProbedAt  time.Time
}

// hubDNSProbeAddress is a seam for tests. It sends one DNS query to ip:53 and
// treats any valid DNS response as proof that the Hub resolver is reachable.
var hubDNSProbeAddress = probeHubDNSAddress

func probeHubDNSAddress(ip, domain string) error {
	ip = strings.TrimSpace(ip)
	domain = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(domain)), ".")
	if ip == "" || domain == "" {
		return errors.New("缺少 Hub DNS 地址或域名")
	}
	name, err := dnsmessage.NewName("probe." + domain + ".")
	if err != nil {
		return fmt.Errorf("构造 DNS 查询失败: %w", err)
	}
	msg := dnsmessage.Message{
		Header: dnsmessage.Header{
			ID:               uint16(time.Now().UnixNano()),
			RecursionDesired: true,
		},
		Questions: []dnsmessage.Question{{
			Name:  name,
			Type:  dnsmessage.TypeA,
			Class: dnsmessage.ClassINET,
		}},
	}
	packet, err := msg.Pack()
	if err != nil {
		return fmt.Errorf("构造 DNS 查询失败: %w", err)
	}
	conn, err := net.DialTimeout("udp4", net.JoinHostPort(ip, "53"), 2*time.Second)
	if err != nil {
		if isDNSRefused(err) {
			return errors.New("DNS 服务拒绝连接")
		}
		return fmt.Errorf("连接 Hub DNS 失败: %v", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(hubDNSProbeWindow))
	if _, err := conn.Write(packet); err != nil {
		if isDNSRefused(err) {
			return errors.New("DNS 服务拒绝连接")
		}
		return fmt.Errorf("发送 DNS 查询失败: %v", err)
	}
	buf := make([]byte, 4096)
	n, err := conn.Read(buf)
	if err != nil {
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			return errors.New("DNS 查询超时")
		}
		if isDNSRefused(err) {
			return errors.New("DNS 服务拒绝连接")
		}
		return fmt.Errorf("DNS 查询失败: %v", err)
	}
	var reply dnsmessage.Message
	if err := reply.Unpack(buf[:n]); err != nil {
		return errors.New("DNS 响应无效")
	}
	return nil
}

func isDNSRefused(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "refused")
}

// hubDNSStatusLocked returns the probe snapshot for a network and schedules a
// refresh when the cached result is missing, stale, or for another resolver.
// Callers must hold d.mu.
func (d *Daemon) hubDNSStatusLocked(nid, ip, domain string) (ready bool, errText string, checkedAt int64, known, probing bool) {
	d.hubDNSProbeMu.Lock()
	defer d.hubDNSProbeMu.Unlock()
	if d.hubDNSProbes == nil {
		d.hubDNSProbes = make(map[string]*hubDNSProbeResult)
	}
	if d.hubDNSProbeRunning == nil {
		d.hubDNSProbeRunning = make(map[string]bool)
	}
	res := d.hubDNSProbes[nid]
	if res != nil && res.IP == ip && res.Domain == domain {
		ready, errText, checkedAt, known = res.Ready, res.Error, res.CheckedAt, true
	}
	need := res == nil || res.IP != ip || res.Domain != domain || time.Since(res.ProbedAt) >= hubDNSProbeTTL
	if need && !d.hubDNSProbeRunning[nid] {
		d.hubDNSProbeRunning[nid] = true
		probing = true
		go d.runHubDNSProbe(nid, ip, domain)
	} else if need {
		probing = true
	}
	return ready, errText, checkedAt, known, probing
}

// probeHubDNSNow performs the probe synchronously. It is used by diagnostics
// so uploaded output always includes a current result.
func (d *Daemon) probeHubDNSNow(nid, ip, domain string) {
	if strings.TrimSpace(ip) == "" || strings.TrimSpace(domain) == "" {
		return
	}
	d.hubDNSProbeMu.Lock()
	if d.hubDNSProbes == nil {
		d.hubDNSProbes = make(map[string]*hubDNSProbeResult)
	}
	if d.hubDNSProbeRunning == nil {
		d.hubDNSProbeRunning = make(map[string]bool)
	}
	if d.hubDNSProbeRunning[nid] {
		d.hubDNSProbeMu.Unlock()
		return
	}
	d.hubDNSProbeRunning[nid] = true
	d.hubDNSProbeMu.Unlock()
	d.runHubDNSProbe(nid, ip, domain)
}

func (d *Daemon) runHubDNSProbe(nid, ip, domain string) {
	probeErr := hubDNSProbeAddress(ip, domain)
	now := time.Now()
	d.hubDNSProbeMu.Lock()
	if d.hubDNSProbes == nil {
		d.hubDNSProbes = make(map[string]*hubDNSProbeResult)
	}
	prev := d.hubDNSProbes[nid]
	next := &hubDNSProbeResult{
		IP: ip, Domain: domain, Ready: probeErr == nil, CheckedAt: now.Unix(), ProbedAt: now,
	}
	if probeErr != nil {
		next.Error = probeErr.Error()
	}
	d.hubDNSProbes[nid] = next
	delete(d.hubDNSProbeRunning, nid)
	d.hubDNSProbeMu.Unlock()

	changed := prev == nil || prev.IP != ip || prev.Domain != domain || prev.Ready != next.Ready || prev.Error != next.Error
	if changed {
		if next.Ready {
			log.Printf("network %s: Hub DNS %s:53 reachable (zone %s); .snet resolution available", nid, ip, domain)
		} else {
			log.Printf("network %s: Hub DNS %s:53 unreachable (%s); .snet names cannot resolve, IP access is unaffected", nid, ip, next.Error)
		}
	}
}

// dnsDiagnosticSummary returns a single current line for uploaded diagnostics.
func (d *Daemon) dnsDiagnosticSummary(nid string) string {
	d.mu.Lock()
	nc := d.cfg.Networks[nid]
	var domain, ip string
	active := false
	serverErr := ""
	if nc != nil {
		domain, ip, active = nc.DNSDomain, nc.DNSIP, nc.Active
	}
	if snap, ok := d.peerSnapshots[nid]; ok {
		serverErr = strings.TrimSpace(snap.resp.DNSError)
	}
	d.mu.Unlock()
	if nc == nil || strings.TrimSpace(domain) == "" {
		return ""
	}
	if strings.TrimSpace(ip) == "" {
		if serverErr == "" {
			serverErr = "服务端未下发 Hub DNS 地址"
		}
		return fmt.Sprintf("hub-dns-check: network=%s domain=%s reachable=false error=%q serverError=%q", nid, domain, "Hub DNS 地址不可用", serverErr)
	}
	if active {
		d.probeHubDNSNow(nid, ip, domain)
	}
	d.hubDNSProbeMu.Lock()
	res := d.hubDNSProbes[nid]
	var copyRes hubDNSProbeResult
	known := false
	if res != nil && res.IP == ip {
		copyRes = *res
		known = true
	}
	d.hubDNSProbeMu.Unlock()
	if !known {
		return fmt.Sprintf("hub-dns-check: network=%s domain=%s server=%s reachable=unknown error=%q", nid, domain, ip, "尚未完成探测")
	}
	return fmt.Sprintf("hub-dns-check: network=%s domain=%s server=%s reachable=%t checkedAt=%d error=%q serverError=%q", nid, domain, ip, copyRes.Ready, copyRes.CheckedAt, copyRes.Error, serverErr)
}
