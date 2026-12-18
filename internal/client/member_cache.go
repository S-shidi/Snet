package client

import (
	"time"

	"github.com/S-shidi/snet/shared/protocol"
)

// peerSnapshot is the last successful member/peer response for one network.
// It lets the local control API answer immediately (or during a coordination
// outage) while the poll loop keeps refreshing in the background.
type peerSnapshot struct {
	token string
	at    time.Time
	resp  protocol.PeersResp
}

type infoSnapshot struct {
	token string
	at    time.Time
	resp  protocol.NetworkInfoResp
}

func (d *Daemon) cachePeerSnapshot(nid, token string, resp protocol.PeersResp) {
	if nid == "" || token == "" {
		return
	}
	d.mu.Lock()
	if d.peerSnapshots == nil {
		d.peerSnapshots = make(map[string]peerSnapshot)
	}
	d.peerSnapshots[nid] = peerSnapshot{token: token, at: time.Now(), resp: resp}
	d.mu.Unlock()
}

func (d *Daemon) cachedPeerSnapshot(nid string) (protocol.PeersResp, time.Time, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	snap, ok := d.peerSnapshots[nid]
	if !ok {
		return protocol.PeersResp{}, time.Time{}, false
	}
	if nc := d.cfg.Networks[nid]; nc == nil || nc.Token != snap.token {
		delete(d.peerSnapshots, nid)
		return protocol.PeersResp{}, time.Time{}, false
	}
	return snap.resp, snap.at, true
}

func (d *Daemon) cacheInfoSnapshot(nid, token string, resp protocol.NetworkInfoResp) {
	if nid == "" || token == "" {
		return
	}
	d.mu.Lock()
	if d.infoSnapshots == nil {
		d.infoSnapshots = make(map[string]infoSnapshot)
	}
	d.infoSnapshots[nid] = infoSnapshot{token: token, at: time.Now(), resp: resp}
	d.mu.Unlock()
}

func (d *Daemon) cachedInfoSnapshot(nid string) (protocol.NetworkInfoResp, time.Time, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	snap, ok := d.infoSnapshots[nid]
	if !ok {
		return protocol.NetworkInfoResp{}, time.Time{}, false
	}
	if nc := d.cfg.Networks[nid]; nc == nil || nc.Token != snap.token {
		delete(d.infoSnapshots, nid)
		return protocol.NetworkInfoResp{}, time.Time{}, false
	}
	return snap.resp, snap.at, true
}
