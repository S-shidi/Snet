package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/S-shidi/snet/shared/protocol"
)

// NotificationPrefs stores optional notification preferences. A nil field
// keeps the product default (enabled).
type NotificationPrefs struct {
	Enabled         *bool `json:"enabled,omitempty"`
	FileTransfer    *bool `json:"fileTransfer,omitempty"`
	ScreenShare     *bool `json:"screenShare,omitempty"`
	NetworkApproval *bool `json:"networkApproval,omitempty"`
	Results         *bool `json:"results,omitempty"`
	OnlyWhenAway    *bool `json:"onlyWhenAway,omitempty"`
	Sound           *bool `json:"sound,omitempty"`
}

type NotificationSettingsPatch struct {
	Enabled         *bool `json:"enabled,omitempty"`
	FileTransfer    *bool `json:"fileTransfer,omitempty"`
	ScreenShare     *bool `json:"screenShare,omitempty"`
	NetworkApproval *bool `json:"networkApproval,omitempty"`
	Results         *bool `json:"results,omitempty"`
	OnlyWhenAway    *bool `json:"onlyWhenAway,omitempty"`
	Sound           *bool `json:"sound,omitempty"`
}

type NotificationSettings struct {
	Enabled         bool `json:"enabled"`
	FileTransfer    bool `json:"fileTransfer"`
	ScreenShare     bool `json:"screenShare"`
	NetworkApproval bool `json:"networkApproval"`
	Results         bool `json:"results"`
	OnlyWhenAway    bool `json:"onlyWhenAway"`
	Sound           bool `json:"sound"`
}

func notificationBool(v *bool, fallback bool) bool {
	if v == nil {
		return fallback
	}
	return *v
}

func (p NotificationPrefs) Effective() NotificationSettings {
	return NotificationSettings{
		Enabled:         notificationBool(p.Enabled, true),
		FileTransfer:    notificationBool(p.FileTransfer, true),
		ScreenShare:     notificationBool(p.ScreenShare, true),
		NetworkApproval: notificationBool(p.NetworkApproval, true),
		Results:         notificationBool(p.Results, true),
		OnlyWhenAway:    notificationBool(p.OnlyWhenAway, true),
		Sound:           notificationBool(p.Sound, true),
	}
}

// NotificationItem is one actionable request or one short-lived result.
type NotificationItem struct {
	ID          string   `json:"id"`
	Kind        string   `json:"kind"`
	State       string   `json:"state"` // pending | result
	NID         string   `json:"nid"`
	NetworkName string   `json:"networkName,omitempty"`
	PeerID      string   `json:"peerId,omitempty"`
	PeerName    string   `json:"peerName,omitempty"`
	RequestID   string   `json:"requestId,omitempty"`
	TransferID  string   `json:"transferId,omitempty"`
	FileCount   int      `json:"fileCount,omitempty"`
	TotalBytes  int64    `json:"totalBytes,omitempty"`
	FileNames   []string `json:"fileNames,omitempty"`
	Outcome     string   `json:"outcome,omitempty"`
	Reason      string   `json:"reason,omitempty"`
	CreatedAt   int64    `json:"createdAt,omitempty"`
	ExpiresAt   int64    `json:"expiresAt,omitempty"`
	Title       string   `json:"title"`
	Body        string   `json:"body"`
	Actions     []string `json:"actions,omitempty"`
}

type NotificationEvent struct {
	Seq  int64            `json:"seq"`
	Type string           `json:"type"` // added | resolved
	Item NotificationItem `json:"item"`
}

type NotificationSnapshot struct {
	Seq      int64                `json:"seq"`
	Active   []NotificationItem   `json:"active"`
	Recent   []NotificationItem   `json:"recent"`
	Settings NotificationSettings `json:"settings"`
}

type notificationActionReq struct {
	ID     string `json:"id"`
	Action string `json:"action"`
}

const (
	notificationEventHistory = 256
	notificationRecentMax    = 40
	notificationResultTTL    = 5 * time.Minute
)

type notificationCenter struct {
	mu       sync.Mutex
	seq      int64
	events   []NotificationEvent
	active   map[string]NotificationItem
	recent   []NotificationItem
	waiters  map[chan struct{}]struct{}
	seen     map[string]string
	baseline map[string]bool
}

func newNotificationCenter() *notificationCenter {
	return &notificationCenter{
		active:   make(map[string]NotificationItem),
		waiters:  make(map[chan struct{}]struct{}),
		seen:     make(map[string]string),
		baseline: make(map[string]bool),
	}
}

func (c *notificationCenter) wakeLocked() {
	for ch := range c.waiters {
		close(ch)
		delete(c.waiters, ch)
	}
}

func (c *notificationCenter) emitLocked(typ string, item NotificationItem) {
	c.seq++
	ev := NotificationEvent{Seq: c.seq, Type: typ, Item: item}
	c.events = append(c.events, ev)
	if len(c.events) > notificationEventHistory {
		c.events = append([]NotificationEvent(nil), c.events[len(c.events)-notificationEventHistory:]...)
	}
	c.wakeLocked()
}

func (c *notificationCenter) addActiveLocked(item NotificationItem) {
	if _, ok := c.active[item.ID]; ok {
		return
	}
	item.State = "pending"
	c.active[item.ID] = item
	c.emitLocked("added", item)
}

func (c *notificationCenter) addResultLocked(item NotificationItem) {
	item.State = "result"
	c.recent = append(c.recent, item)
	cutoff := time.Now().Add(-notificationResultTTL).Unix()
	if len(c.recent) > notificationRecentMax || (len(c.recent) > 0 && c.recent[0].CreatedAt > 0 && c.recent[0].CreatedAt < cutoff) {
		kept := c.recent[:0]
		for _, r := range c.recent {
			if len(kept) < notificationRecentMax && (r.CreatedAt == 0 || r.CreatedAt >= cutoff) {
				kept = append(kept, r)
			}
		}
		c.recent = kept
	}
	c.emitLocked("added", item)
}

func (c *notificationCenter) resolveLocked(id string) {
	item, ok := c.active[id]
	if !ok {
		return
	}
	delete(c.active, id)
	item.State = "resolved"
	c.emitLocked("resolved", item)
}

func (c *notificationCenter) resolvePrefixLocked(prefix string, keep map[string]bool) {
	for id := range c.active {
		if strings.HasPrefix(id, prefix) && !keep[id] {
			c.resolveLocked(id)
		}
	}
}

func (c *notificationCenter) expireDueLocked(now int64) {
	for id, item := range c.active {
		if item.ExpiresAt > 0 && now >= item.ExpiresAt {
			delete(c.active, id)
			item.State = "resolved"
			c.emitLocked("resolved", item)
		}
	}
}

func (c *notificationCenter) expireDue(now int64) {
	c.mu.Lock()
	c.expireDueLocked(now)
	c.mu.Unlock()
}

func (c *notificationCenter) snapshot() NotificationSnapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.snapshotLocked()
}

func (c *notificationCenter) snapshotLocked() NotificationSnapshot {
	c.expireDueLocked(time.Now().Unix())
	active := make([]NotificationItem, 0, len(c.active))
	for _, item := range c.active {
		active = append(active, item)
	}
	sort.Slice(active, func(i, j int) bool {
		if active[i].CreatedAt != active[j].CreatedAt {
			return active[i].CreatedAt > active[j].CreatedAt
		}
		return active[i].ID < active[j].ID
	})
	recent := append([]NotificationItem(nil), c.recent...)
	return NotificationSnapshot{Seq: c.seq, Active: active, Recent: recent}
}

func (c *notificationCenter) eventsAfterLocked(after int64) []NotificationEvent {
	if after <= 0 {
		return append([]NotificationEvent(nil), c.events...)
	}
	out := make([]NotificationEvent, 0)
	for _, ev := range c.events {
		if ev.Seq > after {
			out = append(out, ev)
		}
	}
	return out
}

func (c *notificationCenter) findItem(id string) (NotificationItem, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if item, ok := c.active[id]; ok {
		return item, true
	}
	for i := len(c.recent) - 1; i >= 0; i-- {
		if c.recent[i].ID == id {
			return c.recent[i], true
		}
	}
	return NotificationItem{}, false
}

func notificationTransferLabel(tr protocol.FileTransfer, incoming bool) string {
	if incoming {
		if tr.SenderName != "" {
			return tr.SenderName
		}
		if tr.SenderNodeID != "" {
			return shortNodeID(tr.SenderNodeID)
		}
	} else {
		if tr.ReceiverName != "" {
			return tr.ReceiverName
		}
		if tr.ReceiverNodeID != "" {
			return shortNodeID(tr.ReceiverNodeID)
		}
	}
	return "成员"
}

func shortNodeID(id string) string {
	id = strings.TrimSpace(id)
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

func notificationFileNames(tr protocol.FileTransfer) []string {
	names := make([]string, 0, len(tr.Files))
	for i, f := range tr.Files {
		if i >= 4 {
			break
		}
		names = append(names, f.Name)
	}
	return names
}

func notificationFileSummary(tr protocol.FileTransfer) string {
	names := notificationFileNames(tr)
	if len(names) == 0 {
		return fmt.Sprintf("%d 个文件", len(tr.Files))
	}
	text := strings.Join(names, "、")
	if len(tr.Files) > len(names) {
		text += fmt.Sprintf(" 等 %d 个文件", len(tr.Files))
	}
	if tr.TotalBytes > 0 {
		text += fmt.Sprintf("（%s）", humanBytes(tr.TotalBytes))
	}
	return text
}

func humanBytes(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	units := []string{"KB", "MB", "GB", "TB"}
	v := float64(n)
	i := -1
	for v >= 1024 && i < len(units)-1 {
		v /= 1024
		i++
	}
	if v >= 100 {
		return fmt.Sprintf("%.0f %s", v, units[i])
	}
	return fmt.Sprintf("%.1f %s", v, units[i])
}

func isTransferResultStatus(status string) bool {
	switch status {
	case protocol.FileTransferAccepted, protocol.FileTransferDeclined, protocol.FileTransferCancelled,
		protocol.FileTransferExpired, protocol.FileTransferCompleted, protocol.FileTransferFailed:
		return true
	}
	return false
}

func transferOutcomeLabel(status string, incoming bool) string {
	switch status {
	case protocol.FileTransferAccepted:
		if incoming {
			return "已接受文件传输"
		}
		return "对方已接受文件传输"
	case protocol.FileTransferDeclined:
		return "文件传输被拒绝"
	case protocol.FileTransferCancelled:
		return "文件传输已取消"
	case protocol.FileTransferExpired:
		return "文件传输请求已过期"
	case protocol.FileTransferCompleted:
		if incoming {
			return "文件接收完成"
		}
		return "文件发送完成"
	case protocol.FileTransferFailed:
		if incoming {
			return "文件接收失败"
		}
		return "文件发送失败"
	default:
		return "文件传输状态已更新"
	}
}

func (c *notificationCenter) updateFileTransfers(nid, networkName string, resp protocol.FileTransferListResp, baseline bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	pendingKeep := make(map[string]bool)
	for _, tr := range resp.Incoming {
		statusKey := "ftstatus|" + nid + "|in|" + tr.ID
		prev := c.seen[statusKey]
		c.seen[statusKey] = tr.Status
		if tr.Status == protocol.FileTransferPending {
			itemID := "ftreq|" + nid + "|" + tr.ID
			pendingKeep[itemID] = true
			if !baseline && prev == "" {
				name := notificationTransferLabel(tr, true)
				item := NotificationItem{
					ID: itemID, Kind: "file-transfer-request", NID: nid, NetworkName: networkName,
					PeerID: tr.SenderNodeID, PeerName: name, TransferID: tr.ID, RequestID: tr.ID,
					FileCount: len(tr.Files), TotalBytes: tr.TotalBytes, FileNames: notificationFileNames(tr),
					CreatedAt: tr.CreatedAt, ExpiresAt: tr.ExpiresAt,
					Title: "收到文件传输请求", Body: fmt.Sprintf("%s 想发送 %s", name, notificationFileSummary(tr)),
					Actions: []string{"accept", "decline"},
				}
				c.addActiveLocked(item)
			}
		}
		if !baseline && prev != "" && prev != tr.Status && (tr.Status == protocol.FileTransferCompleted || tr.Status == protocol.FileTransferFailed) {
			label := transferOutcomeLabel(tr.Status, true)
			name := notificationTransferLabel(tr, true)
			body := fmt.Sprintf("%s · %s", name, notificationFileSummary(tr))
			if tr.Error != "" {
				body += " · " + tr.Error
			} else if tr.Reason != "" {
				body += " · " + tr.Reason
			}
			item := NotificationItem{
				ID: "ftres|" + nid + "|in|" + tr.ID + "|" + tr.Status, Kind: "file-transfer-result", NID: nid, NetworkName: networkName,
				PeerID: tr.SenderNodeID, PeerName: name, TransferID: tr.ID, Outcome: tr.Status,
				FileCount: len(tr.Files), TotalBytes: tr.TotalBytes, FileNames: notificationFileNames(tr),
				Reason: strings.TrimSpace(tr.Error + tr.Reason), CreatedAt: time.Now().Unix(),
				Title: label, Body: body,
			}
			c.addResultLocked(item)
		}
	}
	c.resolvePrefixLocked("ftreq|"+nid+"|", pendingKeep)

	for _, tr := range resp.Outgoing {
		statusKey := "ftstatus|" + nid + "|out|" + tr.ID
		prev := c.seen[statusKey]
		c.seen[statusKey] = tr.Status
		if baseline {
			continue
		}
		if prev == tr.Status || !isTransferResultStatus(tr.Status) {
			continue
		}
		if prev == "" && (tr.Status == protocol.FileTransferAccepted || tr.Status == protocol.FileTransferDeclined) {
			// Newly created transfer after baseline that was already accepted/declined:
			// still report, but avoid duplicating completed+accepted paths.
		}
		if tr.Status == protocol.FileTransferTransferring {
			continue
		}
		label := transferOutcomeLabel(tr.Status, false)
		name := notificationTransferLabel(tr, false)
		body := fmt.Sprintf("%s · %s", name, notificationFileSummary(tr))
		if tr.Error != "" {
			body += " · " + tr.Error
		} else if tr.Reason != "" {
			body += " · " + tr.Reason
		}
		item := NotificationItem{
			ID: "ftres|" + nid + "|out|" + tr.ID + "|" + tr.Status, Kind: "file-transfer-result", NID: nid, NetworkName: networkName,
			PeerID: tr.ReceiverNodeID, PeerName: name, TransferID: tr.ID, Outcome: tr.Status,
			FileCount: len(tr.Files), TotalBytes: tr.TotalBytes, FileNames: notificationFileNames(tr),
			Reason: strings.TrimSpace(tr.Error + tr.Reason), CreatedAt: time.Now().Unix(),
			Title: label, Body: body,
		}
		c.addResultLocked(item)
	}
}

func screenReqOutcomeLabel(status string, reason string) string {
	switch status {
	case protocol.ScreenShareRequestApproved:
		return "查看屏幕请求已同意"
	case protocol.ScreenShareRequestDenied:
		return "查看屏幕请求被拒绝"
	case protocol.ScreenShareRequestExpired:
		return "查看屏幕请求已超时"
	case protocol.ScreenShareRequestCancelled:
		return "查看屏幕请求已取消"
	case protocol.ScreenShareRequestFailed:
		if reason != "" {
			return "查看屏幕请求失败：" + reason
		}
		return "查看屏幕请求失败"
	default:
		return "查看屏幕请求状态已更新"
	}
}

func (c *notificationCenter) updateScreenShareRequests(nid, networkName string, resp protocol.ScreenShareRequestsResp, baseline bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	pendingKeep := make(map[string]bool)
	for _, req := range resp.Incoming {
		if req.Status != protocol.ScreenShareRequestPending {
			continue
		}
		itemID := "ssreq|" + nid + "|" + req.ID
		pendingKeep[itemID] = true
		key := "ssr|" + nid + "|" + req.ID
		_, seen := c.seen[key]
		c.seen[key] = req.Status
		if baseline || seen {
			continue
		}
		name := strings.TrimSpace(req.RequesterName)
		if name == "" {
			name = shortNodeID(req.RequesterNodeID)
		}
		item := NotificationItem{
			ID: itemID, Kind: "screen-share-request", NID: nid, NetworkName: networkName,
			PeerID: req.RequesterNodeID, PeerName: name, RequestID: req.ID,
			CreatedAt: req.CreatedAt, ExpiresAt: req.ExpiresAt,
			Title: "查看屏幕请求", Body: fmt.Sprintf("%s 请求查看你的屏幕", name),
			Actions: []string{"deny"},
		}
		c.addActiveLocked(item)
	}
	c.resolvePrefixLocked("ssreq|"+nid+"|", pendingKeep)

	for _, req := range resp.Outgoing {
		key := "ssrout|" + nid + "|" + req.ID
		prev, seen := c.seen[key]
		c.seen[key] = req.Status
		if baseline {
			continue
		}
		if req.Status == protocol.ScreenShareRequestPending {
			continue
		}
		if prev == req.Status {
			continue
		}
		if !seen && (req.Status == protocol.ScreenShareRequestApproved && req.Reason == "already-viewing") {
			continue
		}
		if !seen && req.Status == protocol.ScreenShareRequestPending {
			continue
		}
		label := screenReqOutcomeLabel(req.Status, req.Reason)
		name := strings.TrimSpace(req.TargetName)
		if name == "" {
			name = shortNodeID(req.TargetNodeID)
		}
		item := NotificationItem{
			ID: "ssres|" + nid + "|" + req.ID + "|" + req.Status, Kind: "screen-share-result", NID: nid, NetworkName: networkName,
			PeerID: req.TargetNodeID, PeerName: name, RequestID: req.ID, Outcome: req.Status, Reason: req.Reason,
			CreatedAt: time.Now().Unix(), Title: label, Body: fmt.Sprintf("%s 的屏幕共享请求", name),
		}
		if req.Reason != "" && req.Status != protocol.ScreenShareRequestApproved {
			item.Body += " · " + req.Reason
		}
		c.addResultLocked(item)
	}
}

func (c *notificationCenter) updateScreenShareViewers(nid, networkName, selfNodeID string, state protocol.ScreenShareStateResp, baseline bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	keep := make(map[string]bool)
	if state.Share != nil && state.Share.SharerNodeID == selfNodeID {
		for _, v := range state.Share.PendingViewers {
			viewerID := strings.TrimSpace(v.NodeID)
			if viewerID == "" {
				continue
			}
			itemID := "ssview|" + nid + "|" + viewerID
			keep[itemID] = true
			_, seen := c.seen[itemID]
			c.seen[itemID] = "pending"
			if baseline || seen {
				continue
			}
			name := strings.TrimSpace(v.DeviceName)
			if name == "" {
				name = shortNodeID(viewerID)
			}
			item := NotificationItem{
				ID: itemID, Kind: "screen-share-viewer", NID: nid, NetworkName: networkName,
				PeerID: viewerID, PeerName: name, RequestID: viewerID,
				CreatedAt: time.Now().Unix(),
				Title:     "屏幕观看请求", Body: fmt.Sprintf("%s 请求观看你的屏幕", name),
				Actions: []string{"approve", "deny"},
			}
			c.addActiveLocked(item)
		}
	}
	for key := range c.seen {
		if strings.HasPrefix(key, "ssview|"+nid+"|") && !keep[key] {
			delete(c.seen, key)
		}
	}
	c.resolvePrefixLocked("ssview|"+nid+"|", keep)
}

func (c *notificationCenter) updatePendingJoins(nid, networkName string, pending []protocol.PendingNode, baseline bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	keep := make(map[string]bool)
	for _, p := range pending {
		if strings.TrimSpace(p.ID) == "" {
			continue
		}
		itemID := "join|" + nid + "|" + p.ID
		keep[itemID] = true
		_, seen := c.seen[itemID]
		c.seen[itemID] = "pending"
		if baseline || seen {
			continue
		}
		name := strings.TrimSpace(p.DeviceName)
		if name == "" && p.DeviceID != "" {
			name = "设备 " + shortNodeID(p.DeviceID)
		}
		if name == "" {
			name = "新设备"
		}
		created := time.Now().Unix()
		if t, err := time.Parse(time.RFC3339, strings.TrimSpace(p.CreatedAt)); err == nil {
			created = t.Unix()
		}
		item := NotificationItem{
			ID: itemID, Kind: "network-approval", NID: nid, NetworkName: networkName,
			PeerID: p.DeviceID, PeerName: name, RequestID: p.ID, CreatedAt: created,
			Title: "网络加入请求", Body: fmt.Sprintf("%s 请求加入网络「%s」", name, networkName),
			Actions: []string{"approve", "deny"},
		}
		c.addActiveLocked(item)
	}
	c.resolvePrefixLocked("join|"+nid+"|", keep)
}

func (c *notificationCenter) reconcileNetworks(activeNets map[string]string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for id, item := range c.active {
		if _, ok := activeNets[item.NID]; !ok {
			delete(c.active, id)
			item.State = "resolved"
			c.emitLocked("resolved", item)
		}
	}
	// Drop baselines and seen markers for networks that are no longer active
	// so reactivating a network starts from a fresh baseline instead of either
	// replaying stale requests or silently dropping new ones.
	for key := range c.baseline {
		parts := strings.Split(key, "|")
		if len(parts) < 1 {
			continue
		}
		nid := parts[len(parts)-1]
		if _, ok := activeNets[nid]; !ok {
			delete(c.baseline, key)
		}
	}
	for key := range c.seen {
		parts := strings.Split(key, "|")
		if len(parts) < 2 {
			continue
		}
		// All nid-bearing keys include the nid as the second segment.
		nid := parts[1]
		if _, ok := activeNets[nid]; !ok {
			delete(c.seen, key)
		}
	}
}

func (d *Daemon) notificationCenter() *notificationCenter {
	return d.notify
}

func (d *Daemon) notificationSettings() NotificationSettings {
	d.mu.RLock()
	prefs := d.cfg.Notifications
	d.mu.RUnlock()
	return prefs.Effective()
}

func (d *Daemon) GetNotificationSettings() NotificationSettings {
	return d.notificationSettings()
}

func (d *Daemon) SetNotificationSettings(patch NotificationSettingsPatch) (NotificationSettings, error) {
	d.mu.Lock()
	if patch.Enabled != nil {
		d.cfg.Notifications.Enabled = patch.Enabled
	}
	if patch.FileTransfer != nil {
		d.cfg.Notifications.FileTransfer = patch.FileTransfer
	}
	if patch.ScreenShare != nil {
		d.cfg.Notifications.ScreenShare = patch.ScreenShare
	}
	if patch.NetworkApproval != nil {
		d.cfg.Notifications.NetworkApproval = patch.NetworkApproval
	}
	if patch.Results != nil {
		d.cfg.Notifications.Results = patch.Results
	}
	if patch.OnlyWhenAway != nil {
		d.cfg.Notifications.OnlyWhenAway = patch.OnlyWhenAway
	}
	if patch.Sound != nil {
		d.cfg.Notifications.Sound = patch.Sound
	}
	settings := d.cfg.Notifications.Effective()
	err := d.save()
	d.mu.Unlock()
	return settings, err
}

func (d *Daemon) NotificationSnapshot() NotificationSnapshot {
	snap := d.notify.snapshot()
	snap.Settings = d.notificationSettings()
	return snap
}

func (d *Daemon) NotificationEventsContext(ctx context.Context, after int64, wait int) ([]NotificationEvent, error) {
	if wait <= 0 || wait > 8 {
		wait = 6
	}
	deadline := time.NewTimer(time.Duration(wait) * time.Second)
	defer deadline.Stop()
	for {
		d.notify.mu.Lock()
		events := d.notify.eventsAfterLocked(after)
		if len(events) > 0 {
			d.notify.mu.Unlock()
			return events, nil
		}
		ch := make(chan struct{})
		d.notify.waiters[ch] = struct{}{}
		d.notify.mu.Unlock()
		select {
		case <-ctx.Done():
			d.notify.mu.Lock()
			delete(d.notify.waiters, ch)
			d.notify.mu.Unlock()
			return nil, ctx.Err()
		case <-deadline.C:
			d.notify.mu.Lock()
			delete(d.notify.waiters, ch)
			d.notify.mu.Unlock()
			return []NotificationEvent{}, nil
		case <-ch:
		}
	}
}

func (d *Daemon) NotificationAction(id, action string) error {
	id = strings.TrimSpace(id)
	action = strings.ToLower(strings.TrimSpace(action))
	if id == "" || action == "" {
		return errors.New("缺少通知动作参数")
	}
	item, ok := d.notify.findItem(id)
	if !ok {
		return errors.New("请求已处理或已过期")
	}
	if item.State != "pending" {
		return errors.New("请求已处理或已过期")
	}
	switch item.Kind {
	case "file-transfer-request":
		var err error
		switch action {
		case "accept":
			if _, err = d.AcceptFileTransfer(item.NID, item.TransferID); err != nil {
				return err
			}
		case "decline":
			err = d.DeclineFileTransfer(item.NID, item.TransferID)
		default:
			return fmt.Errorf("不支持的操作 %q", action)
		}
		if err != nil {
			return err
		}
		d.notify.mu.Lock()
		d.notify.resolveLocked(id)
		d.notify.mu.Unlock()
		return nil
	case "network-approval":
		var err error
		switch action {
		case "approve":
			err = d.ApprovePending(item.NID, item.RequestID)
		case "deny":
			err = d.DenyPending(item.NID, item.RequestID)
		default:
			return fmt.Errorf("不支持的操作 %q", action)
		}
		if err != nil {
			return err
		}
		d.notify.mu.Lock()
		d.notify.resolveLocked(id)
		d.notify.mu.Unlock()
		return nil
	case "screen-share-viewer":
		var err error
		switch action {
		case "approve":
			err = d.ApproveScreenShareViewer(item.NID, item.PeerID)
		case "deny":
			err = d.DenyScreenShareViewer(item.NID, item.PeerID)
		default:
			return fmt.Errorf("不支持的操作 %q", action)
		}
		if err != nil {
			return err
		}
		d.notify.mu.Lock()
		d.notify.resolveLocked(id)
		d.notify.mu.Unlock()
		return nil
	case "screen-share-request":
		switch action {
		case "deny":
			if err := d.DenyScreenShareRequest(item.NID, item.RequestID); err != nil {
				return err
			}
			d.notify.mu.Lock()
			d.notify.resolveLocked(id)
			d.notify.mu.Unlock()
			return nil
		case "approve":
			return errors.New("同意查看屏幕需要在客户端内确认并授权屏幕录制")
		default:
			return fmt.Errorf("不支持的操作 %q", action)
		}
	default:
		return errors.New("该通知不支持快捷操作")
	}
}

func (d *Daemon) emitNetworkJoinResult(nid, networkName, pendingID, outcome, reason string) {
	name := strings.TrimSpace(networkName)
	if name == "" {
		name = nid
	}
	title := "加入网络已批准"
	body := fmt.Sprintf("已加入网络「%s」", name)
	if outcome == "denied" {
		title = "加入网络被拒绝"
		body = fmt.Sprintf("加入网络「%s」的请求被拒绝", name)
	} else if outcome == "expired" {
		title = "加入网络请求已过期"
		body = fmt.Sprintf("加入网络「%s」的请求已过期", name)
	}
	if strings.TrimSpace(reason) != "" && outcome != "approved" {
		body += " · " + strings.TrimSpace(reason)
	}
	item := NotificationItem{
		ID: "joinres|" + nid + "|" + pendingID + "|" + outcome, Kind: "network-approval-result",
		NID: nid, NetworkName: name, RequestID: pendingID, Outcome: outcome, Reason: reason,
		CreatedAt: time.Now().Unix(), Title: title, Body: body,
	}
	d.notify.mu.Lock()
	d.notify.addResultLocked(item)
	d.notify.mu.Unlock()
}

func (d *Daemon) notificationLoop() {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	// Wait a moment for startup network sync before the first baseline poll.
	select {
	case <-d.ctx.Done():
		return
	case <-time.After(1500 * time.Millisecond):
	}
	for {
		d.pollNotifications()
		select {
		case <-d.ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (d *Daemon) pollNotifications() {
	d.notify.expireDue(time.Now().Unix())
	d.mu.RLock()
	type netEntry struct {
		nid    string
		name   string
		nodeID string
		owner  bool
		active bool
		server string
	}
	nets := make([]netEntry, 0, len(d.cfg.Networks))
	activeNames := make(map[string]string)
	for nid, nc := range d.cfg.Networks {
		if nc == nil {
			continue
		}
		name := strings.TrimSpace(nc.Name)
		if name == "" {
			name = nid
		}
		if !nc.Active {
			continue
		}
		activeNames[nid] = name
		nets = append(nets, netEntry{nid: nid, name: name, nodeID: nc.NodeID, owner: nc.Owner, active: true, server: nc.SnetServURL})
	}
	d.mu.RUnlock()
	d.notify.reconcileNetworks(activeNames)

	var wg sync.WaitGroup
	for _, entry := range nets {
		wg.Add(1)
		go func(entry netEntry) {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(d.ctx, 5*time.Second)
			defer cancel()
			snap, err := d.networkAPISnapshotContext(ctx, entry.nid)
			if err != nil {
				return
			}
			if list, err := snap.api.ListFileTransfers(entry.nid, snap.token); err == nil {
				key := "ft|" + entry.nid
				d.notify.mu.Lock()
				baseline := !d.notify.baseline[key]
				d.notify.baseline[key] = true
				d.notify.mu.Unlock()
				d.notify.updateFileTransfers(entry.nid, entry.name, list, baseline)
			}
			if reqs, err := snap.api.ScreenShareRequests(entry.nid, snap.token); err == nil {
				key := "ssr|" + entry.nid
				d.notify.mu.Lock()
				baseline := !d.notify.baseline[key]
				d.notify.baseline[key] = true
				d.notify.mu.Unlock()
				d.notify.updateScreenShareRequests(entry.nid, entry.name, reqs, baseline)
			}
			if state, err := snap.api.ScreenShareState(entry.nid, snap.token); err == nil {
				key := "ssv|" + entry.nid
				d.notify.mu.Lock()
				baseline := !d.notify.baseline[key]
				d.notify.baseline[key] = true
				d.notify.mu.Unlock()
				d.notify.updateScreenShareViewers(entry.nid, entry.name, snap.nodeID, state, baseline)
			}
			if entry.owner {
				if info, err := snap.api.NetworkInfo(entry.nid, snap.token); err == nil {
					key := "join|" + entry.nid
					d.notify.mu.Lock()
					baseline := !d.notify.baseline[key]
					d.notify.baseline[key] = true
					d.notify.mu.Unlock()
					name := entry.name
					if strings.TrimSpace(info.Name) != "" {
						name = info.Name
					}
					d.notify.updatePendingJoins(entry.nid, name, info.Pending, baseline)
				}
			}
		}(entry)
	}
	wg.Wait()
}

// notificationCtlHandlers are registered by ctl.go.
func (d *Daemon) registerNotificationCtl(mux *http.ServeMux) {
	mux.HandleFunc("GET /ctl/notifications/requests", func(w http.ResponseWriter, r *http.Request) {
		writeCtlJSON(w, http.StatusOK, d.NotificationSnapshot())
	})
	mux.HandleFunc("GET /ctl/notifications/events", func(w http.ResponseWriter, r *http.Request) {
		var after int64
		if raw := strings.TrimSpace(r.URL.Query().Get("after")); raw != "" {
			_, _ = fmt.Sscan(raw, &after)
		}
		wait := 6
		if raw := strings.TrimSpace(r.URL.Query().Get("wait")); raw != "" {
			_, _ = fmt.Sscan(raw, &wait)
		}
		events, err := d.NotificationEventsContext(r.Context(), after, wait)
		if err != nil {
			if r.Context().Err() != nil {
				return
			}
			writeCtlErr(w, http.StatusInternalServerError, err)
			return
		}
		writeCtlJSON(w, http.StatusOK, events)
	})
	mux.HandleFunc("POST /ctl/notifications/action", func(w http.ResponseWriter, r *http.Request) {
		var req notificationActionReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, http.StatusBadRequest, err)
			return
		}
		if err := d.NotificationAction(req.ID, req.Action); err != nil {
			writeCtlErr(w, http.StatusConflict, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /ctl/notifications/settings", func(w http.ResponseWriter, r *http.Request) {
		writeCtlJSON(w, http.StatusOK, d.GetNotificationSettings())
	})
	mux.HandleFunc("POST /ctl/notifications/test", func(w http.ResponseWriter, r *http.Request) {
		d.notify.mu.Lock()
		d.notify.addResultLocked(NotificationItem{
			ID: fmt.Sprintf("test|%d", time.Now().UnixNano()), Kind: "notification-test",
			CreatedAt: time.Now().Unix(), Title: "Snet 通知测试", Body: "通知功能正常，新的请求和结果会在这里提醒。",
		})
		d.notify.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /ctl/notifications/settings", func(w http.ResponseWriter, r *http.Request) {
		var patch NotificationSettingsPatch
		if err := json.NewDecoder(r.Body).Decode(&patch); err != nil {
			writeCtlErr(w, http.StatusBadRequest, err)
			return
		}
		settings, err := d.SetNotificationSettings(patch)
		if err != nil {
			writeCtlErr(w, http.StatusInternalServerError, err)
			return
		}
		writeCtlJSON(w, http.StatusOK, settings)
	})
}

// keep imports used in builds where some helpers are conditionally referenced.
var _ = sort.Strings
