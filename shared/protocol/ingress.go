package protocol

// IngressRoute is an owner-configured public mapping: a domain is proxied to
// one device's service inside a network.
type IngressRoute struct {
	ID             string `json:"id"`
	NetworkID      string `json:"networkId"`
	TargetNodeID   string `json:"targetNodeId"`
	TargetDeviceID string `json:"targetDeviceId,omitempty"`
	// TargetIP is set for a subnet-route target. Such a route has no single
	// target node: TargetGatewayNodeID is the member gateway whose CIDR route
	// covers the address, and TargetRouteCIDR pins the route the mapping was
	// configured against. All three fields are empty for legacy device routes.
	TargetIP            string `json:"targetIp,omitempty"`
	TargetGatewayNodeID string `json:"targetGatewayNodeId,omitempty"`
	TargetRouteCIDR     string `json:"targetRouteCidr,omitempty"`
	// AllowIngress is the effective per-mapping consent returned by the API.
	AllowIngress bool `json:"allowIngress"`
	// TargetConsent persists an explicit per-mapping decision. Nil keeps the
	// legacy fallback to the target device/route consent so existing mappings
	// survive upgrades without changing state. It is stripped from API views.
	TargetConsent *bool  `json:"targetConsent,omitempty"`
	Name          string `json:"name,omitempty"`
	Domain        string `json:"domain"`
	Scheme        string `json:"scheme"` // upstream scheme: http|https
	Port          int    `json:"port"`
	Enabled       bool   `json:"enabled"`
	Status        string `json:"status,omitempty"` // pending|active|error
	LastError     string `json:"lastError,omitempty"`
	// AuthMode is the public-entry authentication mode: ""/none/basic.
	AuthMode      string   `json:"authMode,omitempty"`
	AuthUser      string   `json:"authUser,omitempty"`
	AuthHash      string   `json:"authHash,omitempty"` // persisted + edge only; never returned by API
	PinHash       string   `json:"pinHash,omitempty"`  // persisted + edge only; never returned by API
	AllowIPs      []string `json:"allowIps,omitempty"`
	AllowMethods  []string `json:"allowMethods,omitempty"`
	DenyPaths     []string `json:"denyPaths,omitempty"`
	AllowedUsers  []string `json:"allowedUsers,omitempty"`
	AllowedGroups []string `json:"allowedGroups,omitempty"`
	CreatedAt     int64    `json:"createdAt"`
	UpdatedAt     int64    `json:"updatedAt"`
}

type CreateIngressReq struct {
	// TargetKind is "device" (default when omitted) or "ip". For "ip",
	// TargetIP must fall inside an explicit CIDR route on a non-Hub gateway;
	// TargetNodeID must be empty.
	TargetKind    string   `json:"targetKind,omitempty"`
	TargetNodeID  string   `json:"targetNodeId,omitempty"`
	TargetIP      string   `json:"targetIp,omitempty"`
	Name          string   `json:"name,omitempty"`
	Domain        string   `json:"domain"`
	Scheme        string   `json:"scheme,omitempty"`
	Port          int      `json:"port"`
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

type UpdateIngressReq struct {
	Name          string   `json:"name,omitempty"`
	Domain        string   `json:"domain,omitempty"`
	Scheme        string   `json:"scheme,omitempty"`
	Port          int      `json:"port,omitempty"`
	Enabled       *bool    `json:"enabled,omitempty"`
	TargetKind    string   `json:"targetKind,omitempty"`
	TargetNodeID  string   `json:"targetNodeId,omitempty"`
	TargetIP      string   `json:"targetIp,omitempty"`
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

type SetIngressAllowedReq struct {
	Allow bool `json:"allow"`
}

// IngressEdgeRoute is the edge-facing view of a route. Upstream is the target
// device IP as reachable from the Hub WireGuard interface.
type IngressEdgeRoute struct {
	ID            string   `json:"id"`
	Domain        string   `json:"domain"`
	Upstream      string   `json:"upstream"`
	Scheme        string   `json:"scheme"`
	Port          int      `json:"port"`
	AuthMode      string   `json:"authMode,omitempty"`
	AuthUser      string   `json:"authUser,omitempty"`
	AuthHash      string   `json:"authHash,omitempty"`
	PinHash       string   `json:"pinHash,omitempty"`
	AllowIPs      []string `json:"allowIps,omitempty"`
	AllowMethods  []string `json:"allowMethods,omitempty"`
	DenyPaths     []string `json:"denyPaths,omitempty"`
	AllowedUsers  []string `json:"allowedUsers,omitempty"`
	AllowedGroups []string `json:"allowedGroups,omitempty"`
}

type IngressEdgeConfig struct {
	NetworkID string             `json:"networkId,omitempty"`
	Routes    []IngressEdgeRoute `json:"routes"`
}

type IngressRouteStatus struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
}

type IngressEdgeStatusReq struct {
	Routes []IngressRouteStatus `json:"routes"`
}
