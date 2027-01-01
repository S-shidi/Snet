package client

import (
	"fmt"
	"io"
	"log"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/S-shidi/snet/shared/protocol"
)

// sshGateway exposes the local sshd to active Snet peers. It binds only a
// dedicated Snet-side port (default 2222) and rejects connections whose source
// address is not an active member virtual IP, so sshd does not need to listen
// on the overlay interface or expose itself to the physical LAN.
type sshGateway struct {
	mu          sync.Mutex
	d           *Daemon
	ln          net.Listener
	port        int
	running     bool
	lastErr     string
	lastHint    string
	lastCommand string
	stopOnce    sync.Once
	stopCh      chan struct{}
	doneCh      chan struct{}
}

func newSSHGateway(d *Daemon) *sshGateway {
	return &sshGateway{d: d}
}

func (g *sshGateway) apply(cfg RemoteSSHConfig) {
	g.stop()
	if !cfg.Enabled {
		g.mu.Lock()
		g.lastErr = ""
		g.lastHint = ""
		g.lastCommand = ""
		g.mu.Unlock()
		return
	}
	localPort := cfg.EffectiveLocalPort()
	gatewayPort := cfg.EffectiveGatewayPort()
	if err := probeLocalSSHD(localPort); err != nil {
		log.Printf("ssh gateway: local sshd probe port=%d failed: %v", localPort, err)
		failure := platformLocalSSHDFailure(localPort)
		g.mu.Lock()
		g.port = 0
		g.running = false
		g.lastErr = failure.Problem
		g.lastHint = failure.Hint
		g.lastCommand = failure.Command
		g.mu.Unlock()
		return
	}
	ln, err := net.Listen("tcp", "0.0.0.0:"+strconv.Itoa(gatewayPort))
	if err != nil {
		log.Printf("ssh gateway: listen port=%d failed: %v", gatewayPort, err)
		g.mu.Lock()
		g.port = 0
		g.running = false
		g.lastErr = fmt.Sprintf("SSH 网关监听端口 %d 启动失败", gatewayPort)
		g.lastHint = "请检查端口是否被占用，或修改「Snet 网关端口」后重试。"
		g.lastCommand = ""
		g.mu.Unlock()
		return
	}
	stopCh := make(chan struct{})
	doneCh := make(chan struct{})
	g.mu.Lock()
	g.ln = ln
	g.port = gatewayPort
	g.running = true
	g.lastErr = ""
	g.lastHint = ""
	g.lastCommand = ""
	g.stopCh = stopCh
	g.doneCh = doneCh
	g.stopOnce = sync.Once{}
	g.mu.Unlock()
	log.Printf("SSH gateway listening on :%d -> 127.0.0.1:%d", gatewayPort, localPort)
	go g.acceptLoop(ln, localPort, stopCh, doneCh)
}

func (g *sshGateway) stop() {
	g.mu.Lock()
	ln := g.ln
	stopCh := g.stopCh
	doneCh := g.doneCh
	g.ln = nil
	g.running = false
	g.port = 0
	g.stopCh = nil
	g.doneCh = nil
	g.mu.Unlock()
	if stopCh != nil {
		g.stopOnce.Do(func() { close(stopCh) })
	}
	if ln != nil {
		_ = ln.Close()
	}
	if doneCh != nil {
		select {
		case <-doneCh:
		case <-time.After(2 * time.Second):
		}
	}
}

func (g *sshGateway) acceptLoop(ln net.Listener, localPort int, stopCh <-chan struct{}, doneCh chan<- struct{}) {
	defer close(doneCh)
	for {
		conn, err := ln.Accept()
		if err != nil {
			select {
			case <-stopCh:
				return
			default:
				if ne, ok := err.(net.Error); ok && ne.Temporary() {
					time.Sleep(50 * time.Millisecond)
					continue
				}
				return
			}
		}
		go g.handleConn(conn, localPort)
	}
}

func (g *sshGateway) handleConn(conn net.Conn, localPort int) {
	defer conn.Close()
	host, _, err := net.SplitHostPort(conn.RemoteAddr().String())
	if err != nil {
		return
	}
	src := net.ParseIP(host)
	if !g.d.sshSourceAllowed(src) {
		return
	}
	local, err := dialLocalSSHD(localPort, 3*time.Second)
	if err != nil {
		return
	}
	defer local.Close()
	done := make(chan struct{}, 2)
	copyHalf := func(dst, src net.Conn) {
		_, _ = io.Copy(dst, src)
		if cw, ok := dst.(interface{ CloseWrite() error }); ok {
			_ = cw.CloseWrite()
		}
		done <- struct{}{}
	}
	go copyHalf(local, conn)
	go copyHalf(conn, local)
	<-done
	<-done
}

func (g *sshGateway) state() (running bool, port int, errMsg, errHint, errCommand string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.running, g.port, g.lastErr, g.lastHint, g.lastCommand
}

// localSSHDFailure is the concise, user-facing problem + solution pair for a
// failed local sshd probe. Raw dial errors are logged, not shown in the UI.
type localSSHDFailure struct {
	Problem string
	Hint    string
	Command string
}

func localSSHDFailureFor(port int) string {
	failure := platformLocalSSHDFailure(port)
	if failure.Hint == "" {
		return failure.Problem
	}
	return failure.Problem + "；" + failure.Hint
}

func (g *sshGateway) capabilityPort() (int, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.running || g.port <= 0 {
		return 0, false
	}
	return g.port, true
}

// dialLocalSSHD connects to the local sshd, preferring IPv4 loopback and
// falling back to IPv6 loopback (some hosts only bind ::1).
func dialLocalSSHD(port int, timeout time.Duration) (net.Conn, error) {
	portStr := strconv.Itoa(port)
	conn, v4err := net.DialTimeout("tcp4", net.JoinHostPort("127.0.0.1", portStr), timeout)
	if v4err == nil {
		return conn, nil
	}
	conn, v6err := net.DialTimeout("tcp6", net.JoinHostPort("::1", portStr), timeout)
	if v6err == nil {
		return conn, nil
	}
	return nil, fmt.Errorf("127.0.0.1:%d 连接失败（%v）；[::1]:%d 连接失败（%v）", port, v4err, port, v6err)
}

func probeLocalSSHD(port int) error {
	conn, err := dialLocalSSHD(port, 800*time.Millisecond)
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(800 * time.Millisecond))
	buf := make([]byte, 64)
	n, err := conn.Read(buf)
	if err != nil {
		return err
	}
	if !strings.HasPrefix(string(buf[:n]), "SSH-") {
		return fmt.Errorf("端口返回的不是 SSH 服务")
	}
	return nil
}

func (d *Daemon) sshSourceAllowed(ip net.IP) bool {
	if ip == nil || ip.IsLoopback() || ip.IsUnspecified() {
		return false
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	for nid, nc := range d.cfg.Networks {
		if nc == nil || !nc.Active {
			continue
		}
		if d.nets[nid] == nil {
			continue
		}
		_, cidr, err := net.ParseCIDR(nc.Subnet)
		if err != nil || !cidr.Contains(ip) {
			continue
		}
		if self := net.ParseIP(nc.IP); self != nil && self.Equal(ip) {
			continue
		}
		return true
	}
	return false
}

func (d *Daemon) capabilities() []string {
	caps := ClientCapabilities()
	if d.sshGateway != nil {
		if port, ok := d.sshGateway.capabilityPort(); ok {
			caps = append(caps, protocol.SSHCapability(port))
		}
	}
	return caps
}

func (d *Daemon) applySSHGateway() {
	if d.sshGateway == nil {
		return
	}
	d.mu.RLock()
	cfg := d.cfg.RemoteSSH
	d.mu.RUnlock()
	d.sshGateway.apply(cfg)
}

func (d *Daemon) publishDeviceProfileAsync() {
	d.mu.RLock()
	started := d.started
	d.mu.RUnlock()
	if !started {
		return
	}
	go func() {
		d.mu.Lock()
		deviceID := d.cfg.DeviceID
		pub := d.publicKeyLocked()
		hostname := d.hostnameLocked()
		type target struct{ nid, token, server string }
		targets := make([]target, 0, len(d.cfg.Networks))
		for nid, nc := range d.cfg.Networks {
			if nc != nil {
				targets = append(targets, target{nid: nid, token: nc.Token, server: d.serverForConfigLocked(nc)})
			}
		}
		d.mu.Unlock()
		caps := d.capabilities()
		for _, t := range targets {
			api, err := d.apiForServerLocked(t.server)
			if err != nil {
				continue
			}
			if err := api.RegisterDeviceWithCapabilities(deviceID, pub, hostname, caps); err != nil {
				log.Printf("report device profile %s: %v", t.nid, err)
			}
		}
	}()
}
