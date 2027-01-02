package client

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
)

func (d *Daemon) registerSSHCtl(mux *http.ServeMux) {
	mux.HandleFunc("GET /ctl/ssh/config", func(w http.ResponseWriter, r *http.Request) {
		writeCtlJSON(w, 200, d.sshConfigState())
	})

	mux.HandleFunc("POST /ctl/ssh/config", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Enabled     bool `json:"enabled"`
			LocalPort   int  `json:"localPort"`
			GatewayPort int  `json:"gatewayPort"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		state, err := d.SetRemoteSSHConfig(req.Enabled, req.LocalPort, req.GatewayPort)
		if err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		writeCtlJSON(w, 200, state)
	})

	mux.HandleFunc("GET /ctl/ssh/profile", func(w http.ResponseWriter, r *http.Request) {
		nid := strings.TrimSpace(r.URL.Query().Get("nid"))
		nodeID := strings.TrimSpace(r.URL.Query().Get("nodeId"))
		if nid == "" || nodeID == "" {
			writeCtlErr(w, 400, errors.New("nid 和 nodeId 必填"))
			return
		}
		writeCtlJSON(w, 200, d.sshProfileInfo(nid, nodeID))
	})

	mux.HandleFunc("POST /ctl/ssh/profile/clear", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			NID    string `json:"nid"`
			NodeID string `json:"nodeId"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if err := d.clearSSHProfile(req.NID, req.NodeID); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("POST /ctl/ssh/hostkey/clear", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			NID    string `json:"nid"`
			NodeID string `json:"nodeId"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if err := d.clearSSHHostKey(req.NID, req.NodeID); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("POST /ctl/ssh/reconnect", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			SessionID string `json:"sessionId"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if err := d.ReconnectSSHSession(req.SessionID); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("POST /ctl/ssh/hostkey/trust", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			NID         string `json:"nid"`
			NodeID      string `json:"nodeId"`
			Fingerprint string `json:"fingerprint"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if err := d.trustSSHHostKey(req.NID, req.NodeID, req.Fingerprint); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("POST /ctl/ssh/session", func(w http.ResponseWriter, r *http.Request) {
		var req SSHSessionReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		resp, err := d.CreateSSHSession(req)
		if err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		writeCtlJSON(w, 200, resp)
	})

	mux.HandleFunc("GET /ctl/ssh/events", func(w http.ResponseWriter, r *http.Request) {
		sessionID := strings.TrimSpace(r.URL.Query().Get("sessionId"))
		var after int64
		if raw := strings.TrimSpace(r.URL.Query().Get("after")); raw != "" {
			v, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || v < 0 {
				writeCtlErr(w, 400, errors.New("invalid after"))
				return
			}
			after = v
		}
		wait := 6
		if raw := strings.TrimSpace(r.URL.Query().Get("wait")); raw != "" {
			if v, err := strconv.Atoi(raw); err == nil && v > 0 {
				wait = v
			}
		}
		rc := http.NewResponseController(w)
		_ = rc.SetReadDeadline(time.Time{})
		_ = rc.SetWriteDeadline(time.Time{})
		events, err := d.SSHSessionEvents(r.Context(), sessionID, after, wait)
		if err != nil {
			if r.Context().Err() == nil {
				writeCtlErr(w, 400, err)
			}
			return
		}
		writeCtlJSON(w, 200, events)
	})

	mux.HandleFunc("POST /ctl/ssh/input", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			SessionID string `json:"sessionId"`
			Data      string `json:"data"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if err := d.SSHWriteInput(req.SessionID, req.Data); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("POST /ctl/ssh/resize", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			SessionID string `json:"sessionId"`
			Cols      int    `json:"cols"`
			Rows      int    `json:"rows"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if err := d.SSHResize(req.SessionID, req.Cols, req.Rows); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("POST /ctl/ssh/close", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			SessionID string `json:"sessionId"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		d.CloseSSHSession(req.SessionID)
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("GET /ctl/ssh/session", func(w http.ResponseWriter, r *http.Request) {
		info := d.sshSessionInfo(r.URL.Query().Get("sessionId"))
		if info == nil {
			writeCtlErr(w, 404, errors.New("SSH 会话不存在"))
			return
		}
		writeCtlJSON(w, 200, info)
	})

	mux.HandleFunc("POST /ctl/ssh/ai/config", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			BaseURL        string `json:"baseUrl"`
			Model          string `json:"model"`
			APIKey         string `json:"apiKey"`
			ApprovalMode   string `json:"approvalMode"`
			PreserveAPIKey bool   `json:"preserveApiKey"`
			ClearAPIKey    bool   `json:"clearApiKey"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		state, err := d.SetSSHAIConfigUpdate(req.BaseURL, req.Model, req.APIKey, req.ApprovalMode, req.PreserveAPIKey, req.ClearAPIKey)
		if err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		writeCtlJSON(w, 200, state)
	})

	mux.HandleFunc("POST /ctl/ssh/ai/message", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			SessionID string `json:"sessionId"`
			Text      string `json:"text"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if err := d.SendSSHAIMessage(req.SessionID, req.Text); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		w.WriteHeader(http.StatusAccepted)
	})

	mux.HandleFunc("POST /ctl/ssh/ai/decision", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			SessionID string `json:"sessionId"`
			RequestID string `json:"requestId"`
			Decision  string `json:"decision"`
			Command   string `json:"command"`
			Answer    string `json:"answer"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if err := d.ResolveSSHAIDecision(req.SessionID, req.RequestID, req.Decision, req.Command, req.Answer); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("POST /ctl/ssh/ai/clear", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			SessionID string `json:"sessionId"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if err := d.ClearSSHAIConversation(req.SessionID); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("POST /ctl/ssh/ai/rerun", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			SessionID  string `json:"sessionId"`
			Command    string `json:"command"`
			Purpose    string `json:"purpose"`
			TimeoutSec int    `json:"timeoutSec"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if err := d.RerunSSHAICommand(req.SessionID, req.Command, req.Purpose, req.TimeoutSec); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		w.WriteHeader(http.StatusAccepted)
	})

	mux.HandleFunc("POST /ctl/ssh/ai/cancel", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			SessionID string `json:"sessionId"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		d.CancelSSHAI(req.SessionID)
		w.WriteHeader(http.StatusNoContent)
	})
}
