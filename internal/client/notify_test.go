package client

import (
	"testing"
	"time"

	"github.com/S-shidi/snet/shared/protocol"
)

func testTransfer(id, status string) protocol.FileTransfer {
	return protocol.FileTransfer{
		ID:             id,
		SenderNodeID:   "sender-node",
		SenderName:     "Alice",
		ReceiverNodeID: "receiver-node",
		ReceiverName:   "Bob",
		Files:          []protocol.FileTransferFile{{Name: "report.pdf", Size: 1024}},
		TotalBytes:     1024,
		Status:         status,
		CreatedAt:      100,
		ExpiresAt:      9999999999,
	}
}

func TestNotificationFileTransferBaselineAndRequests(t *testing.T) {
	c := newNotificationCenter()
	initial := protocol.FileTransferListResp{Incoming: []protocol.FileTransfer{testTransfer("old", protocol.FileTransferPending)}}
	c.updateFileTransfers("net1", "Home", initial, true)
	snap := c.snapshotLocked()
	if len(snap.Active) != 0 {
		t.Fatalf("baseline should not emit old request, got %d active", len(snap.Active))
	}

	next := protocol.FileTransferListResp{Incoming: []protocol.FileTransfer{
		testTransfer("old", protocol.FileTransferPending),
		testTransfer("new", protocol.FileTransferPending),
	}}
	c.updateFileTransfers("net1", "Home", next, false)
	snap = c.snapshotLocked()
	if len(snap.Active) != 1 || snap.Active[0].ID != "ftreq|net1|new" || snap.Active[0].Kind != "file-transfer-request" {
		t.Fatalf("unexpected active notifications: %+v", snap.Active)
	}
	if snap.Active[0].Title == "" || snap.Active[0].Body == "" {
		t.Fatalf("missing title/body: %+v", snap.Active[0])
	}
	events := c.eventsAfterLocked(0)
	if len(events) == 0 || events[len(events)-1].Type != "added" {
		t.Fatalf("expected added event, got %+v", events)
	}

	// Accepting/removing the request resolves the active notification.
	resolved := protocol.FileTransferListResp{Incoming: []protocol.FileTransfer{testTransfer("new", protocol.FileTransferAccepted)}}
	c.updateFileTransfers("net1", "Home", resolved, false)
	snap = c.snapshotLocked()
	if len(snap.Active) != 0 {
		t.Fatalf("request should resolve after acceptance, got %+v", snap.Active)
	}
	events = c.eventsAfterLocked(0)
	if events[len(events)-1].Type != "resolved" {
		t.Fatalf("expected resolved event, got %+v", events[len(events)-1])
	}
}

func TestNotificationOutgoingResultAndDedup(t *testing.T) {
	c := newNotificationCenter()
	base := protocol.FileTransferListResp{Outgoing: []protocol.FileTransfer{testTransfer("t1", protocol.FileTransferPending)}}
	c.updateFileTransfers("net1", "Home", base, true)
	if len(c.eventsAfterLocked(0)) != 0 {
		t.Fatal("baseline should not emit events")
	}
	accepted := protocol.FileTransferListResp{Outgoing: []protocol.FileTransfer{testTransfer("t1", protocol.FileTransferAccepted)}}
	c.updateFileTransfers("net1", "Home", accepted, false)
	c.updateFileTransfers("net1", "Home", accepted, false)
	added := 0
	for _, ev := range c.eventsAfterLocked(0) {
		if ev.Type == "added" && ev.Item.Kind == "file-transfer-result" {
			added++
			if ev.Item.Outcome != protocol.FileTransferAccepted {
				t.Fatalf("unexpected outcome %q", ev.Item.Outcome)
			}
		}
	}
	if added != 1 {
		t.Fatalf("expected exactly one result notification, got %d", added)
	}
}

func TestNotificationScreenViewerCanRequestAgain(t *testing.T) {
	c := newNotificationCenter()
	state := protocol.ScreenShareStateResp{Share: &protocol.ScreenShareInfo{
		SharerNodeID:   "self",
		PendingViewers: []protocol.ScreenShareViewer{{NodeID: "viewer1", DeviceName: "Phone"}},
	}}
	c.updateScreenShareViewers("net1", "Home", "self", state, true)
	if len(c.snapshotLocked().Active) != 0 {
		t.Fatal("baseline should suppress existing viewer request")
	}
	// Existing viewer remains pending -> reconcile should not alert again.
	c.updateScreenShareViewers("net1", "Home", "self", state, false)
	if len(c.snapshotLocked().Active) != 0 {
		t.Fatal("unchanged viewer request must not alert")
	}
	// Viewer was removed then requests again: this is a new request.
	c.updateScreenShareViewers("net1", "Home", "self", protocol.ScreenShareStateResp{Share: &protocol.ScreenShareInfo{SharerNodeID: "self"}}, false)
	c.updateScreenShareViewers("net1", "Home", "self", state, false)
	active := c.snapshotLocked().Active
	if len(active) != 1 || active[0].Kind != "screen-share-viewer" {
		t.Fatalf("re-request should alert, got %+v", active)
	}
}

func TestNotificationExpiryAndNetworkReconcile(t *testing.T) {
	c := newNotificationCenter()
	c.mu.Lock()
	c.addActiveLocked(NotificationItem{ID: "ftreq|net1|t1", Kind: "file-transfer-request", NID: "net1", ExpiresAt: time.Now().Add(-time.Second).Unix()})
	c.mu.Unlock()
	if got := c.snapshotLocked().Active; len(got) != 0 {
		t.Fatalf("expired request should be resolved, got %+v", got)
	}
	last := c.eventsAfterLocked(0)
	if last[len(last)-1].Type != "resolved" {
		t.Fatalf("expected resolved event for expiry, got %+v", last[len(last)-1])
	}

	c.updateFileTransfers("net2", "Work", protocol.FileTransferListResp{Incoming: []protocol.FileTransfer{testTransfer("t2", protocol.FileTransferPending)}}, true)
	c.mu.Lock()
	c.addActiveLocked(NotificationItem{ID: "ftreq|net2|t2", Kind: "file-transfer-request", NID: "net2", ExpiresAt: 9999999999})
	c.mu.Unlock()
	c.reconcileNetworks(map[string]string{})
	if len(c.snapshotLocked().Active) != 0 {
		t.Fatalf("inactive network requests should resolve")
	}
}

func TestNotificationSettingsDefaultsAndPersist(t *testing.T) {
	d, _ := newTestDaemon(t)
	got := d.GetNotificationSettings()
	if !got.Enabled || !got.FileTransfer || !got.ScreenShare || !got.NetworkApproval || !got.Results || !got.OnlyWhenAway || !got.Sound {
		t.Fatalf("unexpected defaults: %+v", got)
	}
	f := false
	updated, err := d.SetNotificationSettings(NotificationSettingsPatch{Sound: &f, Results: &f})
	if err != nil {
		t.Fatalf("SetNotificationSettings: %v", err)
	}
	if updated.Sound || updated.Results || !updated.Enabled {
		t.Fatalf("patch not applied: %+v", updated)
	}
}
