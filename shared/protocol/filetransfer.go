package protocol

import (
	"strings"
	"unicode/utf8"
)

// FileTransferCapability is advertised by devices that can send and receive
// peer-to-peer file transfers over the Snet tunnel.
const FileTransferCapability = "file-transfer"

// FileTransferCapabilityV2 advertises resumable/reconnecting file transfers.
// Devices that support v2 keep advertising FileTransferCapability too so old
// peers and servers continue to work.
const FileTransferCapabilityV2 = "file-transfer-v2"

const (
	// FileTransferMaxFiles bounds the number of files in a single offer.
	FileTransferMaxFiles = 64
	// FileTransferMaxNameBytes bounds one filename stored in metadata.
	FileTransferMaxNameBytes = 255
	// FileTransferHardMaxTotalBytes is a protocol-level sanity ceiling for one
	// offer's total size (1 TiB). Clients enforce their own configurable lower
	// limits and disk reserve checks; servers use this only to reject absurd
	// metadata before storing it.
	FileTransferHardMaxTotalBytes int64 = 1 << 40
	// FileTransferMaxSessionIDBytes bounds an optional continuous-transfer
	// session identifier. The server only stores and relays it.
	FileTransferMaxSessionIDBytes = 128
	// FileTransferOfferTimeout is how long a pending offer waits for the
	// receiver to accept or decline.
	FileTransferOfferTimeout = 120 // seconds
	// FileTransferTransferTimeout bounds an accepted transfer. The server only
	// stores metadata; content flows over WireGuard. Active transfers refresh
	// this lease with progress heartbeats.
	FileTransferTransferTimeout    = 30 * 60 // seconds
	FileTransferProtocolLegacy     = 1
	FileTransferProtocolResume     = 2
	FileTransferMaxProtocolVersion = FileTransferProtocolResume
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
	ID        string `json:"id"`
	NetworkID string `json:"networkId"`
	SessionID string `json:"sessionId,omitempty"`
	// ProtocolVersion selects the tunnel transfer protocol: 1 is the legacy
	// single-request upload, 2 is resumable per-file upload. The coordination
	// server negotiates it down to 1 for old peers/servers.
	ProtocolVersion int                `json:"protocolVersion,omitempty"`
	SenderNodeID    string             `json:"senderNodeId"`
	SenderName      string             `json:"senderName,omitempty"`
	ReceiverNodeID  string             `json:"receiverNodeId"`
	ReceiverName    string             `json:"receiverName,omitempty"`
	Files           []FileTransferFile `json:"files"`
	TotalBytes      int64              `json:"totalBytes"`
	Status          string             `json:"status"`
	Reason          string             `json:"reason,omitempty"`
	CreatedAt       int64              `json:"createdAt"`
	UpdatedAt       int64              `json:"updatedAt"`
	ExpiresAt       int64              `json:"expiresAt"`
	Port            int                `json:"port,omitempty"`
	Token           string             `json:"token,omitempty"`
	// Local-only progress fields filled in by the local daemon; the
	// coordination server never stores or returns them.
	BytesDone   int64    `json:"bytesDone,omitempty"`
	CurrentFile string   `json:"currentFile,omitempty"`
	LocalPaths  []string `json:"localPaths,omitempty"`
	SaveDir     string   `json:"saveDir,omitempty"`
	Error       string   `json:"error,omitempty"`
	// Local-only retry/resume progress fields; never stored by the server.
	Retrying     bool  `json:"retrying,omitempty"`
	RetryCount   int   `json:"retryCount,omitempty"`
	RetryInMs    int64 `json:"retryInMs,omitempty"`
	ResumeOffset int64 `json:"resumeOffset,omitempty"`
	ResumedFrom  int64 `json:"resumedFrom,omitempty"`
	Retryable    bool  `json:"retryable,omitempty"`
}

// FileTransferOfferReq creates a pending transfer offer for a target member.
// SessionID continues a receiver-approved transfer session; the receiver's
// daemon decides locally whether that session is still open.
type FileTransferOfferReq struct {
	TargetNodeID    string             `json:"targetNodeId"`
	Files           []FileTransferFile `json:"files"`
	SessionID       string             `json:"sessionId,omitempty"`
	ProtocolVersion int                `json:"protocolVersion,omitempty"`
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
// (sender) transfers, including persisted terminal history until the caller
// deletes or clears it. Other participants' records are never included.
type FileTransferListResp struct {
	Incoming []FileTransfer `json:"incoming"`
	Outgoing []FileTransfer `json:"outgoing"`
}

// FileTransferStateResp returns one transfer for a participant.
type FileTransferStateResp struct {
	Transfer *FileTransfer `json:"transfer,omitempty"`
}

// FileTransferClearResp reports how many history records were cleared for the
// caller. Cleared records are hidden for the caller only.
type FileTransferClearResp struct {
	Cleared int `json:"cleared"`
}

var fileTransferReservedWinNames = map[string]bool{
	"CON": true, "PRN": true, "AUX": true, "NUL": true,
	"CONIN$": true, "CONOUT$": true, "CLOCK$": true,
	"COM1": true, "COM2": true, "COM3": true, "COM4": true, "COM5": true,
	"COM6": true, "COM7": true, "COM8": true, "COM9": true,
	"LPT1": true, "LPT2": true, "LPT3": true, "LPT4": true, "LPT5": true,
	"LPT6": true, "LPT7": true, "LPT8": true, "LPT9": true,
}

func fileTransferReservedWinName(name string) bool {
	stem := name
	if i := strings.IndexByte(stem, '.'); i >= 0 {
		stem = stem[:i]
	}
	return fileTransferReservedWinNames[strings.ToUpper(strings.TrimSpace(stem))]
}

func truncateFileTransferUTF8(s string, max int) string {
	if max <= 0 {
		return ""
	}
	if len(s) <= max {
		return s
	}
	var b strings.Builder
	b.Grow(max)
	for _, r := range s {
		n := utf8.RuneLen(r)
		if n < 0 {
			r = utf8.RuneError
			n = utf8.RuneLen(r)
		}
		if b.Len()+n > max {
			break
		}
		b.WriteRune(r)
	}
	return b.String()
}

func fileTransferExtension(name string) string {
	ext := ""
	if i := strings.LastIndexByte(name, '.'); i > 0 {
		ext = name[i:]
	}
	if len(ext) > 32 || strings.ContainsAny(ext, "/\\") {
		return ""
	}
	return ext
}

// SanitizeFileTransferName turns a user-supplied path/name into a safe single
// filename that works on Unix, macOS and Windows. It keeps the extension when
// truncating to FileTransferMaxNameBytes and never returns an empty name.
func SanitizeFileTransferName(raw string) string {
	name := strings.ReplaceAll(raw, "\\", "/")
	if i := strings.LastIndexByte(name, '/'); i >= 0 {
		name = name[i+1:]
	}
	name = strings.ToValidUTF8(name, "_")
	var b strings.Builder
	for _, r := range name {
		if r == 0 || r < 0x20 || r == 0x7f {
			b.WriteByte('_')
			continue
		}
		b.WriteRune(r)
	}
	name = strings.TrimSpace(b.String())
	for strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") {
		name = strings.TrimRight(name, ". ")
	}
	if name == "" || name == "." || name == ".." {
		name = "file"
	}
	if fileTransferReservedWinName(name) {
		name = "_" + name
	}
	if len(name) > FileTransferMaxNameBytes {
		ext := fileTransferExtension(name)
		base := strings.TrimSuffix(name, ext)
		maxBase := FileTransferMaxNameBytes - len(ext)
		if maxBase < 1 {
			ext = ""
			base = name
			maxBase = FileTransferMaxNameBytes
		}
		base = strings.TrimRight(truncateFileTransferUTF8(base, maxBase), ". ")
		if base == "" {
			base = "file"
		}
		name = base + ext
		if fileTransferReservedWinName(name) {
			name = "_" + name
			if len(name) > FileTransferMaxNameBytes {
				ext = fileTransferExtension(name)
				base = strings.TrimSuffix(name, ext)
				base = strings.TrimRight(truncateFileTransferUTF8(base, FileTransferMaxNameBytes-len(ext)), ". ")
				if base == "" {
					base = "file"
				}
				name = base + ext
			}
		}
	}
	return name
}

// FileTransferNameValid reports whether name is already a canonical safe
// single filename accepted for metadata storage. It rejects path components,
// control characters, invalid UTF-8 and names Windows cannot create.
func FileTransferNameValid(name string) bool {
	if name == "" || len(name) > FileTransferMaxNameBytes || !utf8.ValidString(name) {
		return false
	}
	if name == "." || name == ".." || strings.TrimSpace(name) != name {
		return false
	}
	if strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") {
		return false
	}
	if fileTransferReservedWinName(name) {
		return false
	}
	for _, r := range name {
		if r == 0 || r < 0x20 || r == 0x7f || r == '/' || r == '\\' {
			return false
		}
	}
	return SanitizeFileTransferName(name) == name
}
