// SPDX-License-Identifier: BSD-3-Clause
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"
)

type desktopNotificationSettings struct {
	Enabled         bool `json:"enabled"`
	FileTransfer    bool `json:"fileTransfer"`
	ScreenShare     bool `json:"screenShare"`
	NetworkApproval bool `json:"networkApproval"`
	Results         bool `json:"results"`
	OnlyWhenAway    bool `json:"onlyWhenAway"`
	Sound           bool `json:"sound"`
}

type desktopNotificationItem struct {
	ID          string   `json:"id"`
	Kind        string   `json:"kind"`
	State       string   `json:"state"`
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

type desktopNotificationEvent struct {
	Seq  int64                   `json:"seq"`
	Type string                  `json:"type"`
	Item desktopNotificationItem `json:"item"`
}

type desktopNotificationSnapshot struct {
	Seq      int64                       `json:"seq"`
	Active   []desktopNotificationItem   `json:"active"`
	Recent   []desktopNotificationItem   `json:"recent"`
	Settings desktopNotificationSettings `json:"settings"`
}

type desktopNotifier struct {
	app      *application.App
	window   *application.WebviewWindow
	ns       *notifications.NotificationService
	client   *http.Client
	away     atomic.Bool
	mu       sync.Mutex
	shown    map[string]bool
	settings desktopNotificationSettings
}

func newDesktopNotifier(app *application.App, window *application.WebviewWindow, ns *notifications.NotificationService) *desktopNotifier {
	n := &desktopNotifier{
		app: app, window: window, ns: ns,
		client: &http.Client{Timeout: 12 * time.Second},
		shown:  make(map[string]bool),
		settings: desktopNotificationSettings{
			Enabled: true, FileTransfer: true, ScreenShare: true, NetworkApproval: true,
			Results: true, OnlyWhenAway: true, Sound: true,
		},
	}
	n.away.Store(true)
	window.RegisterHook(events.Common.WindowHide, func(*application.WindowEvent) { n.setAway(true) })
	window.RegisterHook(events.Common.WindowMinimise, func(*application.WindowEvent) { n.setAway(true) })
	window.RegisterHook(events.Common.WindowLostFocus, func(*application.WindowEvent) { n.setAway(true) })
	window.RegisterHook(events.Common.WindowShow, func(*application.WindowEvent) { n.setAway(false) })
	window.RegisterHook(events.Common.WindowFocus, func(*application.WindowEvent) { n.setAway(false) })
	return n
}

func (n *desktopNotifier) setAway(away bool) {
	if away {
		n.away.Store(true)
		return
	}
	n.away.Store(false)
	n.clearPendingDelivered()
}

func (n *desktopNotifier) clearPendingDelivered() {
	n.mu.Lock()
	ids := make([]string, 0, len(n.shown))
	for id := range n.shown {
		ids = append(ids, id)
	}
	n.shown = make(map[string]bool)
	n.mu.Unlock()
	for _, id := range ids {
		_ = n.ns.RemoveDeliveredNotification("snet:" + id)
	}
}

func (n *desktopNotifier) ctlJSON(method, path string, body any, out any) error {
	token, err := readCtlToken()
	if err != nil {
		return err
	}
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, "http://"+ctlAddr+path, reader)
	if err != nil {
		return err
	}
	req.Header.Set("X-Ctl-Token", token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := n.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(data))
		if msg == "" {
			msg = resp.Status
		}
		return fmt.Errorf("%s", msg)
	}
	if out != nil && len(data) > 0 {
		return json.Unmarshal(data, out)
	}
	return nil
}

func (n *desktopNotifier) fetchSettings() desktopNotificationSettings {
	var out desktopNotificationSettings
	if err := n.ctlJSON(http.MethodGet, "/ctl/notifications/settings", nil, &out); err != nil {
		return n.settings
	}
	return out
}

func (n *desktopNotifier) registerCategories() {
	categories := []notifications.NotificationCategory{
		{ID: "snet-file-transfer", Actions: []notifications.NotificationAction{{ID: "accept", Title: "接受"}, {ID: "decline", Title: "拒绝", Destructive: true}}},
		{ID: "snet-network-approval", Actions: []notifications.NotificationAction{{ID: "approve", Title: "批准"}, {ID: "deny", Title: "拒绝", Destructive: true}}},
		{ID: "snet-screen-viewer", Actions: []notifications.NotificationAction{{ID: "approve", Title: "同意"}, {ID: "deny", Title: "拒绝", Destructive: true}}},
		{ID: "snet-screen-request", Actions: []notifications.NotificationAction{{ID: "deny", Title: "拒绝", Destructive: true}}},
	}
	for _, cat := range categories {
		if err := n.ns.RegisterNotificationCategory(cat); err != nil {
			log.Printf("desktop notifications: register category %s: %v", cat.ID, err)
		}
	}
}

func (n *desktopNotifier) categoryFor(item desktopNotificationItem) string {
	switch item.Kind {
	case "file-transfer-request":
		return "snet-file-transfer"
	case "network-approval":
		return "snet-network-approval"
	case "screen-share-viewer":
		return "snet-screen-viewer"
	case "screen-share-request":
		return "snet-screen-request"
	}
	return ""
}

func (n *desktopNotifier) allowed(item desktopNotificationItem, force bool) bool {
	s := n.settings
	if !s.Enabled {
		return false
	}
	if item.Kind == "notification-test" {
		return true
	}
	if item.State == "result" || strings.HasSuffix(item.Kind, "-result") {
		if !s.Results {
			return false
		}
	}
	if strings.HasPrefix(item.Kind, "file-transfer") && !s.FileTransfer {
		return false
	}
	if strings.HasPrefix(item.Kind, "screen-share") && !s.ScreenShare {
		return false
	}
	if strings.HasPrefix(item.Kind, "network-approval") && !s.NetworkApproval {
		return false
	}
	if !force && s.OnlyWhenAway && !n.away.Load() {
		return false
	}
	return true
}

func (n *desktopNotifier) showItem(item desktopNotificationItem) {
	n.settings = n.fetchSettings()
	if !n.allowed(item, item.Kind == "notification-test") {
		return
	}
	data := map[string]interface{}{
		"id": item.ID, "nid": item.NID, "kind": item.Kind, "state": item.State,
		"networkName": item.NetworkName, "title": item.Title, "body": item.Body,
		"peerId": item.PeerID, "peerName": item.PeerName,
		"requestId": item.RequestID, "transferId": item.TransferID,
		"outcome": item.Outcome, "reason": item.Reason,
	}
	opts := notifications.NotificationOptions{
		ID:    "snet:" + item.ID,
		Title: item.Title,
		Body:  item.Body,
		Data:  data,
	}
	if !n.settings.Sound {
		opts.Sound = &notifications.NotificationSound{Silent: true}
	}
	cat := n.categoryFor(item)
	var err error
	if cat != "" {
		opts.CategoryID = cat
		err = n.ns.SendNotificationWithActions(opts)
	} else {
		err = n.ns.SendNotification(opts)
	}
	if err != nil {
		log.Printf("desktop notification %s: %v", item.ID, err)
		return
	}
	if item.State == "pending" {
		n.mu.Lock()
		n.shown[item.ID] = true
		n.mu.Unlock()
	}
}

func (n *desktopNotifier) resolveItem(id string) {
	_ = n.ns.RemoveDeliveredNotification("snet:" + id)
	n.mu.Lock()
	delete(n.shown, id)
	n.mu.Unlock()
}

func (n *desktopNotifier) performAction(id, action string) error {
	return n.ctlJSON(http.MethodPost, "/ctl/notifications/action", map[string]string{"id": id, "action": action}, nil)
}

func (n *desktopNotifier) handleResponse(result notifications.NotificationResult) {
	if result.Error != nil {
		log.Printf("desktop notification response: %v", result.Error)
		return
	}
	resp := result.Response
	data := resp.UserInfo
	if data == nil {
		return
	}
	itemID, _ := data["id"].(string)
	if itemID == "" {
		return
	}
	action := strings.TrimSpace(resp.ActionIdentifier)
	if action != "" && action != notifications.DefaultActionIdentifier && action != "default" {
		if err := n.performAction(itemID, action); err == nil {
			_ = n.ns.RemoveDeliveredNotification("snet:" + itemID)
			n.mu.Lock()
			delete(n.shown, itemID)
			n.mu.Unlock()
			return
		} else {
			log.Printf("desktop notification action %s/%s: %v", itemID, action, err)
		}
	}
	_ = n.ns.RemoveDeliveredNotification("snet:" + itemID)
	n.mu.Lock()
	delete(n.shown, itemID)
	n.mu.Unlock()
	showWindow(n.window)
	payload := map[string]interface{}{
		"id": itemID, "nid": data["nid"], "kind": data["kind"], "state": data["state"],
		"networkName": data["networkName"], "title": data["title"], "body": data["body"],
		"peerId": data["peerId"], "peerName": data["peerName"],
		"requestId": data["requestId"], "transferId": data["transferId"],
		"outcome": data["outcome"], "reason": data["reason"],
	}
	n.window.EmitEvent("snet-notification-open", payload)
}

func (n *desktopNotifier) run() {
	if runtime.GOOS == "darwin" {
		go func() {
			time.Sleep(2 * time.Second)
			if _, err := n.ns.RequestNotificationAuthorization(); err != nil {
				log.Printf("desktop notifications: request authorization: %v", err)
			}
		}()
	}
	n.registerCategories()
	seq := int64(0)
	for {
		if seq == 0 {
			var snap desktopNotificationSnapshot
			if err := n.ctlJSON(http.MethodGet, "/ctl/notifications/requests", nil, &snap); err != nil {
				time.Sleep(2 * time.Second)
				continue
			}
			seq = snap.Seq
			n.settings = snap.Settings
		}
		var events []desktopNotificationEvent
		err := n.ctlJSON(http.MethodGet, fmt.Sprintf("/ctl/notifications/events?after=%d&wait=6", seq), nil, &events)
		if err != nil {
			time.Sleep(2 * time.Second)
			seq = 0
			continue
		}
		for _, ev := range events {
			if ev.Seq > seq {
				seq = ev.Seq
			}
			if ev.Type == "resolved" {
				n.resolveItem(ev.Item.ID)
				continue
			}
			if ev.Type == "added" {
				n.showItem(ev.Item)
			}
		}
	}
}
