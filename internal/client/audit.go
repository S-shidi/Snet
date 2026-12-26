package client

import (
	"context"
	"net/url"

	"github.com/S-shidi/snet/shared/protocol"
)

// AuditLog fetches the network audit log through the local daemon.
func (d *Daemon) AuditLog(ctx context.Context, nid string, q url.Values) ([]protocol.AuditEvent, error) {
	snap, err := d.networkAPISnapshotContext(ctx, nid)
	if err != nil {
		return nil, err
	}
	out, err := snap.api.NetworkAudit(nid, snap.token, q)
	return out, wrapNetGone(err)
}

// ExportAudit exports the network audit log as CSV or JSONL.
func (d *Daemon) ExportAudit(ctx context.Context, nid, format string, q url.Values) (string, string, error) {
	snap, err := d.networkAPISnapshotContext(ctx, nid)
	if err != nil {
		return "", "", err
	}
	body, ct, err := snap.api.ExportNetworkAudit(nid, snap.token, format, q)
	return body, ct, wrapNetGone(err)
}
