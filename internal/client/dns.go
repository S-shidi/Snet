package client

import (
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
)

type dnsSetting struct {
	Domain string
	IP     string
	Iface  string
}

var dnsApplyMu sync.Mutex
var dnsApplied []dnsSetting

// syncDNSConfigs applies the current per-network .snet split-DNS settings and
// selective suffix-domain route resolvers. It is best-effort: a platform
// without a supported resolver manager keeps working, and the next
// peer/network change retries.
func (d *Daemon) syncDNSConfigs() {
	d.syncSuffixDNSServers()
	d.mu.Lock()
	settings := make([]dnsSetting, 0, len(d.cfg.Networks)+len(d.suffixRoutes))
	for nid, nc := range d.cfg.Networks {
		if nc == nil || !nc.Active || nc.DNSDomain == "" || nc.DNSIP == "" {
			continue
		}
		iface := ""
		if rt := d.nets[nid]; rt != nil && rt.tun != nil {
			iface = rt.tun.InterfaceName()
		}
		settings = append(settings, dnsSetting{Domain: strings.ToLower(nc.DNSDomain), IP: nc.DNSIP, Iface: iface})
	}
	for nid, rules := range d.suffixRoutes {
		rt := d.nets[nid]
		nc := d.cfg.Networks[nid]
		if rt == nil || rt.tun == nil || nc == nil || !nc.Active {
			continue
		}
		localDNS := strings.TrimSpace(rt.tun.ip)
		iface := rt.tun.InterfaceName()
		if localDNS == "" {
			continue
		}
		for _, rule := range rules {
			if rule.Self || !rule.Enabled || rule.TargetIP == "" {
				continue
			}
			settings = append(settings, dnsSetting{Domain: rule.Domain, IP: localDNS, Iface: iface})
		}
	}
	sigParts := make([]string, 0, len(settings))
	for _, s := range settings {
		sigParts = append(sigParts, s.Domain+"|"+s.IP+"|"+s.Iface)
	}
	sort.Strings(sigParts)
	sig := strings.Join(sigParts, ",")
	if sig == d.dnsSig {
		d.mu.Unlock()
		return
	}
	d.dnsSig = sig
	d.mu.Unlock()
	if err := applyDNSConfigs(settings); err != nil {
		log.Printf("dns config: %v", err)
	}
}

func validDNSDomain(domain string) bool {
	domain = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(domain)), ".")
	if domain == "" || len(domain) > 253 || !strings.Contains(domain, ".") {
		return false
	}
	for _, label := range strings.Split(domain, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, r := range label {
			if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
				return false
			}
		}
	}
	return domain != "localhost" && !strings.HasSuffix(domain, ".localhost")
}

func applyDNSConfigs(settings []dnsSetting) error {
	dnsApplyMu.Lock()
	defer dnsApplyMu.Unlock()
	switch runtime.GOOS {
	case "darwin":
		return applyDNSDarwin(settings)
	case "windows":
		return applyDNSWindows(settings)
	case "linux":
		return applyDNSLinux(settings)
	default:
		return nil
	}
}

func applyDNSDarwin(settings []dnsSetting) error {
	const dir = "/etc/resolver"
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	want := map[string]bool{}
	for _, s := range settings {
		if !validDNSDomain(s.Domain) || s.IP == "" {
			continue
		}
		path := filepath.Join(dir, s.Domain)
		content := "# Managed by Snet\nnameserver " + s.IP + "\nport 53\n"
		if err := os.WriteFile(path, []byte(content), 0644); err != nil {
			return err
		}
		want[path] = true
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		path := filepath.Join(dir, e.Name())
		if want[path] || e.IsDir() {
			continue
		}
		if b, err := os.ReadFile(path); err == nil && strings.Contains(string(b), "Managed by Snet") {
			_ = os.Remove(path)
		}
	}
	return nil
}

func applyDNSWindows(settings []dnsSetting) error {
	ps := `$ErrorActionPreference='Stop'; Get-DnsClientNrptRule | Where-Object { $_.DisplayName -like 'Snet - *' } | Remove-DnsClientNrptRule -Force;`
	for _, s := range settings {
		if !validDNSDomain(s.Domain) || s.IP == "" {
			continue
		}
		ps += " Add-DnsClientNrptRule -Namespace '." + s.Domain + "' -NameServers '" + s.IP + "' -DisplayName 'Snet - " + s.Domain + "' | Out-Null;"
	}
	return exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", ps).Run()
}

func applyDNSLinux(settings []dnsSetting) error {
	// Group settings per interface: resolvectl replaces the complete DNS
	// server and routing-domain list on each call, so multiple suffix domains
	// must be applied together.
	byIface := make(map[string][]dnsSetting)
	newIfaces := make(map[string]bool)
	for _, s := range settings {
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
			d := "~" + s.Domain
			if !seenDomain[d] {
				seenDomain[d] = true
				domains = append(domains, d)
			}
		}
		sort.Strings(ips)
		sort.Strings(domains)
		args := append([]string{"dns", iface}, ips...)
		_ = exec.Command("resolvectl", args...).Run()
		args = append([]string{"domain", iface}, domains...)
		_ = exec.Command("resolvectl", args...).Run()
	}
	dnsApplied = append([]dnsSetting(nil), settings...)
	return nil
}
