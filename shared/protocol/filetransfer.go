package protocol

// FileTransferCapability is advertised by devices that can send and receive
// peer-to-peer file transfers over the Snet tunnel.
const FileTransferCapability = "file-transfer"

const (
	// FileTransferMaxFiles bounds the number of files in a single offer.
	FileTransferMaxFiles = 64
	// FileTransferMaxNameBytes bounds one filename stored in metadata.
	FileTransferMaxNameBytes = 255
	// FileTransferMaxSessionIDBytes bounds an optional continuous-transfer
	// session identifier. The server only stores and relays it.
	FileTransferMaxSessionIDBytes = 128
	// FileTransferOfferTimeout is how long a pending offer waits for the
	// receiver to accept or decline.
	FileTransferOfferTimeout = 120 // seconds
	// FileTransferTransferTimeout bounds an accepted transfer. The server only
	// stores metadata; content flows over WireGuard.
	FileTransferTransferTimeout = 30 * 60 // seconds
)

const (
	FileTransferPending      = "pending"
	FileTransferAccepted     = "accepted"
	FileTransferTransferring = "transferring"
	FileTransferCompleted    = "completed"
	FileTransferDeclined     = "declined"
	FileTransferCancelled    = "cancelled"
	FileTransferExpired      = "expired"
	FileTransferFailed       = "failed"
)

// FileTransferFile describes one file in an offer. Content never passes
// through the coordination server.
type FileTransferFile struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	Mime   string `json:"mime,omitempty"`
	SHA256 string `json:"sha256,omitempty"`
}

// FileTransfer is the ephemeral metadata/approval state for one transfer from
// a sender node to a single receiver node. Port and Token are only populated
// for the two participants after the receiver accepts and starts its
// temporary WireGuard listener.
type FileTransfer struct {
	ID             string             `json:"id"`
	NetworkID      string             `json:"networkId"`
	SessionID      string             `json:"sessionId,omitempty"`
	SenderNodeID   string             `json:"senderNodeId"`
	SenderName     string             `json:"senderName,omitempty"`
	ReceiverNodeID string             `json:"receiverNodeId"`
	ReceiverName   string             `json:"receiverName,omitempty"`
	Files          []FileTransferFile `json:"files"`
	TotalBytes     int64              `json:"totalBytes"`
	Status         string             `json:"status"`
	Reason         string             `json:"reason,omitempty"`
	CreatedAt      int64              `json:"createdAt"`
	UpdatedAt      int64              `json:"updatedAt"`
	ExpiresAt      int64              `json:"expiresAt"`
	Port           int                `json:"port,omitempty"`
	Token          string             `json:"token,omitempty"`
	// Local-only progress fields filled in by the local daemon; the
	// coordination server never stores or returns them.
	BytesDone   int64    `json:"bytesDone,omitempty"`
	CurrentFile string   `json:"currentFile,omitempty"`
	LocalPaths  []string `json:"localPaths,omitempty"`
	SaveDir     string   `json:"saveDir,omitempty"`
	Error       string   `json:"error,omitempty"`
}

// FileTransferOfferReq creates a pending transfer offer for a target member.
// SessionID continues a receiver-approved transfer session; the receiver's
// daemon decides locally whether that session is still open.
type FileTransferOfferReq struct {
	TargetNodeID string             `json:"targetNodeId"`
	Files        []FileTransferFile `json:"files"`
	SessionID    string             `json:"sessionId,omitempty"`
}

// FileTransferAcceptReq is sent by the receiver after its temporary listener
// is already bound. Token is the one-time bearer secret the sender must present
// on the WireGuard data path.
type FileTransferAcceptReq struct {
	Port  int    `json:"port"`
	Token string `json:"token"`
}

// FileTransferUpdateReq updates a transfer's lifecycle state.
type FileTransferUpdateReq struct {
	Status string `json:"status"`
	Reason string `json:"reason,omitempty"`
}

// FileTransferListResp lists the caller's incoming (receiver) and outgoing
// (sender) transfers, including short-lived terminal results.
type FileTransferListResp struct {
	Incoming []FileTransfer `json:"incoming"`
	Outgoing []FileTransfer `json:"outgoing"`
}

// FileTransferStateResp returns one transfer for a participant.
type FileTransferStateResp struct {
	Transfer *FileTransfer `json:"transfer,omitempty"`
}
