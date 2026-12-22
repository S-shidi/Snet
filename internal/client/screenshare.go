package client

import (
	"context"
	"fmt"
	"strings"

	"github.com/S-shidi/snet/shared/protocol"
)

func (d *Daemon) ScreenShareState(nid string) (protocol.ScreenShareStateResp, error) {
	snap, err := d.networkAPISnapshotContext(nil, nid)
	if err != nil {
		return protocol.ScreenShareStateResp{}, err
	}
	return snap.api.ScreenShareState(nid, snap.token)
}

func (d *Daemon) StartScreenShare(nid string, requireApproval bool) (protocol.ScreenShareStartResp, error) {
	snap, err := d.networkAPISnapshotContext(nil, nid)
	if err != nil {
		return protocol.ScreenShareStartResp{}, err
	}
	return snap.api.StartScreenShare(nid, snap.token, requireApproval)
}

func (d *Daemon) StopScreenShare(nid string) error {
	snap, err := d.networkAPISnapshotContext(nil, nid)
	if err != nil {
		return err
	}
	return snap.api.StopScreenShare(nid, snap.token)
}

func (d *Daemon) HeartbeatScreenShare(nid string) error {
	snap, err := d.networkAPISnapshotContext(nil, nid)
	if err != nil {
		return err
	}
	return snap.api.HeartbeatScreenShare(nid, snap.token)
}

func (d *Daemon) ScreenShareICE(nid string) (protocol.ScreenShareICEResp, error) {
	snap, err := d.networkAPISnapshotContext(nil, nid)
	if err != nil {
		return protocol.ScreenShareICEResp{}, err
	}
	return snap.api.ScreenShareICE(nid, snap.token)
}

func (d *Daemon) JoinScreenShare(nid string) (protocol.ScreenShareJoinResp, error) {
	snap, err := d.networkAPISnapshotContext(nil, nid)
	if err != nil {
		return protocol.ScreenShareJoinResp{}, err
	}
	return snap.api.JoinScreenShare(nid, snap.token)
}

func (d *Daemon) ScreenShareRequests(nid string) (protocol.ScreenShareRequestsResp, error) {
	snap, err := d.networkAPISnapshotContext(nil, nid)
	if err != nil {
		return protocol.ScreenShareRequestsResp{}, err
	}
	return snap.api.ScreenShareRequests(nid, snap.token)
}

func (d *Daemon) CreateScreenShareRequest(nid, targetNodeID string) (protocol.ScreenShareRequest, error) {
	snap, err := d.networkAPISnapshotContext(nil, nid)
	if err != nil {
		return protocol.ScreenShareRequest{}, err
	}
	return snap.api.CreateScreenShareRequest(nid, snap.token, strings.TrimSpace(targetNodeID))
}

func (d *Daemon) ApproveScreenShareRequest(nid, requestID string) (protocol.ScreenShareStartResp, error) {
	snap, err := d.networkAPISnapshotContext(nil, nid)
	if err != nil {
		return protocol.ScreenShareStartResp{}, err
	}
	return snap.api.ApproveScreenShareRequest(nid, snap.token, strings.TrimSpace(requestID))
}

func (d *Daemon) DenyScreenShareRequest(nid, requestID string) error {
	snap, err := d.networkAPISnapshotContext(nil, nid)
	if err != nil {
		return err
	}
	return snap.api.DenyScreenShareRequest(nid, snap.token, strings.TrimSpace(requestID))
}

func (d *Daemon) CancelScreenShareRequest(nid, requestID string) error {
	snap, err := d.networkAPISnapshotContext(nil, nid)
	if err != nil {
		return err
	}
	return snap.api.CancelScreenShareRequest(nid, snap.token, strings.TrimSpace(requestID))
}

func (d *Daemon) ApproveScreenShareViewer(nid, viewerNodeID string) error {
	snap, err := d.networkAPISnapshotContext(nil, nid)
	if err != nil {
		return err
	}
	return snap.api.ApproveScreenShareViewer(nid, snap.token, viewerNodeID)
}

func (d *Daemon) DenyScreenShareViewer(nid, viewerNodeID string) error {
	snap, err := d.networkAPISnapshotContext(nil, nid)
	if err != nil {
		return err
	}
	return snap.api.DenyScreenShareViewer(nid, snap.token, viewerNodeID)
}

func (d *Daemon) LeaveScreenShare(nid, targetNodeID string) error {
	snap, err := d.networkAPISnapshotContext(nil, nid)
	if err != nil {
		return err
	}
	targetNodeID = strings.TrimSpace(targetNodeID)
	if targetNodeID == "" {
		targetNodeID = snap.nodeID
	}
	if targetNodeID == "" {
		return fmt.Errorf("网络 %s 缺少节点 ID，无法离开屏幕共享", nid)
	}
	return snap.api.LeaveScreenShare(nid, snap.token, targetNodeID)
}

func (d *Daemon) ScreenShareSignal(nid string, req protocol.ScreenShareSignalReq) error {
	snap, err := d.networkAPISnapshotContext(nil, nid)
	if err != nil {
		return err
	}
	return snap.api.ScreenShareSignal(nid, snap.token, req)
}

func (d *Daemon) ScreenShareEvents(nid string, after int64, wait int) ([]protocol.ScreenShareEvent, error) {
	return d.ScreenShareEventsContext(context.Background(), nid, after, wait)
}

func (d *Daemon) ScreenShareEventsContext(ctx context.Context, nid string, after int64, wait int) ([]protocol.ScreenShareEvent, error) {
	if wait <= 0 || wait > 8 {
		wait = 6
	}
	snap, err := d.networkAPISnapshotContext(ctx, nid)
	if err != nil {
		return nil, err
	}
	return snap.api.ScreenShareEvents(nid, snap.token, after, wait)
}

func (d *Daemon) SetScreenShareEnabled(nid string, enabled bool) error {
	snap, err := d.networkAPISnapshotContext(nil, nid)
	if err != nil {
		return err
	}
	return snap.api.SetScreenShareDisabled(nid, snap.token, !enabled)
}
