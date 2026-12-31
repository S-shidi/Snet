package client

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/S-shidi/snet/shared/buildinfo"
	"github.com/S-shidi/snet/shared/protocol"
)

// DiagnosticUploadResult is returned to the local UI after a successful
// diagnostic upload. It intentionally does not echo the uploaded text.
type DiagnosticUploadResult struct {
	ID         string `json:"id"`
	NetworkID  string `json:"networkId"`
	Server     string `json:"server"`
	AppVersion string `json:"appVersion"`
	ReceivedAt int64  `json:"receivedAt"`
}

var diagnosticRedactors = []struct {
	re   *regexp.Regexp
	repl string
}{
	{regexp.MustCompile(`(?i)(authorization\s*[:=]\s*bearer\s+)\S+`), "${1}<redacted>"},
	{regexp.MustCompile(`(?i)(x-ctl-token\s*[:=]\s*)\S+`), "${1}<redacted>"},
	{regexp.MustCompile(`(?i)(x-file-transfer-token\s*[:=]\s*)\S+`), "${1}<redacted>"},
	{regexp.MustCompile(`(?i)((?:password|passwd|private[_-]?key|recovery[_-]?token|api[_-]?key)\s*["']?\s*[:=]\s*["']?)\S+`), "${1}<redacted>"},
	{regexp.MustCompile(`snet://[^\s]+`), "snet://<redacted>"},
	{regexp.MustCompile(`https?://[^\s]+invite[^\s]+`), "<invite-url-redacted>"},
}

func sanitizeDiagnosticText(text string) string {
	if !utf8.ValidString(text) {
		text = strings.ToValidUTF8(text, "?")
	}
	for _, r := range diagnosticRedactors {
		text = r.re.ReplaceAllString(text, r.repl)
	}
	text = strings.TrimSpace(text)
	if len(text) > protocol.DiagnosticLogMaxBytes {
		// Keep the newest tail; it usually contains the failing operation.
		cut := len(text) - protocol.DiagnosticLogMaxBytes
		if cut < len(text) && !utf8.RuneStart(text[cut]) {
			for cut < len(text) && !utf8.RuneStart(text[cut]) {
				cut++
			}
		}
		text = text[cut:]
	}
	return text
}

// UploadDiagnostics gathers the daemon's current diagnostic log and uploads
// it through an authenticated network membership. It works even when the VPN
// data tunnel failed to establish, because the control-plane daemon and its
// network token are independent of the TUN device.
func (d *Daemon) UploadDiagnostics(ctx context.Context, nid, reason, platform, osVersion, appVersion string) (DiagnosticUploadResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()

	d.mu.Lock()
	chosen := strings.TrimSpace(nid)
	if chosen != "" {
		nc := d.cfg.Networks[chosen]
		if nc == nil || nc.Token == "" {
			d.mu.Unlock()
			return DiagnosticUploadResult{}, fmt.Errorf("网络 %s 未找到或缺少凭据", chosen)
		}
	} else {
		type candidate struct {
			nid    string
			active bool
			joined string
		}
		var cs []candidate
		for id, nc := range d.cfg.Networks {
			if nc == nil || nc.Token == "" {
				continue
			}
			cs = append(cs, candidate{nid: id, active: nc.Active, joined: nc.JoinedAt})
		}
		if len(cs) == 0 {
			d.mu.Unlock()
			return DiagnosticUploadResult{}, errors.New("尚未加入任何网络，无法上传诊断日志")
		}
		sort.Slice(cs, func(i, j int) bool {
			if cs[i].active != cs[j].active {
				return cs[i].active
			}
			if cs[i].joined != cs[j].joined {
				return cs[i].joined > cs[j].joined
			}
			return cs[i].nid < cs[j].nid
		})
		chosen = cs[0].nid
	}
	token := d.cfg.Networks[chosen].Token
	d.mu.Unlock()

	snap, err := d.networkAPISnapshotContext(ctx, chosen)
	if err != nil {
		return DiagnosticUploadResult{}, err
	}
	if snap.token != token {
		return DiagnosticUploadResult{}, errors.New("网络凭据已变化，请重试")
	}
	text := d.logText(2000)
	if summary := d.dnsDiagnosticSummary(chosen); summary != "" {
		text = summary + "\n" + text
	}
	text = sanitizeDiagnosticText(text)
	if text == "" {
		return DiagnosticUploadResult{}, errors.New("未读取到诊断日志")
	}
	if strings.TrimSpace(platform) == "" {
		platform = runtime.GOOS
	}
	if strings.TrimSpace(appVersion) == "" {
		appVersion = buildinfo.Version
	}
	resp, err := snap.api.UploadDiagnosticLog(chosen, snap.token, protocol.DiagnosticLogUploadReq{
		Text:       text,
		Reason:     strings.TrimSpace(reason),
		Platform:   strings.TrimSpace(platform),
		AppVersion: strings.TrimSpace(appVersion),
		OSVersion:  strings.TrimSpace(osVersion),
	})
	if err != nil {
		return DiagnosticUploadResult{}, err
	}
	return DiagnosticUploadResult{
		ID:         resp.ID,
		NetworkID:  chosen,
		Server:     snap.server,
		AppVersion: strings.TrimSpace(appVersion),
		ReceivedAt: resp.ReceivedAt,
	}, nil
}
