package client

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/S-shidi/snet/shared/constants"
	"github.com/S-shidi/snet/shared/protocol"
)

// defaultSubnet is assumed when a legacy coordination server does not report
// a subnet.
const defaultSubnet = "10.88.0.0/24"

// configSchemaVersion is the persisted client config schema version. Version 2
// presets the official coordination server for clients created before the
// default existed; it runs once so an explicit clear is preserved afterwards.
const configSchemaVersion = 2

// PendingJoin is a persisted join request awaiting the network owner's
// approval. It is removed once approved (network added) or denied.
type PendingJoin struct {
	PendingID string `json:"pendingId"`
	NetworkID string `json:"networkId"`
	Code      string `json:"code,omitempty"`
	Name      string `json:"name,omitempty"`
	CreatedAt string `json:"createdAt,omitempty"`
	Status    string `json:"status,omitempty"` // pending | denied
	Err       string `json:"err,omitempty"`
	// SnetServURL is the coordination server this pending join belongs to.
	// Empty on legacy records; migrated to the official default.
	SnetServURL string `json:"snetServUrl,omitempty"`
}

// NetworkCfg is the persisted per-network state of this daemon. A daemon can
// hold any number of networks; only Active ones are brought up on start.
type NetworkCfg struct {
	Name   string `json:"name,omitempty"`
	NodeID string `json:"nodeId"`
	IP     string `json:"ip"`
	// IPv6 is this node's virtual IPv6 address for the network. Android's
	// VpnService reads it from config.json to assign the tunnel address.
	IPv6        string `json:"ipv6,omitempty"`
	Token       string `json:"token"`
	PairingCode string `json:"pairingCode,omitempty"`
	Subnet      string `json:"subnet,omitempty"`
	Port        int    `json:"port,omitempty"`
	Active      bool   `json:"active"`
	Owner       bool   `json:"owner,omitempty"`
	// PublicIP is the last public (NAT-observed) IPv4 the daemon advertised
	// for this network; restored on restart so relay-observed peer lists can
	// immediately exclude our own mapping without awaiting a fresh probe.
	PublicIP string `json:"publicIP,omitempty"`
	JoinedAt string `json:"joinedAt,omitempty"`
	// SnetServURL is the coordination server this network is bound to.
	// Empty on legacy records; migrated to the official default.
	SnetServURL string `json:"snetServUrl,omitempty"`
	// SnetServIP optionally pins the TCP dial address (an IP) for that server
	// while SnetServURL keeps the hostname for TLS SNI/cert verification. Use
	// it to run the control plane without client-side DNS.
	SnetServIP string `json:"snetServIp,omitempty"`
	// SnetServID is the stable identity of that coordination server.
	SnetServID string `json:"snetServId,omitempty"`
	// PlanID/PlanName/PlanExpiresAt mirror the effective network plan. They
	// are refreshed from the coordination server and only used for display;
	// the server remains authoritative for quota enforcement.
	PlanID        string `json:"planId,omitempty"`
	PlanName      string `json:"planName,omitempty"`
	PlanExpiresAt int64  `json:"planExpiresAt,omitempty"`
	DNSDomain     string `json:"dnsDomain,omitempty"`
	DNSIP         string `json:"dnsIp,omitempty"`
	// LANNAT makes this device a NAT gateway for its local LAN towards this
	// network's active delegated routes. It is local-only and never uploaded.
	LANNAT bool `json:"lanNat,omitempty"`
}

// SavedCreateCode remembers a verified network-creation code for one
// coordination server. UpdatedAt is the server's policy version: a rotated
// code changes it, so the client can ask for the new code instead of silently
// reusing a stale one.
type SavedCreateCode struct {
	Code      string `json:"code"`
	UpdatedAt int64  `json:"updatedAt"`
}

// Config is the daemon configuration (v2, multi-network). PrivateKey is the
// single WireGuard identity of this device and DeviceID is its stable
// identity that survives reinstalls.
// WireGuardExport is a generated standalone WireGuard client config. It is
// persisted in the local daemon config only (never on the coordination
// server) so the owner can re-open the QR/private key later. The key is
// sensitive; the config file is already mode 0600.
type WireGuardExport struct {
	NodeID        string `json:"nodeId"`
	NetworkID     string `json:"networkId"`
	GatewayNodeID string `json:"gatewayNodeId,omitempty"`
	GatewayName   string `json:"gatewayName,omitempty"`
	Config        string `json:"config"`
	CreatedAt     string `json:"createdAt"`
}

type Config struct {
	// SchemaVersion is the persisted client config schema version.
	SchemaVersion int    `json:"schemaVersion,omitempty"`
	WireguardPort int    `json:"wireguardPort"`
	PrivateKey    string `json:"privateKey"`
	DeviceID      string `json:"deviceId,omitempty"`
	DeviceName    string `json:"deviceName,omitempty"`
	// RecoveryToken is the legacy single-server recovery token. It is kept
	// for compatibility; RecoveryTokens holds one token per SnetServ.
	RecoveryToken string `json:"recoveryToken,omitempty"`
	// RecoveryTokens maps a canonical SnetServ URL to its recovery token.
	RecoveryTokens map[string]string       `json:"recoveryTokens,omitempty"`
	Networks       map[string]*NetworkCfg  `json:"networks,omitempty"`     // key = network ID
	PendingJoins   map[string]*PendingJoin `json:"pendingJoins,omitempty"` // key = pending ID`
	// WireGuardExports stores generated WireGuard configs by "nid/nodeID".
	// The private key is deliberately local-only and never uploaded.
	WireGuardExports map[string]WireGuardExport `json:"wireGuardExports,omitempty"`

	// KeyRotationDays is the interval in days between automatic WireGuard key
	// rotations (0 disables rotation). LastKeyRotatedAt is the unix second of
	// the last rotation (or of daemon startup when unset) used to schedule the
	// next one; both persist so a restart cannot reset the clock.
	KeyRotationDays  int   `json:"keyRotationDays,omitempty"`
	LastKeyRotatedAt int64 `json:"lastKeyRotatedAt,omitempty"`

	// WebPasswordHash is the bcrypt hash of the web console login password.
	// Empty means no password is set (authentication disabled).
	WebPasswordHash string `json:"webPasswordHash,omitempty"`

	// LegalAcceptance is recorded locally after the user accepts the current
	// user/privacy agreement. It is never uploaded to a coordination server.
	LegalAcceptedVersion  string `json:"legalAcceptedVersion,omitempty"`
	LegalAcceptedAt       int64  `json:"legalAcceptedAt,omitempty"`
	LegalAcceptedPlatform string `json:"legalAcceptedPlatform,omitempty"`

	// DefaultServerIP optionally pins the TCP dial address for the official
	// coordination server (DefaultServer) to a literal IP, so the control
	// plane works without client-side DNS. The URL hostname is kept for TLS.
	DefaultServerIP string `json:"defaultServerIp,omitempty"`

	// DefaultServerURL is the coordination server used for new networks when
	// the create request leaves the address empty. New clients are preset to
	// constants.DefaultServer; an empty value means the user explicitly
	// cleared it, so create requests require an address.
	DefaultServerURL string `json:"defaultServerUrl,omitempty"`

	// Language is the UI language preference shared with native shells:
	// auto, zh-CN, zh-TW or en.
	Language string `json:"language,omitempty"`

	// NATMapping enables automatic inbound port mapping (UPnP-IGD /
	// NAT-PMP / PCP) for this device's WireGuard ports. nil means enabled:
	// the product is zero-config, and a device whose gateway cooperates gets
	// a stable direct endpoint with no user action. Set to false to opt out
	// (security-sensitive deployments).
	NATMapping *bool `json:"natMapping,omitempty"`

	// AllowRelay makes this device act as a relay gateway for the networks
	// it belongs to: it forwards traffic for the subnets the network owner
	// delegated to it. Default false — a device only becomes a gateway when
	// the user explicitly allows it.
	//
	// Enabling it also requires the local gateway setup (IP forwarding plus
	// NAT masquerading) to succeed; when it fails the daemon reports the
	// error instead of silently advertising a gateway that cannot forward.
	AllowRelay bool `json:"allowRelay,omitempty"`

	// UseRelay is retained for compatibility with older clients. New clients
	// use RouteEnabled to control each delegated CIDR independently.
	UseRelay *bool `json:"useRelay,omitempty"`

	// RouteEnabled stores per-route preferences keyed by "networkID|cidr".
	// A missing key means enabled, preserving the original all-routes-on
	// behavior when upgrading an existing config.
	RouteEnabled map[string]bool `json:"routeEnabled,omitempty"`

	// CreateCodes remembers verified network-creation codes per coordination
	// server so the user does not re-enter them for every create, until the
	// server rotates its policy/code.
	CreateCodes map[string]SavedCreateCode `json:"createCodes,omitempty"`

	// FileTransferDir overrides where received files are saved. Empty uses the
	// platform default (Downloads when present, otherwise <config dir>/downloads).
	FileTransferDir string `json:"fileTransferDir,omitempty"`
	// File-transfer resource limits. Zero/omitted values use safe defaults; a
	// positive value overrides them. MaxFileBytes and MaxTotalBytes are checked
	// before hashing/staging/accepting, and MinFreeBytes is reserved on the
	// receiver's save volume so a transfer cannot fill the disk.
	FileTransferMaxFileBytes  int64 `json:"fileTransferMaxFileBytes,omitempty"`
	FileTransferMaxTotalBytes int64 `json:"fileTransferMaxTotalBytes,omitempty"`
	FileTransferMinFreeBytes  int64 `json:"fileTransferMinFreeBytes,omitempty"`

	// Notifications stores shared request/result notification preferences for
	// desktop, Android and Web adapters. Missing fields keep defaults.
	Notifications NotificationPrefs `json:"notifications,omitempty"`

	// RemoteSSH configures this device as an SSH target. The Snet-side
	// gateway forwards connections from active network peers to the local
	// sshd and never exposes credentials to the coordination server.
	RemoteSSH RemoteSSHConfig `json:"remoteSsh,omitempty"`
	// SSHProfiles stores optional per-target connection profiles
	// ("nid|nodeId" -> profile) on this device only. Passwords/private keys
	// never leave the local config file.
	SSHProfiles map[string]SSHProfile `json:"sshProfiles,omitempty"`
	// SSHKnownHosts stores TOFU host-key fingerprints per target.
	SSHKnownHosts map[string]string `json:"sshKnownHosts,omitempty"`
	// SSHAI configures the optional OpenAI-compatible assistant used by the
	// SSH window. Keys stay local to this device.
	SSHAI SSHAIConfig `json:"sshAi,omitempty"`
}

// RemoteSSHConfig controls the target-side SSH gateway.
type RemoteSSHConfig struct {
	Enabled     bool `json:"enabled,omitempty"`
	LocalPort   int  `json:"localPort,omitempty"`
	GatewayPort int  `json:"gatewayPort,omitempty"`
}

// EffectiveLocalPort returns the configured local sshd port or the default.
func (c RemoteSSHConfig) EffectiveLocalPort() int {
	if c.LocalPort > 0 && c.LocalPort <= 65535 {
		return c.LocalPort
	}
	return protocol.DefaultSSHLocalPort
}

// EffectiveGatewayPort returns the configured Snet gateway port or default.
func (c RemoteSSHConfig) EffectiveGatewayPort() int {
	if c.GatewayPort > 0 && c.GatewayPort <= 65535 {
		return c.GatewayPort
	}
	return protocol.DefaultSSHGatewayPort
}

// SSHProfile is a local-only saved login profile for a remote SSH target.
type SSHProfile struct {
	Username   string `json:"username,omitempty"`
	AuthType   string `json:"authType,omitempty"` // password | key
	Password   string `json:"password,omitempty"`
	PrivateKey string `json:"privateKey,omitempty"`
	Passphrase string `json:"passphrase,omitempty"`
	UpdatedAt  int64  `json:"updatedAt,omitempty"`
}

// SSHAIConfig configures the daemon-side OpenAI-compatible assistant.
type SSHAIConfig struct {
	BaseURL      string `json:"baseUrl,omitempty"`
	Model        string `json:"model,omitempty"`
	APIKey       string `json:"apiKey,omitempty"`
	ApprovalMode string `json:"approvalMode,omitempty"` // smart | always | auto
}

// Configured reports whether the provider has enough settings to make calls.
// APIKey is optional so local OpenAI-compatible servers can run without auth.
func (c SSHAIConfig) Configured() bool {
	return strings.TrimSpace(c.BaseURL) != "" && strings.TrimSpace(c.Model) != ""
}

// EffectiveApprovalMode normalizes unknown modes to smart approval.
func (c SSHAIConfig) EffectiveApprovalMode() string {
	switch strings.ToLower(strings.TrimSpace(c.ApprovalMode)) {
	case "always", "auto":
		return strings.ToLower(strings.TrimSpace(c.ApprovalMode))
	default:
		return "smart"
	}
}

// RelayAllowed reports whether this device may act as a relay gateway.
func (c *Config) RelayAllowed() bool {
	return c != nil && c.AllowRelay
}

// RelayUsed reports whether this device honours the network's delegated
// relay routes. Disabled by default means "used"; only an explicit false
// turns it off.
func (c *Config) RelayUsed() bool {
	return c != nil && (c.UseRelay == nil || *c.UseRelay)
}

// RouteAllowed reports whether a delegated route is enabled locally.
func (c *Config) RouteAllowed(nid, cidr string) bool {
	if c == nil || c.RouteEnabled == nil {
		return true
	}
	enabled, ok := c.RouteEnabled[nid+"|"+cidr]
	return !ok || enabled
}

// SetRouteAllowed updates and returns whether the stored value changed.
func (c *Config) SetRouteAllowed(nid, cidr string, enabled bool) bool {
	if c == nil {
		return false
	}
	key := nid + "|" + cidr
	if c.RouteEnabled == nil {
		c.RouteEnabled = make(map[string]bool)
	}
	if old, ok := c.RouteEnabled[key]; ok && old == enabled {
		return false
	}
	c.RouteEnabled[key] = enabled
	return true
}

// SavedCreateCode returns the remembered code for server, if any.
func (c *Config) SavedCreateCode(server string) (SavedCreateCode, bool) {
	if c == nil || len(c.CreateCodes) == 0 {
		return SavedCreateCode{}, false
	}
	v, ok := c.CreateCodes[normalizeServer(strings.TrimSpace(server))]
	return v, ok
}

// SetSavedCreateCode stores or refreshes the remembered code and returns
// whether anything changed.
func (c *Config) SetSavedCreateCode(server, code string, updatedAt int64) bool {
	if c == nil || strings.TrimSpace(code) == "" {
		return false
	}
	key := normalizeServer(strings.TrimSpace(server))
	if key == "" {
		return false
	}
	if c.CreateCodes == nil {
		c.CreateCodes = make(map[string]SavedCreateCode)
	}
	if old, ok := c.CreateCodes[key]; ok && old.Code == code && old.UpdatedAt == updatedAt {
		return false
	}
	c.CreateCodes[key] = SavedCreateCode{Code: code, UpdatedAt: updatedAt}
	return true
}

// ClearSavedCreateCode forgets the remembered code for server.
func (c *Config) ClearSavedCreateCode(server string) bool {
	if c == nil || len(c.CreateCodes) == 0 {
		return false
	}
	key := normalizeServer(strings.TrimSpace(server))
	if _, ok := c.CreateCodes[key]; !ok {
		return false
	}
	delete(c.CreateCodes, key)
	return true
}

func ConfigPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	dir = filepath.Join(dir, "virtual-net")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return filepath.Join(dir, "config.json"), nil
}

// migrateConfig fills per-record compatibility fields and presets the official
// coordination server for configurations created before it was the default.
// It is idempotent and preserves a later explicit clear.
func migrateConfig(c *Config) {
	if c == nil {
		return
	}
	if c.SchemaVersion < configSchemaVersion {
		if c.DefaultServerURL == "" {
			c.DefaultServerURL = constants.DefaultServer
		}
		c.SchemaVersion = configSchemaVersion
	}
	for _, nc := range c.Networks {
		if nc != nil && nc.SnetServURL == "" {
			nc.SnetServURL = constants.DefaultServer
		}
	}
	for _, pj := range c.PendingJoins {
		if pj != nil && pj.SnetServURL == "" {
			pj.SnetServURL = constants.DefaultServer
		}
	}
	if c.RecoveryToken != "" && len(c.RecoveryTokens) == 0 {
		c.RecoveryTokens = map[string]string{constants.DefaultServer: c.RecoveryToken}
	}
}

// LoadConfigAt loads config from an explicit path (used for multi-instance
// testing); empty path falls back to the user config dir. v1 single-network
// configs are migrated to the v2 multi-network schema in place.
func LoadConfigAt(path string) (*Config, error) {
	if path == "" {
		return LoadConfig()
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			c := &Config{WireguardPort: protocol.DefaultWGPort}
			migrateConfig(c)
			return c, nil
		}
		return nil, err
	}
	cfg, err := parseConfig(data)
	if err != nil {
		return nil, err
	}
	var box *secretBox
	if configHasEncryptedSecrets(cfg) {
		box, err = loadSecretBox(path)
		if err != nil {
			return nil, err
		}
	}
	_, plaintextSecrets, err := cfg.decryptSecrets(box)
	if err != nil {
		return nil, err
	}
	if hasLegacyGlobalServerFields(data) || plaintextSecrets {
		// Ignore and remove old global server fields; encrypt any legacy
		// plaintext SSH/AI secrets on the next atomic save.
		if err := cfg.SaveAt(path); err != nil {
			return nil, fmt.Errorf("保存迁移后的配置失败：%w", err)
		}
	}
	return cfg, nil
}

func hasLegacyGlobalServerFields(data []byte) bool {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return false
	}
	if _, ok := raw["serverAddr"]; ok {
		return true
	}
	_, ok := raw["defaultSnetServUrl"]
	return ok
}

func parseConfig(data []byte) (*Config, error) {
	// The legacy schema kept networkId/nodeId/ip/token/pairingCode at the top
	// level; unmarshal those too so v1 configs migrate cleanly.
	var raw struct {
		Config
		NetworkID   string `json:"networkId"`
		NodeID      string `json:"nodeId"`
		IP          string `json:"ip"`
		Token       string `json:"token"`
		PairingCode string `json:"pairingCode"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	c := raw.Config
	if c.WireguardPort == 0 {
		c.WireguardPort = protocol.DefaultWGPort
	}
	if c.Networks == nil && raw.NetworkID != "" && raw.Token != "" {
		c.Networks = map[string]*NetworkCfg{
			raw.NetworkID: {
				NodeID:      raw.NodeID,
				IP:          raw.IP,
				Token:       raw.Token,
				PairingCode: raw.PairingCode,
				Subnet:      defaultSubnet,
				Port:        c.WireguardPort,
				Active:      true,
			},
		}
	}
	migrateConfig(&c)
	return &c, nil
}

func LoadConfig() (*Config, error) {
	path, err := ConfigPath()
	if err != nil {
		return nil, err
	}
	return LoadConfigAt(path)
}

func (c *Config) Save() error {
	path, err := ConfigPath()
	if err != nil {
		return err
	}
	return c.SaveAt(path)
}

// SaveAt persists the config to an explicit path, creating parent dirs.
func (c *Config) SaveAt(path string) error {
	dir := filepath.Dir(path)
	if dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	toSave := c
	if box, err := loadOrCreateSecretBoxIfNeeded(c, path); err != nil {
		return err
	} else if box != nil {
		sealed, _, err := c.sealSecrets(box)
		if err != nil {
			return err
		}
		toSave = sealed
	}
	data, err := json.MarshalIndent(toSave, "", "  ")
	if err != nil {
		return err
	}
	// Write to a sibling temp file and rename. A crash or SIGTERM while
	// saving must not leave a truncated config behind: losing config.json
	// loses the legal acceptance, which would re-open first-run onboarding.
	tmp, err := os.CreateTemp(dir, ".snet-config-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		// Windows cannot replace an existing file with Rename. Keep the
		// fallback only there; Unix keeps the atomic path above.
		if removeErr := os.Remove(path); removeErr != nil && !os.IsNotExist(removeErr) {
			return err
		}
		if renameErr := os.Rename(tmpName, path); renameErr != nil {
			return renameErr
		}
	}
	return nil
}
