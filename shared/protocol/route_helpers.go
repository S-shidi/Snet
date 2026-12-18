package protocol

import (
	"errors"
	"net"
	"net/url"
	"strings"
)

// NormalizeRouteDomain accepts a hostname or URL and returns the normalized
// lowercase DNS name. Only the hostname is meaningful: scheme, port, path,
// query and fragment are ignored. Wildcards and IP literals are rejected.
func NormalizeRouteDomain(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", errors.New("请输入域名或网址")
	}
	if strings.ContainsAny(s, "*\\") {
		return "", errors.New("域名不能包含通配符")
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		u, err = url.Parse("https://" + s)
	}
	if err != nil || u.Host == "" {
		return "", errors.New("无效的域名或网址")
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "" {
		return "", errors.New("无效的域名或网址")
	}
	if ip := net.ParseIP(host); ip != nil {
		return "", errors.New("请输入域名，不要输入 IP 地址")
	}
	if len(host) > 253 || !strings.Contains(host, ".") {
		return "", errors.New("请输入有效的域名，例如 example.com")
	}
	for _, label := range strings.Split(host, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return "", errors.New("域名格式无效")
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' {
				continue
			}
			return "", errors.New("域名仅支持字母、数字和连字符")
		}
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return "", errors.New("不支持 localhost")
	}
	return host, nil
}

// NormalizePublicRoutePrefix validates a prefix resolved for a domain egress
// rule. Only a public global-unicast IPv4 /32 or IPv6 /128 is accepted.
func NormalizePublicRoutePrefix(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", errors.New("空目标地址")
	}
	if !strings.Contains(s, "/") {
		if strings.Contains(s, ":") {
			s += "/128"
		} else {
			s += "/32"
		}
	}
	ip, ipnet, err := net.ParseCIDR(s)
	if err != nil {
		return "", errors.New("无效的目标地址")
	}
	ones, bits := ipnet.Mask.Size()
	if bits == 32 {
		if ones != 32 {
			return "", errors.New("域名出口 IPv4 仅支持 /32")
		}
	} else if bits == 128 {
		if ones != 128 {
			return "", errors.New("域名出口 IPv6 仅支持 /128")
		}
	} else {
		return "", errors.New("无效的目标地址")
	}
	ip = ip.Mask(ipnet.Mask)
	if !isPublicRouteIP(ip) {
		return "", errors.New("目标必须是公网地址")
	}
	return ip.String() + "/" + map[bool]string{true: "32", false: "128"}[bits == 32], nil
}

func isPublicRouteIP(ip net.IP) bool {
	if ip == nil || ip.IsUnspecified() || ip.IsLoopback() || ip.IsMulticast() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsPrivate() || !ip.IsGlobalUnicast() {
		return false
	}
	if v4 := ip.To4(); v4 != nil {
		// 100.64.0.0/10 CGNAT is shared, not public internet.
		if v4[0] == 100 && v4[1] >= 64 && v4[1] <= 127 {
			return false
		}
		return true
	}
	// Documentation prefixes are not usable public destinations.
	if len(ip) == net.IPv6len && ip[0] == 0x20 && ip[1] == 0x01 && ip[2] == 0x0d && ip[3] == 0xb8 {
		return false
	}
	return true
}

// EffectivePrefixes returns the concrete CIDRs a route injects into
// WireGuard/routing: the static CIDR or, for a domain rule, the target's
// resolved public IPv4/IPv6 prefixes.
func (r Route) EffectivePrefixes() []string {
	if r.Domain != "" {
		out := make([]string, 0, len(r.ResolvedIPv4)+len(r.ResolvedIPv6))
		out = append(out, r.ResolvedIPv4...)
		out = append(out, r.ResolvedIPv6...)
		return out
	}
	if r.CIDR != "" {
		return []string{r.CIDR}
	}
	return nil
}

// DomainRouteMatches reports whether host is covered by a domain route. Exact
// rules match only the normalized hostname; IncludeSubdomains rules also match
// any descendant label boundary (api.example.com, a.b.example.com) but never a
// lookalike suffix (notexample.com).
func DomainRouteMatches(base string, includeSubdomains bool, host string) bool {
	base = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(base)), ".")
	host = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	if base == "" || host == "" {
		return false
	}
	if host == base {
		return true
	}
	return includeSubdomains && strings.HasSuffix(host, "."+base)
}
