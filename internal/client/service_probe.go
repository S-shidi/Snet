package client

import (
	"context"
	"errors"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ServiceProbeTarget is one quick-service target to test over the local tunnel.
type ServiceProbeTarget struct {
	IP   string `json:"ip"`
	Port int    `json:"port"`
}

// ServiceProbeResult reports whether a TCP connection to target IP:port could
// be established. Code is a stable reason category for the UI.
type ServiceProbeResult struct {
	IP    string `json:"ip"`
	Port  int    `json:"port"`
	OK    bool   `json:"ok"`
	Code  string `json:"code,omitempty"`
	Error string `json:"error,omitempty"`
}

type serviceProbeCacheEntry struct {
	ok      bool
	code    string
	errText string
	at      time.Time
}

const (
	serviceProbeCacheTTL    = 5 * time.Second
	serviceProbeDialTimeout = 1500 * time.Millisecond
	serviceProbeMaxTargets  = 64
	serviceProbeConcurrency = 8
)

func classifyServiceProbeError(err error) (string, string) {
	if err == nil {
		return "", ""
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return "timeout", err.Error()
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return "timeout", err.Error()
	}
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "connection refused"):
		return "refused", err.Error()
	case strings.Contains(msg, "timeout"), strings.Contains(msg, "deadline exceeded"):
		return "timeout", err.Error()
	case strings.Contains(msg, "no route to host"), strings.Contains(msg, "network is unreachable"),
		strings.Contains(msg, "host is unreachable"), strings.Contains(msg, "unreachable"):
		return "unreachable", err.Error()
	default:
		return "failed", err.Error()
	}
}

// ProbeServices performs bounded, concurrent TCP probes for quick-service
// targets, caching results for a few seconds so UI refreshes do not generate
// repeated connections.
func (d *Daemon) ProbeServices(ctx context.Context, targets []ServiceProbeTarget, force ...bool) []ServiceProbeResult {
	forceRefresh := len(force) > 0 && force[0]
	if len(targets) > serviceProbeMaxTargets {
		targets = targets[:serviceProbeMaxTargets]
	}
	results := make([]ServiceProbeResult, len(targets))
	type pendingProbe struct {
		idx  int
		key  string
		ip   string
		port int
	}
	pending := make([]pendingProbe, 0, len(targets))
	now := time.Now()
	d.serviceProbeMu.Lock()
	if d.serviceProbeCache == nil {
		d.serviceProbeCache = make(map[string]serviceProbeCacheEntry)
	}
	for i, target := range targets {
		ip := strings.TrimSpace(target.IP)
		port := target.Port
		results[i] = ServiceProbeResult{IP: ip, Port: port}
		if net.ParseIP(ip) == nil || port < 1 || port > 65535 {
			results[i].Code = "invalid"
			results[i].Error = "目标地址或端口无效"
			continue
		}
		key := net.JoinHostPort(ip, strconv.Itoa(port))
		if !forceRefresh {
			if cached, ok := d.serviceProbeCache[key]; ok && now.Sub(cached.at) <= serviceProbeCacheTTL {
				results[i].OK = cached.ok
				results[i].Code = cached.code
				results[i].Error = cached.errText
				continue
			}
		}
		pending = append(pending, pendingProbe{idx: i, key: key, ip: ip, port: port})
	}
	d.serviceProbeMu.Unlock()

	if len(pending) == 0 {
		return results
	}
	probeCtx, cancel := context.WithTimeout(ctx, serviceProbeDialTimeout+time.Second)
	defer cancel()
	jobs := make(chan pendingProbe)
	var wg sync.WaitGroup
	workers := serviceProbeConcurrency
	if workers > len(pending) {
		workers = len(pending)
	}
	var mu sync.Mutex
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-probeCtx.Done():
					return
				case job, ok := <-jobs:
					if !ok {
						return
					}
					dialer := &net.Dialer{Timeout: serviceProbeDialTimeout}
					conn, err := dialer.DialContext(probeCtx, "tcp", net.JoinHostPort(job.ip, strconv.Itoa(job.port)))
					res := ServiceProbeResult{IP: job.ip, Port: job.port}
					if err == nil {
						_ = conn.Close()
						res.OK = true
					} else {
						res.Code, res.Error = classifyServiceProbeError(err)
					}
					mu.Lock()
					results[job.idx] = res
					if probeCtx.Err() == nil && ctx.Err() == nil {
						d.serviceProbeMu.Lock()
						d.serviceProbeCache[job.key] = serviceProbeCacheEntry{
							ok: res.OK, code: res.Code, errText: res.Error, at: time.Now(),
						}
						d.serviceProbeMu.Unlock()
					}
					mu.Unlock()
				}
			}
		}()
	}
sendLoop:
	for _, job := range pending {
		select {
		case <-probeCtx.Done():
			break sendLoop
		case jobs <- job:
		}
	}
	close(jobs)
	wg.Wait()
	return results
}
