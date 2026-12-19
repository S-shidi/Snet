package protocol

// Diagnostic log upload limits. Clients trim the log before upload; the
// server validates the decoded text length again.
const (
	DiagnosticLogMaxBytes     = 256 << 10
	DiagnosticLogReasonMaxLen = 200
	DiagnosticLogFieldMaxLen  = 128
	DiagnosticLogListLimit    = 100
)

// DiagnosticLogUploadReq is sent by a member node to its coordination server.
// The caller is authenticated by its node bearer token; network, node and
// device identity are derived by the server.
type DiagnosticLogUploadReq struct {
	Text       string `json:"text"`
	Reason     string `json:"reason,omitempty"`
	Platform   string `json:"platform,omitempty"`
	AppVersion string `json:"appVersion,omitempty"`
	OSVersion  string `json:"osVersion,omitempty"`
}

// DiagnosticLogSummary is the admin-list view of one uploaded log.
type DiagnosticLogSummary struct {
	ID         string `json:"id"`
	NetworkID  string `json:"networkId"`
	NodeID     string `json:"nodeId"`
	DeviceID   string `json:"deviceId,omitempty"`
	DeviceName string `json:"deviceName,omitempty"`
	Platform   string `json:"platform,omitempty"`
	AppVersion string `json:"appVersion,omitempty"`
	OSVersion  string `json:"osVersion,omitempty"`
	Reason     string `json:"reason,omitempty"`
	SizeBytes  int    `json:"sizeBytes"`
	ReceivedAt int64  `json:"receivedAt"`
}

// DiagnosticLogDetail includes the uploaded text for the admin viewer.
type DiagnosticLogDetail struct {
	DiagnosticLogSummary
	Text string `json:"text"`
}

type DiagnosticLogListResp struct {
	Items []DiagnosticLogSummary `json:"items"`
}

type DiagnosticLogUploadResp struct {
	ID         string `json:"id"`
	ReceivedAt int64  `json:"receivedAt"`
}
