package client

import (
	"context"

	"github.com/S-shidi/snet/shared/protocol"
)

func (d *Daemon) ACLState(ctx context.Context, nid string) (protocol.ACLState, error) {
	snap, err := d.networkAPISnapshotContext(ctx, nid)
	if err != nil {
		return protocol.ACLState{}, err
	}
	state, err := snap.api.ACLState(nid, snap.token)
	return state, wrapNetGone(err)
}

func (d *Daemon) SetACLMode(ctx context.Context, nid, mode string) error {
	snap, err := d.networkAPISnapshotContext(ctx, nid)
	if err != nil {
		return err
	}
	return wrapNetGone(snap.api.SetACLMode(nid, snap.token, mode))
}

func (d *Daemon) CreateACLGroup(ctx context.Context, nid string, req protocol.CreateACLGroupReq) (protocol.ACLGroup, error) {
	snap, err := d.networkAPISnapshotContext(ctx, nid)
	if err != nil {
		return protocol.ACLGroup{}, err
	}
	g, err := snap.api.CreateACLGroup(nid, snap.token, req)
	return g, wrapNetGone(err)
}

func (d *Daemon) UpdateACLGroup(ctx context.Context, nid, gid string, req protocol.UpdateACLGroupReq) (protocol.ACLGroup, error) {
	snap, err := d.networkAPISnapshotContext(ctx, nid)
	if err != nil {
		return protocol.ACLGroup{}, err
	}
	g, err := snap.api.UpdateACLGroup(nid, snap.token, gid, req)
	return g, wrapNetGone(err)
}

func (d *Daemon) SetACLGroupMembers(ctx context.Context, nid, gid string, nodeIDs []string) error {
	snap, err := d.networkAPISnapshotContext(ctx, nid)
	if err != nil {
		return err
	}
	return wrapNetGone(snap.api.SetACLGroupMembers(nid, snap.token, gid, nodeIDs))
}

func (d *Daemon) DeleteACLGroup(ctx context.Context, nid, gid string) error {
	snap, err := d.networkAPISnapshotContext(ctx, nid)
	if err != nil {
		return err
	}
	return wrapNetGone(snap.api.DeleteACLGroup(nid, snap.token, gid))
}

func (d *Daemon) SetNodeGroups(ctx context.Context, nid, nodeID string, groups []string) error {
	snap, err := d.networkAPISnapshotContext(ctx, nid)
	if err != nil {
		return err
	}
	return wrapNetGone(snap.api.SetNodeGroups(nid, snap.token, nodeID, groups))
}

func (d *Daemon) CreateACLPolicy(ctx context.Context, nid string, req protocol.CreateACLPolicyReq) (protocol.ACLPolicy, error) {
	snap, err := d.networkAPISnapshotContext(ctx, nid)
	if err != nil {
		return protocol.ACLPolicy{}, err
	}
	p, err := snap.api.CreateACLPolicy(nid, snap.token, req)
	return p, wrapNetGone(err)
}

func (d *Daemon) DeleteACLPolicy(ctx context.Context, nid, pid string) error {
	snap, err := d.networkAPISnapshotContext(ctx, nid)
	if err != nil {
		return err
	}
	return wrapNetGone(snap.api.DeleteACLPolicy(nid, snap.token, pid))
}

func (d *Daemon) UpdateACLPolicy(ctx context.Context, nid, pid string, req protocol.UpdateACLPolicyReq) (protocol.ACLPolicy, error) {
	snap, err := d.networkAPISnapshotContext(ctx, nid)
	if err != nil {
		return protocol.ACLPolicy{}, err
	}
	p, err := snap.api.UpdateACLPolicy(nid, snap.token, pid, req)
	return p, wrapNetGone(err)
}
