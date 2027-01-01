package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/S-shidi/snet/shared/protocol"
)

// Dial pinning: the coordination server's URL keeps its hostname so TLS SNI
// and certificate verification stay valid, but the TCP dial targets a pinned
// IP (explicit override from config, or a cached DNS resolution). This removes
// a per-request DNS dependency — flaky resolvers in containers otherwise make
// the control plane drop out ("正在启动 Snet") even though the host resolves.
var (
	serverDialOverrides sync.Map // host -> ip (set from NetworkCfg.ServerIP)
	serverDialCache     sync.Map // host -> dialCacheEntry
)

type dialCacheEntry struct {
	ip string
	at time.Time
}

const serverDialCacheTTL = 5 * time.Minute

// setServerDialIP pins host (a URL hostname) to ip for future dials. An empty
// ip clears the override.
func setServerDialIP(serverURL, ip string) {
	host := urlHost(serverURL)
	if host == "" {
		return
	}
	ip = strings.TrimSpace(ip)
	if ip == "" {
		serverDialOverrides.Delete(host)
		return
	}
	serverDialOverrides.Store(host, ip)
}

func urlHost(serverURL string) string {
	u, err := url.Parse(normalizeServer(serverURL))
	if err != nil {
		return ""
	}
	return u.Hostname()
}

// dialIPForHost returns the IP to dial for a hostname: an explicit override
// first, then a cached resolution, then a fresh lookup. On lookup failure it
// reuses the last good cached IP rather than returning empty.
func dialIPForHost(host string) string {
	if v, ok := serverDialOverrides.Load(host); ok {
		if ip, _ := v.(string); ip != "" {
			return ip
		}
	}
	if v, ok := serverDialCache.Load(host); ok {
		if e, ok := v.(dialCacheEntry); ok && time.Since(e.at) < serverDialCacheTTL && e.ip != "" {
			return e.ip
		}
	}
	ips, err := net.LookupHost(host)
	if err != nil || len(ips) == 0 {
		if v, ok := serverDialCache.Load(host); ok {
			if e, ok := v.(dialCacheEntry); ok {
				return e.ip
			}
		}
		return ""
	}
	pick := ""
	for _, h := range ips {
		if ip := net.ParseIP(h); ip != nil && ip.To4() != nil {
			pick = h
			break
		}
	}
	if pick == "" {
		pick = ips[0]
	}
	serverDialCache.Store(host, dialCacheEntry{ip: pick, at: time.Now()})
	return pick
}

// httpStatusErr carries the HTTP status code from the server so callers can
// match on the code instead of parsing error strings.
type httpStatusErr struct {
	code int
	msg  string
}

func (e *httpStatusErr) Error() string { return fmt.Sprintf("server %d: %s", e.code, e.msg) }

type apiClient struct {
	server string
	http   *http.Client
	ctx    context.Context

	// smu guards the one-time incompatible-version warning emitted by
	// noteServerVersion. Pointers let request-scoped client copies share it.
	smu    *sync.Mutex
	warned *bool
}

// withContext returns a shallow client copy bound to ctx. The transport and
// version-warning state are shared, so canceling one interactive request only
// cancels its own HTTP round trip.
func (c *apiClient) withContext(ctx context.Context) *apiClient {
	if ctx == nil {
		return c
	}
	cp := *c
	cp.ctx = ctx
	return &cp
}

// newAPIClient builds an HTTP client for the coordination server. TLS uses
// the system trust store; there is no per-server CA pinning or skip-verify
// escape hatch.
func newAPIClient(server string, ctx context.Context) *apiClient {
	if !strings.HasPrefix(server, "http") {
		server = "http://" + server
	}
	// Keep-alive transport: the daemon polls every couple of seconds and
	// reuses the pooled connection (and TLS session) instead of paying a full
	// handshake per request over slow/jittery links.
	// Disable HTTP/2 to avoid stream errors on unreliable connections.
	transport := &http.Transport{
		MaxIdleConns:        8,
		MaxIdleConnsPerHost: 4,
		IdleConnTimeout:     90 * time.Second,
		ForceAttemptHTTP2:   false, // disabled to avoid HTTP/2 stream errors
	}
	// Dial the pinned/cached IP when the URL host is a hostname. The request
	// URL still carries the hostname, so TLS SNI and certificate verification
	// are unchanged — only the TCP destination is pinned.
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second, Control: protectSocketControl}
	transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil || host == "" {
			return dialer.DialContext(ctx, network, addr)
		}
		if net.ParseIP(host) != nil {
			return dialer.DialContext(ctx, network, addr)
		}
		if ip := dialIPForHost(host); ip != "" {
			return dialer.DialContext(ctx, network, net.JoinHostPort(ip, port))
		}
		return dialer.DialContext(ctx, network, addr)
	}
	httpClient := &http.Client{Transport: transport, Timeout: 30 * time.Second}
	return &apiClient{server: strings.TrimRight(server, "/"), http: httpClient, ctx: ctx, smu: &sync.Mutex{}, warned: new(bool)}
}

// retryableTransportError identifies connection-level failures where a fresh
// TCP/TLS connection is likely to succeed. Corrupted keep-alive connections
// (notably "tls: bad record MAC" on unstable links) otherwise poison every
// subsequent request sharing the same transport.
func retryableTransportError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, net.ErrClosed) {
		return true
	}
	msg := strings.ToLower(err.Error())
	for _, needle := range []string{
		"tls: bad record mac", "connection reset", "forcibly closed", "broken pipe",
		"unexpected eof", "wsarecv", "wsasend", "use of closed network connection",
	} {
		if strings.Contains(msg, needle) {
			return true
		}
	}
	return false
}

func (c *apiClient) do(method, path string, token string, body any, out any) error {
	var payload []byte
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		payload = b
	}
	idempotent := method == http.MethodGet || method == http.MethodHead
	for attempt := 0; attempt < 2; attempt++ {
		var rdr io.Reader
		if payload != nil {
			rdr = bytes.NewReader(payload)
		}
		req, err := http.NewRequestWithContext(c.ctx, method, c.server+path, rdr)
		if err != nil {
			return err
		}
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		req.Header.Set(protocol.VersionHeader, fmt.Sprint(protocol.APIVersion))
		resp, err := c.http.Do(req)
		if err != nil {
			c.http.CloseIdleConnections()
			if idempotent && attempt == 0 && (c.ctx == nil || c.ctx.Err() == nil) && retryableTransportError(err) {
				continue
			}
			return err
		}
		c.noteServerVersion(resp.Header.Get(protocol.VersionHeader))
		data, readErr := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if readErr != nil {
			c.http.CloseIdleConnections()
			if idempotent && attempt == 0 && (c.ctx == nil || c.ctx.Err() == nil) && retryableTransportError(readErr) {
				continue
			}
			return readErr
		}
		if resp.StatusCode >= 400 {
			var e protocol.ErrResp
			_ = json.Unmarshal(data, &e)
			return &httpStatusErr{code: resp.StatusCode, msg: e.Error}
		}
		if out != nil && len(data) > 0 {
			return json.Unmarshal(data, out)
		}
		return nil
	}
	return errors.New("request failed after retry")
}

// doText is do for endpoints that return a plain-text body (WireGuard .conf).
func (c *apiClient) doText(method, path, token string, body any) (string, http.Header, error) {
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return "", nil, err
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(c.ctx, method, c.server+path, rdr)
	if err != nil {
		return "", nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set(protocol.VersionHeader, fmt.Sprint(protocol.APIVersion))
	resp, err := c.http.Do(req)
	if err != nil {
		return "", nil, err
	}
	defer resp.Body.Close()
	c.noteServerVersion(resp.Header.Get(protocol.VersionHeader))
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 {
		var e protocol.ErrResp
		_ = json.Unmarshal(data, &e)
		return "", nil, &httpStatusErr{code: resp.StatusCode, msg: e.Error}
	}
	return string(data), resp.Header, nil
}

// noteServerVersion records the API major version the server advertises and
// logs a one-time warning when it is incompatible with this client, so a
// mismatch surfaces instead of silently misbehaving. A missing header means a
// legacy server without version negotiation: nothing to check.
func (c *apiClient) noteServerVersion(v string) {
	if v == "" {
		return
	}
	major, err := strconv.Atoi(v)
	if err != nil {
		return
	}
	c.smu.Lock()
	defer c.smu.Unlock()
	if major == protocol.APIVersion || *c.warned {
		return
	}
	*c.warned = true
	log.Printf("warn: server %s runs api version %d, this client speaks %d; upgrade one side", c.server, major, protocol.APIVersion)
}

func (c *apiClient) CreateNetwork(publicKey, deviceID, name, subnet string, approvalRequired bool,
	description string, tags []string, visibility string, allowOverlap bool, createCode, dnsLabel string, dnsEnabled bool) (protocol.CreateNetworkResp, error) {
	var out protocol.CreateNetworkResp
	err := c.do(http.MethodPost, "/api/v1/networks", "",
		protocol.CreateNetworkReq{PublicKey: publicKey, DeviceID: deviceID, Name: name, Subnet: subnet,
			ApprovalRequired: approvalRequired, Description: description, Tags: tags, Visibility: visibility,
			AllowOverlap: allowOverlap, CreateCode: createCode, DNSLabel: dnsLabel, DNSEnabled: dnsEnabled}, &out)
	return out, err
}

// NetworkCreationPolicy fetches the server's public create policy. A legacy
// server without the endpoint is treated as "open" so old deployments keep
// working.
func (c *apiClient) NetworkCreationPolicy() (protocol.NetworkCreationPolicy, error) {
	var out protocol.NetworkCreationPolicy
	err := c.do(http.MethodGet, "/api/v1/network-creation-policy", "", nil, &out)
	if err != nil {
		var se *httpStatusErr
		if errors.As(err, &se) && se.code == http.StatusNotFound {
			return protocol.NetworkCreationPolicy{Mode: protocol.NetworkCreationOpen}, nil
		}
		return out, err
	}
	if out.Mode == "" {
		out.Mode = protocol.NetworkCreationOpen
	}
	out.CodeRequired = out.Mode == protocol.NetworkCreationCode
	return out, nil
}

// VerifyCreateCode asks the server to validate a network-creation code without
// creating anything. The settings panel uses it before saving a default server.
func (c *apiClient) VerifyCreateCode(code string) error {
	return c.do(http.MethodPost, "/api/v1/network-creation-policy/verify", "", protocol.VerifyNetworkCreationCodeReq{Code: code}, nil)
}

func (c *apiClient) Join(nid, code, publicKey, deviceID string) (protocol.JoinResp, error) {
	var out protocol.JoinResp
	err := c.do(http.MethodPost, "/api/v1/networks/"+nid+"/join", "",
		protocol.JoinReq{Code: code, PublicKey: publicKey, DeviceID: deviceID}, &out)
	return out, err
}

// RegisterDevice records (or refreshes) this device on the server.
func (c *apiClient) RegisterDevice(deviceID, publicKey, name string) error {
	return c.RegisterDeviceWithCapabilities(deviceID, publicKey, name, ClientCapabilities())
}

// RegisterDeviceWithCapabilities records this device with the caller-selected
// capabilities (for example remote-ssh once the local SSH gateway is active).
func (c *apiClient) RegisterDeviceWithCapabilities(deviceID, publicKey, name string, capabilities []string) error {
	return c.do(http.MethodPost, "/api/v1/devices", "",
		protocol.RegisterDeviceReq{DeviceID: deviceID, PublicKey: publicKey, Name: name, Platform: PlatformKind(), Capabilities: capabilities}, nil)
}

// RegisterDeviceFresh registers a just-generated identity and asks the server
// to reject it if the ID is already in use.
func (c *apiClient) RegisterDeviceFresh(deviceID, publicKey, name string) error {
	return c.RegisterDeviceFreshWithCapabilities(deviceID, publicKey, name, ClientCapabilities())
}

func (c *apiClient) RegisterDeviceFreshWithCapabilities(deviceID, publicKey, name string, capabilities []string) error {
	return c.do(http.MethodPost, "/api/v1/devices", "",
		protocol.RegisterDeviceReq{DeviceID: deviceID, PublicKey: publicKey, Name: name, Fresh: true, Platform: PlatformKind(), Capabilities: capabilities}, nil)
}

// EnsureRecoveryToken asks the server for the device-scoped recovery token.
// The caller proves it owns a node of this device by presenting that node's
// bearer token.
func (c *apiClient) EnsureRecoveryToken(deviceID, nodeToken string) (string, error) {
	var out protocol.RecoveryTokenResp
	err := c.do(http.MethodPost, "/api/v1/devices/"+deviceID+"/recovery-token", nodeToken, nil, &out)
	return out.RecoveryToken, err
}

// DeviceNetworks fetches every membership of this device, including the node
// credentials needed to rebuild the local config after it was lost.
func (c *apiClient) DeviceNetworks(deviceID, recoveryToken string, known []string) ([]protocol.DeviceNetworkDetail, error) {
	var out protocol.DeviceNetworksResp
	endpoint := c.server + "/api/v1/devices/" + deviceID + "/networks"
	if len(known) > 0 {
		q := url.Values{}
		q.Set("known", strings.Join(known, ","))
		endpoint += "?" + q.Encode()
	}
	req, err := http.NewRequest(http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Device-Token", recoveryToken)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		var e protocol.ErrResp
		_ = json.Unmarshal(data, &e)
		return nil, &httpStatusErr{code: resp.StatusCode, msg: e.Error}
	}
	if len(data) == 0 {
		return nil, errors.New("empty device networks response")
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, err
	}
	return out.Networks, nil
}

func (c *apiClient) CancelPending(pendingID, deviceID string) error {
	return c.do(http.MethodPost, "/api/v1/pending/"+pendingID+"/cancel", "",
		protocol.CancelPendingReq{DeviceID: deviceID}, nil)
}

func (c *apiClient) RenameDevice(nid, token, name string) error {
	return c.RenameDeviceWithCapabilities(nid, token, name, ClientCapabilities())
}

func (c *apiClient) RenameDeviceWithCapabilities(nid, token, name string, capabilities []string) error {
	return c.do(http.MethodPatch, "/api/v1/networks/"+nid+"/device-name", token,
		protocol.DeviceNameReq{Name: name, Platform: PlatformKind(), Capabilities: capabilities}, nil)
}

func (c *apiClient) RenameNetworkDevice(nid, nodeID, token, name string) error {
	return c.do(http.MethodPatch, "/api/v1/networks/"+nid+"/nodes/"+nodeID+"/device-name", token,
		protocol.DeviceNameReq{Name: name}, nil)
}

func (c *apiClient) SetNodeIP(nid, nodeID, token, ip string) error {
	return c.do(http.MethodPatch, "/api/v1/networks/"+nid+"/nodes/"+nodeID+"/ip", token,
		protocol.SetNodeIPReq{IP: ip}, nil)
}

func (c *apiClient) SetNodeDevice(nid, nodeID, token, deviceID string) error {
	return c.do(http.MethodPost, "/api/v1/networks/"+nid+"/nodes/"+nodeID+"/device", token,
		protocol.SetNodeDeviceReq{DeviceID: deviceID}, nil)
}

func (c *apiClient) ClaimNetwork(nid, token, deviceID string) error {
	return c.do(http.MethodPost, "/api/v1/networks/"+nid+"/claim", token,
		protocol.ClaimReq{DeviceID: deviceID}, nil)
}

func (c *apiClient) NetworkInfo(nid, token string) (protocol.NetworkInfoResp, error) {
	var out protocol.NetworkInfoResp
	err := c.do(http.MethodGet, "/api/v1/networks/"+nid, token, nil, &out)
	return out, err
}

func (c *apiClient) MemberNetworkInfo(nid, token string) (protocol.NetworkInfoResp, error) {
	var out protocol.NetworkInfoResp
	err := c.do(http.MethodGet, "/api/v1/networks/"+nid+"/member-info", token, nil, &out)
	return out, err
}

func (c *apiClient) NetworkExists(nid, token string) (bool, error) {
	var out struct{ Exists bool }
	err := c.do(http.MethodGet, "/api/v1/networks/"+nid+"/exists", token, nil, &out)
	return out.Exists, err
}

func (c *apiClient) UpdateNetworkSettings(nid, token, name, subnet string, approvalRequired *bool,
	description *string, tags []string, visibility *string, dnsLabel *string, dnsEnabled *bool) error {
	return c.do(http.MethodPatch, "/api/v1/networks/"+nid, token,
		protocol.NetworkSettingsReq{Name: name, Subnet: subnet, ApprovalRequired: approvalRequired,
			Description: description, Tags: tags, Visibility: visibility, DNSLabel: dnsLabel, DNSEnabled: dnsEnabled}, nil)
}

func (c *apiClient) EnableOfficialHub(nid, token string) error {
	return c.do(http.MethodPost, "/api/v1/networks/"+nid+"/hub", token, nil, nil)
}

func (c *apiClient) IngressRoutes(nid, token string, includeDisabled bool) ([]protocol.IngressRoute, error) {
	var out []protocol.IngressRoute
	path := "/api/v1/networks/" + nid + "/ingress"
	if includeDisabled {
		path += "?all=1"
	}
	err := c.do(http.MethodGet, path, token, nil, &out)
	return out, err
}

func (c *apiClient) CreateIngress(nid, token string, req protocol.CreateIngressReq) (protocol.IngressRoute, error) {
	var out protocol.IngressRoute
	err := c.do(http.MethodPost, "/api/v1/networks/"+nid+"/ingress", token, req, &out)
	return out, err
}

type updateIngressReq struct {
	TargetKind    string   `json:"targetKind,omitempty"`
	TargetNodeID  string   `json:"targetNodeId,omitempty"`
	TargetIP      string   `json:"targetIp,omitempty"`
	Name          string   `json:"name,omitempty"`
	Domain        string   `json:"domain,omitempty"`
	Scheme        string   `json:"scheme,omitempty"`
	Port          int      `json:"port,omitempty"`
	Enabled       *bool    `json:"enabled,omitempty"`
	AuthMode      string   `json:"authMode,omitempty"`
	AuthUser      string   `json:"authUser,omitempty"`
	AuthPassword  string   `json:"authPassword,omitempty"`
	AuthPin       string   `json:"authPin,omitempty"`
	AllowIPs      []string `json:"allowIps,omitempty"`
	AllowMethods  []string `json:"allowMethods,omitempty"`
	DenyPaths     []string `json:"denyPaths,omitempty"`
	AllowedUsers  []string `json:"allowedUsers,omitempty"`
	AllowedGroups []string `json:"allowedGroups,omitempty"`
}

func (c *apiClient) UpdateIngress(nid, token, routeID string, req protocol.UpdateIngressReq) (protocol.IngressRoute, error) {
	var out protocol.IngressRoute
	err := c.do(http.MethodPatch, "/api/v1/networks/"+nid+"/ingress/"+routeID, token, updateIngressReq{
		TargetKind:    req.TargetKind,
		TargetNodeID:  req.TargetNodeID,
		TargetIP:      req.TargetIP,
		Name:          req.Name,
		Domain:        req.Domain,
		Scheme:        req.Scheme,
		Port:          req.Port,
		Enabled:       req.Enabled,
		AuthMode:      req.AuthMode,
		AuthUser:      req.AuthUser,
		AuthPassword:  req.AuthPassword,
		AuthPin:       req.AuthPin,
		AllowIPs:      req.AllowIPs,
		AllowMethods:  req.AllowMethods,
		DenyPaths:     req.DenyPaths,
		AllowedUsers:  req.AllowedUsers,
		AllowedGroups: req.AllowedGroups,
	}, &out)
	return out, err
}

func (c *apiClient) DeleteIngress(nid, token, routeID string) error {
	return c.do(http.MethodDelete, "/api/v1/networks/"+nid+"/ingress/"+routeID, token, nil, nil)
}

func (c *apiClient) SetIngressAllowed(nid, token, nodeID string, allow bool) error {
	return c.do(http.MethodPut, "/api/v1/networks/"+nid+"/nodes/"+nodeID+"/ingress", token,
		protocol.SetIngressAllowedReq{Allow: allow}, nil)
}

func (c *apiClient) SetIngressMappingConsent(nid, token, routeID string, allow bool) error {
	return c.do(http.MethodPut, "/api/v1/networks/"+nid+"/ingress/"+routeID+"/consent", token,
		protocol.SetIngressAllowedReq{Allow: allow}, nil)
}

func (c *apiClient) SetRouteIngressAllowed(nid, token, cidr string, allow bool) error {
	return c.do(http.MethodPut, "/api/v1/networks/"+nid+"/routes/ingress", token,
		protocol.SetRouteIngressAllowedReq{CIDR: cidr, Allow: allow}, nil)
}

func (c *apiClient) SetNodeRole(nid, token, nodeID, role string) error {
	return c.do(http.MethodPut, "/api/v1/networks/"+nid+"/nodes/"+nodeID+"/role", token,
		protocol.SetNodeRoleReq{Role: role}, nil)
}

// SetRoutes replaces the network's delegated relay routes. Only the network
// owner may call it; the server keeps every route pending until its target
// node confirms it can act as the gateway.
func (c *apiClient) UploadDiagnosticLog(nid, token string, req protocol.DiagnosticLogUploadReq) (protocol.DiagnosticLogUploadResp, error) {
	var out protocol.DiagnosticLogUploadResp
	err := c.do(http.MethodPost, "/api/v1/networks/"+url.PathEscape(nid)+"/diagnostic-logs", token, req, &out)
	return out, err
}

func (c *apiClient) SetRoutes(nid, token string, routes []protocol.Route) error {
	return c.do(http.MethodPut, "/api/v1/networks/"+nid+"/routes", token,
		protocol.SetRoutesReq{Routes: routes}, nil)
}

// Services returns the network's quick-access services (any member may read).
func (c *apiClient) Services(nid, token string) ([]NetworkService, error) {
	var out []NetworkService
	err := c.do(http.MethodGet, "/api/v1/networks/"+nid+"/services", token, nil, &out)
	return out, err
}

// SetServices replaces the network's quick-access services (owner only).
// SetRouteEgress reports domain-route resolution and gateway state from this
// target node.
func (c *apiClient) SetRouteEgress(nid, token string, req protocol.UpdateRouteEgressReq) error {
	return c.do(http.MethodPut, "/api/v1/networks/"+nid+"/route-egress", token, req, nil)
}

func (c *apiClient) SetServices(nid, token string, services []NetworkService) ([]NetworkService, error) {
	var out []NetworkService
	err := c.do(http.MethodPut, "/api/v1/networks/"+nid+"/services", token,
		setServicesReq{Services: services}, &out)
	return out, err
}

// SetRelayCapability reports whether this node is able to act as a relay
// gateway for the network. relayErr carries the reason when the local
// gateway setup failed.
func (c *apiClient) ListFileTransfers(nid, token string) (protocol.FileTransferListResp, error) {
	var out protocol.FileTransferListResp
	err := c.do(http.MethodGet, "/api/v1/networks/"+nid+"/file-transfers", token, nil, &out)
	return out, err
}

func (c *apiClient) CreateFileTransfer(nid, token string, req protocol.FileTransferOfferReq) (protocol.FileTransfer, error) {
	var out protocol.FileTransfer
	err := c.do(http.MethodPost, "/api/v1/networks/"+nid+"/file-transfers", token, req, &out)
	return out, err
}

func (c *apiClient) DeleteFileTransfer(nid, token, id string) error {
	return c.do(http.MethodDelete, "/api/v1/networks/"+nid+"/file-transfers/"+id, token, nil, nil)
}

func (c *apiClient) ClearFileTransfers(nid, token string) (protocol.FileTransferClearResp, error) {
	var out protocol.FileTransferClearResp
	err := c.do(http.MethodDelete, "/api/v1/networks/"+nid+"/file-transfers", token, nil, &out)
	return out, err
}

func (c *apiClient) GetFileTransfer(nid, token, id string) (protocol.FileTransferStateResp, error) {
	var out protocol.FileTransferStateResp
	err := c.do(http.MethodGet, "/api/v1/networks/"+nid+"/file-transfers/"+id, token, nil, &out)
	return out, err
}

func (c *apiClient) AcceptFileTransfer(nid, token, id string, req protocol.FileTransferAcceptReq) (protocol.FileTransfer, error) {
	var out protocol.FileTransfer
	err := c.do(http.MethodPost, "/api/v1/networks/"+nid+"/file-transfers/"+id+"/accept", token, req, &out)
	return out, err
}

func (c *apiClient) DeclineFileTransfer(nid, token, id string) error {
	return c.do(http.MethodPost, "/api/v1/networks/"+nid+"/file-transfers/"+id+"/decline", token, nil, nil)
}

func (c *apiClient) CancelFileTransfer(nid, token, id string) error {
	return c.do(http.MethodPost, "/api/v1/networks/"+nid+"/file-transfers/"+id+"/cancel", token, nil, nil)
}

func (c *apiClient) RetryFileTransfer(nid, token, id string) (protocol.FileTransfer, error) {
	var out protocol.FileTransfer
	err := c.do(http.MethodPost, "/api/v1/networks/"+nid+"/file-transfers/"+id+"/retry", token, nil, &out)
	return out, err
}

func (c *apiClient) UpdateFileTransferStatus(nid, token, id string, req protocol.FileTransferUpdateReq) (protocol.FileTransfer, error) {
	var out protocol.FileTransfer
	err := c.do(http.MethodPost, "/api/v1/networks/"+nid+"/file-transfers/"+id+"/status", token, req, &out)
	return out, err
}

func (c *apiClient) ScreenShareState(nid, token string) (protocol.ScreenShareStateResp, error) {
	var out protocol.ScreenShareStateResp
	err := c.do(http.MethodGet, "/api/v1/networks/"+nid+"/screen-share", token, nil, &out)
	return out, err
}

func (c *apiClient) StartScreenShare(nid, token string, requireApproval bool) (protocol.ScreenShareStartResp, error) {
	var out protocol.ScreenShareStartResp
	err := c.do(http.MethodPost, "/api/v1/networks/"+nid+"/screen-share", token,
		protocol.ScreenShareStartReq{RequireApproval: requireApproval}, &out)
	return out, err
}

func (c *apiClient) StopScreenShare(nid, token string) error {
	return c.do(http.MethodDelete, "/api/v1/networks/"+nid+"/screen-share", token, nil, nil)
}

func (c *apiClient) HeartbeatScreenShare(nid, token string) error {
	return c.do(http.MethodPost, "/api/v1/networks/"+nid+"/screen-share/heartbeat", token, nil, nil)
}

func (c *apiClient) ScreenShareICE(nid, token string) (protocol.ScreenShareICEResp, error) {
	var out protocol.ScreenShareICEResp
	err := c.do(http.MethodGet, "/api/v1/networks/"+nid+"/screen-share/ice", token, nil, &out)
	return out, err
}

func (c *apiClient) JoinScreenShare(nid, token string) (protocol.ScreenShareJoinResp, error) {
	var out protocol.ScreenShareJoinResp
	err := c.do(http.MethodPost, "/api/v1/networks/"+nid+"/screen-share/viewers", token, nil, &out)
	return out, err
}

func (c *apiClient) LeaveScreenShare(nid, token, targetNodeID string) error {
	targetNodeID = strings.TrimSpace(targetNodeID)
	if targetNodeID == "" {
		return errors.New("缺少观看节点 ID")
	}
	path := "/api/v1/networks/" + nid + "/screen-share/viewers/" + targetNodeID
	return c.do(http.MethodDelete, path, token, nil, nil)
}

func (c *apiClient) ScreenShareRequests(nid, token string) (protocol.ScreenShareRequestsResp, error) {
	var out protocol.ScreenShareRequestsResp
	err := c.do(http.MethodGet, "/api/v1/networks/"+nid+"/screen-share/requests", token, nil, &out)
	return out, err
}

func (c *apiClient) CreateScreenShareRequest(nid, token, targetNodeID string) (protocol.ScreenShareRequest, error) {
	var out protocol.ScreenShareRequest
	err := c.do(http.MethodPost, "/api/v1/networks/"+nid+"/screen-share/requests", token,
		protocol.ScreenShareRequestReq{TargetNodeID: targetNodeID}, &out)
	return out, err
}

func (c *apiClient) ApproveScreenShareRequest(nid, token, requestID string) (protocol.ScreenShareStartResp, error) {
	var out protocol.ScreenShareStartResp
	err := c.do(http.MethodPost, "/api/v1/networks/"+nid+"/screen-share/requests/"+requestID+"/approve", token, nil, &out)
	return out, err
}

func (c *apiClient) DenyScreenShareRequest(nid, token, requestID string) error {
	return c.do(http.MethodPost, "/api/v1/networks/"+nid+"/screen-share/requests/"+requestID+"/deny", token, nil, nil)
}

func (c *apiClient) CancelScreenShareRequest(nid, token, requestID string) error {
	return c.do(http.MethodDelete, "/api/v1/networks/"+nid+"/screen-share/requests/"+requestID, token, nil, nil)
}

func (c *apiClient) ApproveScreenShareViewer(nid, token, targetNodeID string) error {
	path := "/api/v1/networks/" + nid + "/screen-share/viewers/" + targetNodeID + "/approve"
	return c.do(http.MethodPost, path, token, nil, nil)
}

func (c *apiClient) DenyScreenShareViewer(nid, token, targetNodeID string) error {
	path := "/api/v1/networks/" + nid + "/screen-share/viewers/" + targetNodeID + "/deny"
	return c.do(http.MethodPost, path, token, nil, nil)
}

func (c *apiClient) ScreenShareSignal(nid, token string, req protocol.ScreenShareSignalReq) error {
	return c.do(http.MethodPost, "/api/v1/networks/"+nid+"/screen-share/signal", token, req, nil)
}

func (c *apiClient) ScreenShareEvents(nid, token string, after int64, wait int) ([]protocol.ScreenShareEvent, error) {
	if wait <= 0 || wait > 12 {
		wait = 12
	}
	path := fmt.Sprintf("/api/v1/networks/%s/screen-share/events?after=%d&wait=%d", nid, after, wait)
	var out []protocol.ScreenShareEvent
	err := c.do(http.MethodGet, path, token, nil, &out)
	return out, err
}

func (c *apiClient) SetRelayCapability(nid, token string, allowRelay bool, relayErr string) error {
	return c.do(http.MethodPut, "/api/v1/networks/"+nid+"/relay-capability", token,
		protocol.UpdateRelayCapabilityReq{AllowRelay: allowRelay, RelayError: relayErr}, nil)
}

func (c *apiClient) ApprovePending(nid, token, pendingID string) error {
	return c.do(http.MethodPost, "/api/v1/networks/"+nid+"/pending/"+pendingID+"/approve", token, nil, nil)
}

func (c *apiClient) DenyPending(nid, token, pendingID string) error {
	return c.do(http.MethodPost, "/api/v1/networks/"+nid+"/pending/"+pendingID+"/deny", token, nil, nil)
}

func (c *apiClient) DeleteNetwork(nid, token string) error {
	return c.do(http.MethodDelete, "/api/v1/networks/"+nid, token, nil, nil)
}

func (c *apiClient) KickNode(nid, token, nodeID string) error {
	return c.do(http.MethodDelete, "/api/v1/networks/"+nid+"/members/"+nodeID, token, nil, nil)
}

func (c *apiClient) ResetCode(nid, token string) (string, error) {
	var out protocol.ResetCodeResp
	err := c.do(http.MethodPost, "/api/v1/networks/"+nid+"/code", token, nil, &out)
	return out.PairingCode, err
}

// RotateInvite replaces the pairing code of a network the caller owns and
// returns the fresh invite link. Links shared before the rotation stop
// working.
func (c *apiClient) RotateInvite(nid, token string) (protocol.RotateInviteResp, error) {
	var out protocol.RotateInviteResp
	err := c.do(http.MethodPost, "/api/v1/networks/"+nid+"/rotate-invite", token, nil, &out)
	return out, err
}

func (c *apiClient) SetEndpointFor(nid, nodeID, token, endpoint, localEndpoint string, mapped bool) error {
	return c.do(http.MethodPut, "/api/v1/networks/"+nid+"/nodes/"+nodeID+"/endpoint",
		token, protocol.SetEndpointReq{Endpoint: endpoint, LocalEndpoint: localEndpoint, EndpointMapped: mapped}, nil)
}

func (c *apiClient) SetEndpointV6For(nid, nodeID, token, endpointV6 string) error {
	return c.do(http.MethodPut, "/api/v1/networks/"+nid+"/nodes/"+nodeID+"/endpoint",
		token, protocol.SetEndpointReq{EndpointV6: endpointV6}, nil)
}

// SetDirectEndpointsFor publishes the Relay v2 peer-to-peer socket addresses
// and NAT classification. The node ID is part of the path for diagnosability;
// authorization still comes from the node token.
func (c *apiClient) SetDirectEndpointsFor(nid, nodeID, token, endpoint, endpointV6, natType string) error {
	return c.do(http.MethodPut, "/api/v1/networks/"+nid+"/nodes/"+nodeID+"/direct-endpoints",
		token, protocol.SetDirectEndpointsReq{
			DirectEndpoint:   endpoint,
			DirectEndpointV6: endpointV6,
			NATType:          natType,
		}, nil)
}

// Gateways returns owner-only gateway candidates for a network.
func (c *apiClient) Gateways(nid, token string) ([]protocol.GatewayInfo, error) {
	var out []protocol.GatewayInfo
	err := c.do(http.MethodGet, "/api/v1/networks/"+nid+"/gateways", token, nil, &out)
	return out, err
}

// MarkNodesSeen refreshes LastSeen for peers this node has recently seen at
// the WireGuard data plane.
// MarkNodeOffline clears this node's presence on the coordination server so
// peers see it offline immediately after the user switches the network off.
func (c *apiClient) MarkNodeOffline(nid, token string) error {
	return c.do(http.MethodPost, "/api/v1/networks/"+nid+"/nodes/offline", token, nil, nil)
}

func (c *apiClient) MarkNodesSeen(nid, token string, nodeIDs []string) error {
	if len(nodeIDs) == 0 {
		return nil
	}
	return c.do(http.MethodPost, "/api/v1/networks/"+nid+"/nodes/seen", token,
		protocol.MarkNodesSeenReq{NodeIDs: nodeIDs}, nil)
}

// WireGuardConfig requests a standard WireGuard client config from the server.
// The server returns the newly created node ID in a response header.
func (c *apiClient) WireGuardConfig(nid, token, gatewayNodeID string) (string, string, error) {
	cfg, headers, err := c.doText(http.MethodPost, "/api/v1/networks/"+nid+"/wireguard-config", token,
		protocol.WireGuardConfigReq{GatewayNodeID: gatewayNodeID})
	if err != nil {
		return "", "", err
	}
	return cfg, headers.Get("X-Snet-WireGuard-Node"), nil
}

// PeersState returns peers plus the caller's own node (with current IP) and
// the network subnet, so the daemon can detect subnet/IP changes. relayPorts
// declares per-node unicast relay port support (Phase 3): the server then
// allocates a unicast port for the caller and advertises peers' ports.
func (c *apiClient) PeersState(nid, token string, relayPorts bool) (protocol.PeersResp, error) {
	var out protocol.PeersResp
	var path string
	if relayPorts {
		path = "/api/v1/networks/" + nid + "/peers?relayPorts=1"
	} else {
		path = "/api/v1/networks/" + nid + "/peers"
	}
	err := c.do(http.MethodGet, path, token, nil, &out)
	return out, err
}

// RelayTicket fetches a short-lived Relay v2 ticket for this node. The
// endpoint in the response is the standalone relay to dial.
func (c *apiClient) RelayTicket(nid, token string) (protocol.RelayTicketResp, error) {
	var out protocol.RelayTicketResp
	err := c.do(http.MethodGet, "/api/v1/networks/"+nid+"/relay-ticket", token, nil, &out)
	return out, err
}

// PendingJoinStatus polls a join request awaiting owner approval.
func (c *apiClient) PendingJoinStatus(pendingID string) (protocol.PendingStatusResp, error) {
	var out protocol.PendingStatusResp
	err := c.do(http.MethodGet, "/api/v1/pending/"+pendingID, "", nil, &out)
	return out, err
}

func (c *apiClient) RemoveNode(nid, nodeID, token string) error {
	return c.do(http.MethodDelete, "/api/v1/networks/"+nid+"/nodes/"+nodeID, token, nil, nil)
}

func (c *apiClient) UpdateNodePublicKey(nid, nodeID, deviceID, deviceToken, publicKey string) error {
	path := fmt.Sprintf("/api/v1/networks/%s/nodes/%s/publickey", nid, nodeID)
	body := protocol.UpdateNodePublicKeyReq{PublicKey: publicKey, DeviceID: deviceID}
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequest(http.MethodPost, c.server+path, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Device-Token", deviceToken)
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		data, _ := io.ReadAll(resp.Body)
		var e protocol.ErrResp
		_ = json.Unmarshal(data, &e)
		return &httpStatusErr{code: resp.StatusCode, msg: e.Error}
	}
	return nil
}

// UpdateNodePublicKeyByToken rotates a node's WireGuard public key under the
// node's own bearer token. Used by the daemon's periodic key rotation, which
// must work without a persisted device token.
func (c *apiClient) UpdateNodePublicKeyByToken(nid, nodeID, token, publicKey string) error {
	path := fmt.Sprintf("/api/v1/networks/%s/nodes/%s/publickey", nid, nodeID)
	body := protocol.UpdateNodePublicKeyReq{PublicKey: publicKey}
	return c.do(http.MethodPost, path, token, body, nil)
}

// NetworkAudit returns the network audit log (owner/admin only).
func (c *apiClient) NetworkAudit(nid, token string, q url.Values) ([]protocol.AuditEvent, error) {
	var out []protocol.AuditEvent
	path := "/api/v1/networks/" + nid + "/audit"
	if enc := q.Encode(); enc != "" {
		path += "?" + enc
	}
	err := c.do(http.MethodGet, path, token, nil, &out)
	return out, err
}

// ExportNetworkAudit returns an audit export body (CSV or JSONL) and its
// content type. Owner/admin only.
func (c *apiClient) ExportNetworkAudit(nid, token, format string, q url.Values) (string, string, error) {
	if q == nil {
		q = url.Values{}
	}
	q.Set("format", format)
	path := "/api/v1/networks/" + nid + "/audit/export?" + q.Encode()
	body, hdr, err := c.doText(http.MethodGet, path, token, nil)
	if err != nil {
		return "", "", err
	}
	return body, hdr.Get("Content-Type"), nil
}

func (c *apiClient) ACLState(nid, token string) (protocol.ACLState, error) {
	var out protocol.ACLState
	err := c.do(http.MethodGet, "/api/v1/networks/"+nid+"/acl", token, nil, &out)
	return out, err
}

func (c *apiClient) SetACLMode(nid, token, mode string) error {
	return c.do(http.MethodPut, "/api/v1/networks/"+nid+"/acl", token, protocol.SetACLModeReq{Mode: mode}, nil)
}

func (c *apiClient) CreateACLGroup(nid, token string, req protocol.CreateACLGroupReq) (protocol.ACLGroup, error) {
	var out protocol.ACLGroup
	err := c.do(http.MethodPost, "/api/v1/networks/"+nid+"/acl/groups", token, req, &out)
	return out, err
}

func (c *apiClient) UpdateACLGroup(nid, token, gid string, req protocol.UpdateACLGroupReq) (protocol.ACLGroup, error) {
	var out protocol.ACLGroup
	err := c.do(http.MethodPatch, "/api/v1/networks/"+nid+"/acl/groups/"+gid, token, req, &out)
	return out, err
}

func (c *apiClient) SetACLGroupMembers(nid, token, gid string, nodeIDs []string) error {
	return c.do(http.MethodPut, "/api/v1/networks/"+nid+"/acl/groups/"+gid+"/members", token, protocol.SetACLGroupMembersReq{NodeIDs: nodeIDs}, nil)
}

func (c *apiClient) DeleteACLGroup(nid, token, gid string) error {
	return c.do(http.MethodDelete, "/api/v1/networks/"+nid+"/acl/groups/"+gid, token, nil, nil)
}

func (c *apiClient) SetNodeGroups(nid, token, nodeID string, groups []string) error {
	return c.do(http.MethodPut, "/api/v1/networks/"+nid+"/nodes/"+nodeID+"/groups", token, protocol.SetNodeGroupsReq{GroupIDs: groups}, nil)
}

func (c *apiClient) CreateACLPolicy(nid, token string, req protocol.CreateACLPolicyReq) (protocol.ACLPolicy, error) {
	var out protocol.ACLPolicy
	err := c.do(http.MethodPost, "/api/v1/networks/"+nid+"/acl/policies", token, req, &out)
	return out, err
}

func (c *apiClient) UpdateACLPolicy(nid, token, pid string, req protocol.UpdateACLPolicyReq) (protocol.ACLPolicy, error) {
	var out protocol.ACLPolicy
	err := c.do(http.MethodPatch, "/api/v1/networks/"+nid+"/acl/policies/"+pid, token, req, &out)
	return out, err
}

func (c *apiClient) DeleteACLPolicy(nid, token, pid string) error {
	return c.do(http.MethodDelete, "/api/v1/networks/"+nid+"/acl/policies/"+pid, token, nil, nil)
}
