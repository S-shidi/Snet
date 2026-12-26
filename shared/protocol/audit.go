package protocol

// AuditEvent is the public audit-log record returned by the network audit API.
// The server writes these records for security-relevant management actions.
type AuditEvent struct {
	Time        int64  `json:"time"`
	Action      string `json:"action"`
	NetworkID   string `json:"networkId,omitempty"`
	NetworkName string `json:"networkName,omitempty"`
	NodeID      string `json:"nodeId,omitempty"`
	DeviceID    string `json:"deviceId,omitempty"`
	DeviceName  string `json:"deviceName,omitempty"`
	Actor       string `json:"actor,omitempty"`
	ActorType   string `json:"actorType,omitempty"`
	ActorRole   string `json:"actorRole,omitempty"`
	RemoteIP    string `json:"remoteIp,omitempty"`
	Result      string `json:"result,omitempty"`
	Detail      string `json:"detail,omitempty"`
	RequestID   string `json:"requestId,omitempty"`
}
