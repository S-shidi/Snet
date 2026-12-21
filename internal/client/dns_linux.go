//go:build linux

package client

import (
	"encoding/binary"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

const (
	linuxDNSManagedMarker = "# Managed by Snet"
	linuxDNSOrigPrefix    = "# Snet-orig: "
)

var (
	linuxResolvConfPath   = "/etc/resolv.conf"
	linuxResolvBackupPath = "/run/snet-resolv.conf.orig"
	linuxDNSStubHost      = "127.0.0.153"
	linuxDNSStubPort      = 53
	linuxLookPath         = exec.LookPath
	linuxForwardDNS       = forwardDNSQuery
	linuxSplitMu          sync.Mutex
	linuxSplitState       *linuxSplitDNS
)

type linuxSplitDNS struct {
	mu        sync.RWMutex
	rules     []dnsSetting
	upstreams []string
	udp       *net.UDPConn
	tcp       net.Listener
	addr      string
}

func applyDNSLinux(settings []dnsSetting) error {
	if err := applyDNSResolvectl(settings); err == nil {
		return stopLinuxSplitDNS()
	}
	return applyLinuxSplitDNS(settings)
}

func applyDNSResolvectl(settings []dnsSetting) error {
	if _, err := linuxLookPath("resolvectl"); err != nil {
		return err
	}
	// Group settings per interface: resolvectl replaces the complete DNS
	// server and routing-domain list on each call, so multiple suffix domains
	// must be applied together.
	byIface := make(map[string][]dnsSetting)
	newIfaces := make(map[string]bool)
	for _, s := range settings {
		if s.Exact {
			continue
		}
		if !validDNSDomain(s.Domain) || s.IP == "" || s.Iface == "" {
			continue
		}
		byIface[s.Iface] = append(byIface[s.Iface], s)
		newIfaces[s.Iface] = true
	}
	for _, old := range dnsApplied {
		if old.Iface != "" && !newIfaces[old.Iface] {
			_ = exec.Command("resolvectl", "revert", old.Iface).Run()
		}
	}
	for iface, list := range byIface {
		seenIP := map[string]bool{}
		var ips []string
		seenDomain := map[string]bool{}
		var domains []string
		for _, s := range list {
			if !seenIP[s.IP] {
				seenIP[s.IP] = true
				ips = append(ips, s.IP)
			}
			d := "~" + strings.ToLower(strings.TrimSuffix(strings.TrimSpace(s.Domain), "."))
			if !seenDomain[d] {
				seenDomain[d] = true
				domains = append(domains, d)
			}
		}
		sort.Strings(ips)
		sort.Strings(domains)
		args := append([]string{"dns", iface}, ips...)
		if out, err := exec.Command("resolvectl", args...).CombinedOutput(); err != nil {
			return fmt.Errorf("resolvectl dns %s: %w: %s", iface, err, strings.TrimSpace(string(out)))
		}
		args = append([]string{"domain", iface}, domains...)
		if out, err := exec.Command("resolvectl", args...).CombinedOutput(); err != nil {
			return fmt.Errorf("resolvectl domain %s: %w: %s", iface, err, strings.TrimSpace(string(out)))
		}
	}
	dnsApplied = append([]dnsSetting(nil), settings...)
	return nil
}

func applyLinuxSplitDNS(settings []dnsSetting) error {
	linuxSplitMu.Lock()
	defer linuxSplitMu.Unlock()

	rules := make([]dnsSetting, 0, len(settings))
	for _, s := range settings {
		domain := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(s.Domain)), ".")
		ip := strings.TrimSpace(s.IP)
		if domain == "" || net.ParseIP(ip) == nil {
			continue
		}
		s.Domain = domain
		s.IP = ip
		rules = append(rules, s)
	}
	if len(rules) == 0 {
		return stopLinuxSplitDNSLocked()
	}

	fi, err := os.Lstat(linuxResolvConfPath)
	if err != nil {
		return fmt.Errorf("inspect %s: %w", linuxResolvConfPath, err)
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%s is a symlink and resolvectl is unavailable; refusing to replace it", linuxResolvConfPath)
	}
	current, err := os.ReadFile(linuxResolvConfPath)
	if err != nil {
		return fmt.Errorf("read %s: %w", linuxResolvConfPath, err)
	}
	managed := strings.Contains(string(current), linuxDNSManagedMarker)
	var original []byte
	if managed {
		original, _ = os.ReadFile(linuxResolvBackupPath)
		if len(original) == 0 {
			original = extractEmbeddedOriginal(current)
		}
	} else {
		original = current
		if err := os.MkdirAll(filepath.Dir(linuxResolvBackupPath), 0755); err != nil {
			return err
		}
		if err := os.WriteFile(linuxResolvBackupPath, current, 0600); err != nil {
			return fmt.Errorf("backup %s: %w", linuxResolvConfPath, err)
		}
	}
	if len(original) == 0 {
		return fmt.Errorf("original %s is empty; cannot build upstream DNS list", linuxResolvConfPath)
	}
	upstreams, directives := parseLinuxResolv(original)

	addr := net.JoinHostPort(linuxDNSStubHost, strconv.Itoa(linuxDNSStubPort))
	state := linuxSplitState
	if state != nil && state.addr != addr {
		if err := stopLinuxSplitDNSLocked(); err != nil {
			return err
		}
		state = nil
	}
	if state == nil {
		state, err = startLinuxSplitDNS(addr, rules, upstreams)
		if err != nil {
			return err
		}
		linuxSplitState = state
	} else {
		state.setConfig(rules, upstreams)
	}

	var b strings.Builder
	b.WriteString(linuxDNSManagedMarker)
	b.WriteByte('\n')
	for _, line := range splitResolvLines(original) {
		b.WriteString(linuxDNSOrigPrefix)
		b.WriteString(line)
		b.WriteByte('\n')
	}
	fmt.Fprintf(&b, "nameserver %s\n", linuxDNSStubHost)
	for _, line := range directives {
		b.WriteString(line)
		b.WriteByte('\n')
	}
	if err := os.WriteFile(linuxResolvConfPath, []byte(b.String()), fi.Mode().Perm()); err != nil {
		return fmt.Errorf("write %s: %w", linuxResolvConfPath, err)
	}
	return nil
}

func stopLinuxSplitDNS() error {
	linuxSplitMu.Lock()
	defer linuxSplitMu.Unlock()
	return stopLinuxSplitDNSLocked()
}

func stopLinuxSplitDNSLocked() error {
	if linuxSplitState != nil {
		linuxSplitState.close()
		linuxSplitState = nil
	}
	fi, err := os.Lstat(linuxResolvConfPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return nil
	}
	current, err := os.ReadFile(linuxResolvConfPath)
	if err != nil {
		return err
	}
	if !strings.Contains(string(current), linuxDNSManagedMarker) {
		_ = os.Remove(linuxResolvBackupPath)
		return nil
	}
	original, err := os.ReadFile(linuxResolvBackupPath)
	if err != nil || len(original) == 0 {
		original = extractEmbeddedOriginal(current)
	}
	if len(original) == 0 {
		return fmt.Errorf("cannot restore %s: original content is missing", linuxResolvConfPath)
	}
	if err := os.WriteFile(linuxResolvConfPath, original, fi.Mode().Perm()); err != nil {
		return fmt.Errorf("restore %s: %w", linuxResolvConfPath, err)
	}
	_ = os.Remove(linuxResolvBackupPath)
	return nil
}

func restoreLinuxDNS() {
	if err := stopLinuxSplitDNS(); err != nil {
		log.Printf("dns config restore: %v", err)
	}
}

func parseLinuxResolv(data []byte) (upstreams []string, directives []string) {
	seen := map[string]bool{}
	for _, raw := range splitResolvLines(data) {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		switch strings.ToLower(fields[0]) {
		case "nameserver":
			if len(fields) < 2 {
				continue
			}
			ip := net.ParseIP(fields[1])
			if ip == nil || ip.IsLoopback() || ip.IsUnspecified() || seen[fields[1]] {
				continue
			}
			seen[fields[1]] = true
			upstreams = append(upstreams, fields[1])
		case "search", "domain", "options", "sortlist":
			directives = append(directives, line)
		}
	}
	if len(upstreams) > 4 {
		upstreams = upstreams[:4]
	}
	return upstreams, directives
}

func splitResolvLines(data []byte) []string {
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	text = strings.TrimSuffix(text, "\n")
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}

func extractEmbeddedOriginal(data []byte) []byte {
	var lines []string
	for _, line := range splitResolvLines(data) {
		if strings.HasPrefix(line, linuxDNSOrigPrefix) {
			lines = append(lines, strings.TrimPrefix(line, linuxDNSOrigPrefix))
		}
	}
	if len(lines) == 0 {
		return nil
	}
	return []byte(strings.Join(lines, "\n") + "\n")
}

func startLinuxSplitDNS(addr string, rules []dnsSetting, upstreams []string) (*linuxSplitDNS, error) {
	udpAddr, err := net.ResolveUDPAddr("udp4", addr)
	if err != nil {
		return nil, err
	}
	udp, err := net.ListenUDP("udp4", udpAddr)
	if err != nil {
		return nil, fmt.Errorf("listen local split dns udp %s: %w", addr, err)
	}
	actual := udp.LocalAddr().String()
	tcp, err := net.Listen("tcp4", actual)
	if err != nil {
		_ = udp.Close()
		return nil, fmt.Errorf("listen local split dns tcp %s: %w", actual, err)
	}
	s := &linuxSplitDNS{
		rules:     append([]dnsSetting(nil), rules...),
		upstreams: append([]string(nil), upstreams...),
		udp:       udp,
		tcp:       tcp,
		addr:      actual,
	}
	go s.serveUDP()
	go s.serveTCP()
	return s, nil
}

func (s *linuxSplitDNS) setConfig(rules []dnsSetting, upstreams []string) {
	s.mu.Lock()
	s.rules = append([]dnsSetting(nil), rules...)
	s.upstreams = append([]string(nil), upstreams...)
	s.mu.Unlock()
}

func (s *linuxSplitDNS) close() {
	if s == nil {
		return
	}
	if s.udp != nil {
		_ = s.udp.Close()
	}
	if s.tcp != nil {
		_ = s.tcp.Close()
	}
}

func (s *linuxSplitDNS) serveUDP() {
	buf := make([]byte, suffixDNSMaxQueryBytes)
	for {
		n, addr, err := s.udp.ReadFromUDP(buf)
		if err != nil {
			return
		}
		query := append([]byte(nil), buf[:n]...)
		go func() {
			if resp := s.handle(query, false); len(resp) > 0 {
				_, _ = s.udp.WriteToUDP(resp, addr)
			}
		}()
	}
}

func (s *linuxSplitDNS) serveTCP() {
	for {
		conn, err := s.tcp.Accept()
		if err != nil {
			return
		}
		go func(c net.Conn) {
			defer c.Close()
			_ = c.SetDeadline(time.Now().Add(8 * time.Second))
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
			resp := s.handle(query, true)
			if len(resp) == 0 {
				return
			}
			binary.BigEndian.PutUint16(hdr[:], uint16(len(resp)))
			_, _ = c.Write(append(hdr[:], resp...))
		}(conn)
	}
}

func (s *linuxSplitDNS) handle(query []byte, tcp bool) []byte {
	info, err := parseDNSQuery(query)
	if err != nil {
		return buildDNSResponse(0, nil, dnsmessage.RCodeFormatError, nil)
	}
	s.mu.RLock()
	rules := append([]dnsSetting(nil), s.rules...)
	upstreams := append([]string(nil), s.upstreams...)
	s.mu.RUnlock()

	if target := matchLinuxSplitRule(rules, info.host); target != "" {
		resp, err := linuxForwardDNS(query, target, tcp)
		if err != nil {
			return dnsFailureResponse(info, dnsmessage.RCodeServerFailure)
		}
		return resp
	}
	for _, upstream := range upstreams {
		resp, err := linuxForwardDNS(query, upstream, tcp)
		if err == nil {
			return resp
		}
	}
	return dnsFailureResponse(info, dnsmessage.RCodeServerFailure)
}

func matchLinuxSplitRule(rules []dnsSetting, host string) string {
	host = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	best := ""
	bestScore := -1
	for _, r := range rules {
		domain := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(r.Domain)), ".")
		if domain == "" || r.IP == "" {
			continue
		}
		matched := false
		score := len(domain)
		if r.Exact {
			matched = host == domain
			score += 10000
		} else {
			matched = host == domain || strings.HasSuffix(host, "."+domain)
		}
		if matched && score > bestScore {
			best = r.IP
			bestScore = score
		}
	}
	return best
}
