package client

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/S-shidi/snet/shared/protocol"
)

type fakeFileTransferV2Server struct {
	mu         sync.Mutex
	transfers  map[string]*protocol.FileTransfer
	order      []string
	tamperHash bool
}

func (f *fakeFileTransferV2Server) view(tr *protocol.FileTransfer) protocol.FileTransfer {
	out := *tr
	out.Files = append([]protocol.FileTransferFile(nil), tr.Files...)
	if out.Status != protocol.FileTransferAccepted && out.Status != protocol.FileTransferTransferring {
		out.Port = 0
		out.Token = ""
	}
	return out
}

func (f *fakeFileTransferV2Server) handler(nodeForToken map[string]string) http.Handler {
	mux := http.NewServeMux()
	nid := "nid"
	base := "/api/v1/networks/" + nid + "/file-transfers"
	writeJSON := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	callerOf := func(r *http.Request) string {
		auth := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		return nodeForToken[auth]
	}
	mux.HandleFunc("POST "+base, func(w http.ResponseWriter, r *http.Request) {
		var req protocol.FileTransferOfferReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var total int64
		for i := range req.Files {
			if f.tamperHash && req.Files[i].SHA256 != "" {
				req.Files[i].SHA256 = strings.Repeat("0", 64)
			}
			total += req.Files[i].Size
		}
		f.mu.Lock()
		id := fmt.Sprintf("ft_v2_%d", len(f.order)+1)
		version := req.ProtocolVersion
		if version == 0 {
			version = protocol.FileTransferProtocolLegacy
		}
		now := time.Now()
		tr := &protocol.FileTransfer{
			ID:              id,
			NetworkID:       nid,
			SessionID:       req.SessionID,
			ProtocolVersion: version,
			SenderNodeID:    "send",
			ReceiverNodeID:  req.TargetNodeID,
			Files:           append([]protocol.FileTransferFile(nil), req.Files...),
			TotalBytes:      total,
			Status:          protocol.FileTransferPending,
			CreatedAt:       now.Unix() + int64(len(f.order)),
			UpdatedAt:       now.Unix(),
			ExpiresAt:       now.Add(2 * time.Minute).Unix(),
		}
		f.transfers[id] = tr
		f.order = append(f.order, id)
		view := f.view(tr)
		f.mu.Unlock()
		writeJSON(w, view)
	})
	mux.HandleFunc("GET "+base, func(w http.ResponseWriter, r *http.Request) {
		caller := callerOf(r)
		f.mu.Lock()
		resp := protocol.FileTransferListResp{Incoming: []protocol.FileTransfer{}, Outgoing: []protocol.FileTransfer{}}
		for _, id := range f.order {
			tr := f.transfers[id]
			if tr.ReceiverNodeID == caller {
				resp.Incoming = append(resp.Incoming, f.view(tr))
			}
			if tr.SenderNodeID == caller {
				resp.Outgoing = append(resp.Outgoing, f.view(tr))
			}
		}
		f.mu.Unlock()
		writeJSON(w, resp)
	})
	mux.HandleFunc("GET "+base+"/{id}", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		tr := f.transfers[r.PathValue("id")]
		if tr == nil {
			f.mu.Unlock()
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		view := f.view(tr)
		f.mu.Unlock()
		writeJSON(w, protocol.FileTransferStateResp{Transfer: &view})
	})
	mux.HandleFunc("POST "+base+"/{id}/accept", func(w http.ResponseWriter, r *http.Request) {
		var req protocol.FileTransferAcceptReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		tr := f.transfers[r.PathValue("id")]
		if tr == nil || tr.Status != protocol.FileTransferPending {
			f.mu.Unlock()
			http.Error(w, "not pending", http.StatusConflict)
			return
		}
		tr.Status = protocol.FileTransferAccepted
		tr.Port = req.Port
		tr.Token = req.Token
		view := f.view(tr)
		f.mu.Unlock()
		writeJSON(w, view)
	})
	mux.HandleFunc("POST "+base+"/{id}/status", func(w http.ResponseWriter, r *http.Request) {
		var req protocol.FileTransferUpdateReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		tr := f.transfers[r.PathValue("id")]
		if tr == nil {
			f.mu.Unlock()
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		if !fileTransferTestTerminal(tr.Status) || tr.Status == req.Status {
			tr.Status = req.Status
			tr.Reason = req.Reason
			tr.UpdatedAt = time.Now().Unix()
		}
		view := f.view(tr)
		f.mu.Unlock()
		writeJSON(w, view)
	})
	mux.HandleFunc("POST "+base+"/{id}/cancel", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		if tr := f.transfers[r.PathValue("id")]; tr != nil && !fileTransferTestTerminal(tr.Status) {
			tr.Status = protocol.FileTransferCancelled
		}
		f.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST "+base+"/{id}/retry", func(w http.ResponseWriter, r *http.Request) {
		if callerOf(r) != "send" {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		f.mu.Lock()
		tr := f.transfers[r.PathValue("id")]
		if tr == nil {
			f.mu.Unlock()
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		if tr.Status != protocol.FileTransferFailed {
			f.mu.Unlock()
			http.Error(w, "not failed", http.StatusConflict)
			return
		}
		tr.Status = protocol.FileTransferPending
		tr.Reason = ""
		tr.Port = 0
		tr.Token = ""
		tr.UpdatedAt = time.Now().Unix()
		tr.ExpiresAt = time.Now().Add(2 * time.Minute).Unix()
		view := f.view(tr)
		f.mu.Unlock()
		writeJSON(w, view)
	})
	mux.HandleFunc("GET /api/v1/networks/"+nid+"/peers", func(w http.ResponseWriter, r *http.Request) {
		caller := callerOf(r)
		writeJSON(w, protocol.PeersResp{
			Self:  &protocol.Node{ID: caller, IP: "127.0.0.1"},
			Peers: []protocol.Node{{ID: "recv", IP: "127.0.0.1"}, {ID: "send", IP: "127.0.0.1"}},
		})
	})
	return mux
}

func fileTransferTestTerminal(status string) bool {
	switch status {
	case protocol.FileTransferCompleted, protocol.FileTransferFailed, protocol.FileTransferDeclined, protocol.FileTransferCancelled, protocol.FileTransferExpired:
		return true
	}
	return false
}

func withFileTransferV2RetryTuning(t *testing.T, delays []time.Duration, window time.Duration, maxAttempts int) {
	t.Helper()
	oldDelays := fileTransferRetryDelays
	oldWindow := fileTransferRetryWindow
	oldMax := fileTransferRetryMaxAttempts
	fileTransferRetryDelays = delays
	fileTransferRetryWindow = window
	fileTransferRetryMaxAttempts = maxAttempts
	t.Cleanup(func() {
		fileTransferRetryDelays = oldDelays
		fileTransferRetryWindow = oldWindow
		fileTransferRetryMaxAttempts = oldMax
	})
}

func waitFileTransferServerStatus(t *testing.T, fake *fakeFileTransferV2Server, id, want string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		fake.mu.Lock()
		got := ""
		if tr := fake.transfers[id]; tr != nil {
			got = tr.Status
		}
		fake.mu.Unlock()
		if got == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("transfer %s status = %q, want %q", id, got, want)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

type dropAfterConn struct {
	net.Conn
	mu        sync.Mutex
	remaining int64
	tripped   bool
}

func (c *dropAfterConn) Read(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.tripped {
		return 0, io.ErrUnexpectedEOF
	}
	if c.remaining <= 0 {
		c.tripped = true
		return 0, io.ErrUnexpectedEOF
	}
	if int64(len(p)) > c.remaining {
		p = p[:c.remaining]
	}
	n, err := c.Conn.Read(p)
	c.remaining -= int64(n)
	return n, err
}

type dropNthAcceptListener struct {
	net.Listener
	mu       sync.Mutex
	accepts  int
	dropOn   int
	limit    int64
	inserted bool
}

func (l *dropNthAcceptListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	l.mu.Lock()
	l.accepts++
	wrap := !l.inserted && l.accepts == l.dropOn
	if wrap {
		l.inserted = true
	}
	l.mu.Unlock()
	if wrap {
		return &dropAfterConn{Conn: c, remaining: l.limit}, nil
	}
	return c, nil
}

func TestFileTransferV2AutoResumeAfterDisconnect(t *testing.T) {
	withFileTransferV2RetryTuning(t, []time.Duration{20 * time.Millisecond}, 3*time.Second, 32)
	oldListen := fileTransferListen
	t.Cleanup(func() { fileTransferListen = oldListen })
	var wrapped *dropNthAcceptListener
	fileTransferListen = func(network, address string) (net.Listener, error) {
		ln, err := oldListen(network, address)
		if err != nil {
			return nil, err
		}
		wrapped = &dropNthAcceptListener{Listener: ln, dropOn: 2, limit: 32 << 10}
		return wrapped, nil
	}

	fake := &fakeFileTransferV2Server{transfers: make(map[string]*protocol.FileTransfer)}
	srv := httptest.NewServer(fake.handler(map[string]string{"stok": "send", "rtok": "recv"}))
	defer srv.Close()
	sender, recv, recvDir := newFileTransferTestDaemons(t, nil, srv.URL)

	srcDir := t.TempDir()
	payloadA := []byte(strings.Repeat("resume-payload-A-", 4096))
	payloadB := []byte("small-tail-file")
	pathA := filepath.Join(srcDir, "resume.bin")
	pathB := filepath.Join(srcDir, "tail.txt")
	emptyPath := filepath.Join(srcDir, "empty.dat")
	if err := os.WriteFile(pathA, payloadA, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pathB, payloadB, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(emptyPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	offer, err := sender.OfferFileTransfer("nid", "recv", []string{pathA, pathB, emptyPath})
	if err != nil {
		t.Fatal(err)
	}
	if offer.ProtocolVersion != protocol.FileTransferProtocolResume {
		t.Fatalf("offer protocol = %d, want 2", offer.ProtocolVersion)
	}
	accepted, err := recv.AcceptFileTransfer("nid", offer.ID)
	if err != nil {
		t.Fatal(err)
	}
	if accepted.ProtocolVersion != protocol.FileTransferProtocolResume {
		t.Fatalf("accepted protocol = %d, want 2", accepted.ProtocolVersion)
	}
	if _, err := sender.StartFileTransfer("nid", offer.ID); err != nil {
		t.Fatal(err)
	}
	waitFileTransferServerStatus(t, fake, offer.ID, protocol.FileTransferCompleted)
	for name, want := range map[string][]byte{"resume.bin": payloadA, "tail.txt": payloadB, "empty.dat": nil} {
		got, rerr := os.ReadFile(filepath.Join(recvDir, name))
		if rerr != nil || string(got) != string(want) {
			t.Fatalf("file %s mismatch: err=%v len=%d want=%d", name, rerr, len(got), len(want))
		}
	}
	if wrapped == nil || !wrapped.inserted {
		t.Fatal("fault-injection listener did not drop the upload connection")
	}
	list, err := sender.ListFileTransfers("nid")
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Outgoing) != 1 {
		t.Fatalf("outgoing = %+v", list.Outgoing)
	}
	out := list.Outgoing[0]
	if out.Status != protocol.FileTransferCompleted || out.ResumedFrom <= 0 || out.RetryCount < 1 {
		t.Fatalf("resume diagnostics missing: status=%s resumedFrom=%d retryCount=%d", out.Status, out.ResumedFrom, out.RetryCount)
	}
	// Partial temp directories must be gone after completion.
	if entries, err := os.ReadDir(recvDir); err != nil {
		t.Fatal(err)
	} else {
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), ".snet-ft-") {
				t.Fatalf("temp directory left after completion: %s", entry.Name())
			}
		}
	}
}

func TestFileTransferV2RetryExhaustionAndManualRetry(t *testing.T) {
	withFileTransferV2RetryTuning(t, []time.Duration{10 * time.Millisecond}, 120*time.Millisecond, 64)
	fake := &fakeFileTransferV2Server{transfers: make(map[string]*protocol.FileTransfer)}
	srv := httptest.NewServer(fake.handler(map[string]string{"stok": "send", "rtok": "recv"}))
	defer srv.Close()
	sender, recv, recvDir := newFileTransferTestDaemons(t, nil, srv.URL)

	payload := []byte(strings.Repeat("manual-retry-", 8192))
	srcPath, _, err := sender.StageFileTransferFile(strings.NewReader(string(payload)), "manual.bin")
	if err != nil {
		t.Fatal(err)
	}
	offer, err := sender.OfferFileTransfer("nid", "recv", []string{srcPath})
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := recv.AcceptFileTransfer("nid", offer.ID)
	if err != nil {
		t.Fatal(err)
	}
	_ = accepted
	// Simulate the receiver going offline after acceptance by closing its
	// temporary listener without cancelling server metadata.
	it := recv.fileTransfers.get(offer.ID)
	recv.fileTransfers.mu.Lock()
	ln := it.listener
	recv.fileTransfers.mu.Unlock()
	if ln == nil {
		t.Fatal("receiver listener missing")
	}
	_ = ln.Close()
	if _, err := sender.StartFileTransfer("nid", offer.ID); err != nil {
		t.Fatal(err)
	}
	waitFileTransferServerStatus(t, fake, offer.ID, protocol.FileTransferFailed)

	list, err := sender.ListFileTransfers("nid")
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Outgoing) != 1 {
		t.Fatalf("outgoing = %+v", list.Outgoing)
	}
	failed := list.Outgoing[0]
	if !failed.Retryable || failed.Error == "" || failed.RetryCount < 1 {
		t.Fatalf("failed outgoing should be retryable with diagnostics: %+v", failed)
	}
	// Staged source copy must survive an automatic-retry exhaustion.
	sender.fileTransfers.mu.Lock()
	item := sender.fileTransfers.items[offer.ID]
	stagedLen := 0
	if item != nil {
		stagedLen = len(item.stagedDirs)
	}
	sender.fileTransfers.mu.Unlock()
	if stagedLen == 0 {
		t.Fatal("retryable failure dropped staged source files")
	}

	retried, err := sender.RetryFileTransfer("nid", offer.ID)
	if err != nil {
		t.Fatalf("manual retry: %v", err)
	}
	if retried.Status != protocol.FileTransferPending {
		t.Fatalf("retry status = %s", retried.Status)
	}
	if _, err := recv.AcceptFileTransfer("nid", offer.ID); err != nil {
		t.Fatalf("re-accept: %v", err)
	}
	if _, err := sender.StartFileTransfer("nid", offer.ID); err != nil {
		t.Fatalf("send after retry: %v", err)
	}
	waitFileTransferServerStatus(t, fake, offer.ID, protocol.FileTransferCompleted)
	got, err := os.ReadFile(filepath.Join(recvDir, "manual.bin"))
	if err != nil || string(got) != string(payload) {
		t.Fatalf("retried file mismatch: err=%v len=%d", err, len(got))
	}

	// A call with invalid local state must not hit the server retry route.
	if _, err := sender.RetryFileTransfer("nid", "missing-id"); err == nil {
		t.Fatal("retry of unknown local transfer should fail")
	}
}

func TestFileTransferV2ChecksumFailureNonRetryable(t *testing.T) {
	withFileTransferV2RetryTuning(t, []time.Duration{10 * time.Millisecond}, time.Second, 8)
	fake := &fakeFileTransferV2Server{transfers: make(map[string]*protocol.FileTransfer), tamperHash: true}
	srv := httptest.NewServer(fake.handler(map[string]string{"stok": "send", "rtok": "recv"}))
	defer srv.Close()
	sender, recv, recvDir := newFileTransferTestDaemons(t, nil, srv.URL)

	srcPath := filepath.Join(t.TempDir(), "verify.txt")
	if err := os.WriteFile(srcPath, []byte("checksum mismatch payload"), 0o600); err != nil {
		t.Fatal(err)
	}
	offer, err := sender.OfferFileTransfer("nid", "recv", []string{srcPath})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := recv.AcceptFileTransfer("nid", offer.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := sender.StartFileTransfer("nid", offer.ID); err != nil {
		t.Fatal(err)
	}
	waitFileTransferServerStatus(t, fake, offer.ID, protocol.FileTransferFailed)
	deadline := time.Now().Add(5 * time.Second)
	for {
		entries, _ := os.ReadDir(recvDir)
		if len(entries) == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("failed checksum left files: %v", entries)
		}
		time.Sleep(20 * time.Millisecond)
	}
	list, err := sender.ListFileTransfers("nid")
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Outgoing) == 0 {
		t.Fatal("missing outgoing failure record")
	}
	if list.Outgoing[0].Retryable {
		t.Fatalf("checksum failure must not be retryable: %+v", list.Outgoing[0])
	}
	res, err := recv.GetFileTransfer("nid", offer.ID)
	if err != nil || res.Transfer == nil || !strings.Contains(res.Transfer.Error, "校验失败") {
		t.Fatalf("receiver checksum error = %+v err=%v", res.Transfer, err)
	}
}

func TestFileTransferV2TokenValidationAndTakeover(t *testing.T) {
	withFileTransferV2RetryTuning(t, []time.Duration{10 * time.Millisecond}, time.Second, 8)
	fake := &fakeFileTransferV2Server{transfers: make(map[string]*protocol.FileTransfer)}
	srv := httptest.NewServer(fake.handler(map[string]string{"stok": "send", "rtok": "recv"}))
	defer srv.Close()
	sender, recv, recvDir := newFileTransferTestDaemons(t, nil, srv.URL)

	payload := []byte(strings.Repeat("takeover-payload-", 8192))
	srcPath := filepath.Join(t.TempDir(), "takeover.bin")
	if err := os.WriteFile(srcPath, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	offer, err := sender.OfferFileTransfer("nid", "recv", []string{srcPath})
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := recv.AcceptFileTransfer("nid", offer.ID)
	if err != nil {
		t.Fatal(err)
	}
	target := fmt.Sprintf("127.0.0.1:%d", accepted.Port)
	do := func(method, path, token string, body io.Reader, contentLength int64) (*http.Response, []byte) {
		t.Helper()
		req, err := http.NewRequest(method, "http://"+target+path, body)
		if err != nil {
			t.Fatal(err)
		}
		if token != "" {
			req.Header.Set("X-File-Transfer-Token", token)
		}
		if contentLength >= 0 {
			req.ContentLength = contentLength
		}
		client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
		resp, err := client.Do(req)
		if err != nil {
			return nil, nil
		}
		defer resp.Body.Close()
		data, _ := io.ReadAll(resp.Body)
		return resp, data
	}
	// Wrong token and mismatched transfer ID are rejected without failing.
	if resp, _ := do(http.MethodGet, "/state?transfer="+offer.ID, "wrong-token", nil, 0); resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong token response = %v", resp)
	}
	if resp, _ := do(http.MethodGet, "/state?transfer=ft_other", accepted.Token, nil, 0); resp == nil || resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("wrong transfer state response = %v", resp)
	}
	if resp, _ := do(http.MethodPost, fmt.Sprintf("/upload?transfer=%s&file=9&offset=0", offer.ID), accepted.Token, strings.NewReader("x"), 1); resp == nil || resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad file index response = %v", resp)
	}
	if resp, _ := do(http.MethodPost, fmt.Sprintf("/upload?transfer=%s&file=0&offset=-1", offer.ID), accepted.Token, strings.NewReader("x"), 1); resp == nil || resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("negative offset response = %v", resp)
	}
	if resp, _ := do(http.MethodPost, fmt.Sprintf("/upload?transfer=%s&file=0&offset=0", offer.ID), accepted.Token, strings.NewReader("x"), 1); resp == nil || resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("content length mismatch response = %v", resp)
	}
	if resp, _ := do(http.MethodPost, fmt.Sprintf("/upload?transfer=%s&file=0&offset=%d", offer.ID, len(payload)-1), accepted.Token, strings.NewReader("x"), 1); resp == nil || resp.StatusCode != http.StatusConflict {
		t.Fatalf("offset beyond data response = %v", resp)
	}

	// Start a partial upload, then take it over with /state + a resumed upload.
	conn, err := net.DialTimeout("tcp4", target, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	half := len(payload) / 2
	header := fmt.Sprintf("POST /upload?transfer=%s&file=0&offset=0 HTTP/1.1\r\nHost: test\r\nX-File-Transfer-Token: %s\r\nContent-Length: %d\r\n\r\n",
		offer.ID, accepted.Token, len(payload))
	if _, err := io.WriteString(conn, header); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write(payload[:half]); err != nil {
		t.Fatal(err)
	}
	// Wait for the receiver to persist some bytes.
	deadline := time.Now().Add(3 * time.Second)
	var received int64
	for {
		it := recv.fileTransfers.get(offer.ID)
		recv.fileTransfers.mu.Lock()
		tmpDir := ""
		status := ""
		if it != nil {
			tmpDir = it.tmpDir
			status = it.status
		}
		recv.fileTransfers.mu.Unlock()
		if tmpDir != "" && status == protocol.FileTransferTransferring {
			if st, err := os.Stat(fileTransferV2PartPath(tmpDir, 0)); err == nil && st.Size() > 0 {
				received = st.Size()
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("receiver did not persist partial upload")
		}
		time.Sleep(10 * time.Millisecond)
	}
	resp, body := do(http.MethodGet, "/state?transfer="+offer.ID, accepted.Token, nil, 0)
	if resp == nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("state response = %v body=%s", resp, body)
	}
	var state fileTransferV2State
	if err := json.Unmarshal(body, &state); err != nil {
		t.Fatal(err)
	}
	if len(state.Files) != 1 || state.Files[0].Received < received || state.Files[0].Received > int64(len(payload)) {
		t.Fatalf("state = %+v (persisted at least %d)", state, received)
	}
	offset := state.Files[0].Received
	if offset == int64(len(payload)) {
		t.Fatalf("state unexpectedly complete before takeover resume")
	}
	resp, body = do(http.MethodPost, fmt.Sprintf("/upload?transfer=%s&file=0&offset=%d", offer.ID, offset), accepted.Token,
		strings.NewReader(string(payload[offset:])), int64(len(payload))-offset)
	if resp == nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("resumed upload response = %v body=%s", resp, body)
	}
	waitFileTransferServerStatus(t, fake, offer.ID, protocol.FileTransferCompleted)
	got, err := os.ReadFile(filepath.Join(recvDir, "takeover.bin"))
	if err != nil || string(got) != string(payload) {
		t.Fatalf("takeover file mismatch: err=%v len=%d want=%d", err, len(got), len(payload))
	}
}

func TestFileTransferV2SourceChangeBlocksManualRetry(t *testing.T) {
	withFileTransferV2RetryTuning(t, []time.Duration{10 * time.Millisecond}, 100*time.Millisecond, 64)
	fake := &fakeFileTransferV2Server{transfers: make(map[string]*protocol.FileTransfer)}
	srv := httptest.NewServer(fake.handler(map[string]string{"stok": "send", "rtok": "recv"}))
	defer srv.Close()
	sender, recv, _ := newFileTransferTestDaemons(t, nil, srv.URL)

	payload := []byte(strings.Repeat("source-change-", 1024))
	srcPath := filepath.Join(t.TempDir(), "changing.bin")
	if err := os.WriteFile(srcPath, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	offer, err := sender.OfferFileTransfer("nid", "recv", []string{srcPath})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := recv.AcceptFileTransfer("nid", offer.ID); err != nil {
		t.Fatal(err)
	}
	it := recv.fileTransfers.get(offer.ID)
	recv.fileTransfers.mu.Lock()
	ln := it.listener
	recv.fileTransfers.mu.Unlock()
	_ = ln.Close()
	if _, err := sender.StartFileTransfer("nid", offer.ID); err != nil {
		t.Fatal(err)
	}
	waitFileTransferServerStatus(t, fake, offer.ID, protocol.FileTransferFailed)
	// Touch/modify the source file after the failed transfer.
	time.Sleep(10 * time.Millisecond)
	if err := os.WriteFile(srcPath, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(srcPath, future, future); err != nil {
		t.Fatal(err)
	}
	if _, err := sender.RetryFileTransfer("nid", offer.ID); err == nil || !strings.Contains(err.Error(), "源文件") {
		t.Fatalf("retry with changed source err = %v, want source changed error", err)
	}
	fake.mu.Lock()
	status := fake.transfers[offer.ID].Status
	fake.mu.Unlock()
	if status != protocol.FileTransferFailed {
		t.Fatalf("server status changed after rejected local retry: %s", status)
	}
}

func TestFileTransferV2CancelDuringRetryWait(t *testing.T) {
	withFileTransferV2RetryTuning(t, []time.Duration{300 * time.Millisecond}, 5*time.Second, 64)
	fake := &fakeFileTransferV2Server{transfers: make(map[string]*protocol.FileTransfer)}
	srv := httptest.NewServer(fake.handler(map[string]string{"stok": "send", "rtok": "recv"}))
	defer srv.Close()
	sender, recv, recvDir := newFileTransferTestDaemons(t, nil, srv.URL)

	payload := []byte(strings.Repeat("cancel-while-retrying-", 1024))
	srcPath := filepath.Join(t.TempDir(), "cancel.bin")
	if err := os.WriteFile(srcPath, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	offer, err := sender.OfferFileTransfer("nid", "recv", []string{srcPath})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := recv.AcceptFileTransfer("nid", offer.ID); err != nil {
		t.Fatal(err)
	}
	it := recv.fileTransfers.get(offer.ID)
	recv.fileTransfers.mu.Lock()
	ln := it.listener
	recv.fileTransfers.mu.Unlock()
	_ = ln.Close()
	if _, err := sender.StartFileTransfer("nid", offer.ID); err != nil {
		t.Fatal(err)
	}
	// Wait until the sender enters its retry wait, then cancel.
	deadline := time.Now().Add(3 * time.Second)
	for {
		local := sender.fileTransfers.get(offer.ID)
		retrying := false
		if local != nil {
			sender.fileTransfers.mu.Lock()
			retrying = local.retrying
			sender.fileTransfers.mu.Unlock()
		}
		if retrying {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("sender did not enter retrying state")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := sender.CancelFileTransfer("nid", offer.ID); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(3 * time.Second)
	for {
		fake.mu.Lock()
		status := fake.transfers[offer.ID].Status
		fake.mu.Unlock()
		local := sender.fileTransfers.get(offer.ID)
		localStatus := ""
		if local != nil {
			sender.fileTransfers.mu.Lock()
			localStatus = local.status
			sender.fileTransfers.mu.Unlock()
		}
		if status == protocol.FileTransferCancelled && localStatus == protocol.FileTransferCancelled {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("cancel did not finish: server=%s local=%s", status, localStatus)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if entries, err := os.ReadDir(recvDir); err == nil {
		for _, entry := range entries {
			t.Fatalf("cancelled retry left file/dir in save dir: %s", entry.Name())
		}
	}
}

func TestFileTransferV2AllEmptyFiles(t *testing.T) {
	withFileTransferV2RetryTuning(t, []time.Duration{10 * time.Millisecond}, time.Second, 8)
	fake := &fakeFileTransferV2Server{transfers: make(map[string]*protocol.FileTransfer)}
	srv := httptest.NewServer(fake.handler(map[string]string{"stok": "send", "rtok": "recv"}))
	defer srv.Close()
	sender, recv, recvDir := newFileTransferTestDaemons(t, nil, srv.URL)

	srcDir := t.TempDir()
	a := filepath.Join(srcDir, "zero-a.bin")
	b := filepath.Join(srcDir, "zero-b.txt")
	if err := os.WriteFile(a, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(b, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	offer, err := sender.OfferFileTransfer("nid", "recv", []string{a, b})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := recv.AcceptFileTransfer("nid", offer.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := sender.StartFileTransfer("nid", offer.ID); err != nil {
		t.Fatal(err)
	}
	waitFileTransferServerStatus(t, fake, offer.ID, protocol.FileTransferCompleted)
	for _, name := range []string{"zero-a.bin", "zero-b.txt"} {
		st, err := os.Stat(filepath.Join(recvDir, name))
		if err != nil || st.Size() != 0 {
			t.Fatalf("empty file %s: st=%v err=%v", name, st, err)
		}
	}
}

func TestDescribeFileTransferServerError(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{&httpStatusErr{code: http.StatusNotFound, msg: ""}, "不支持文件互传"},
		{&httpStatusErr{code: http.StatusTooManyRequests, msg: "slow down"}, "过于频繁"},
		{&httpStatusErr{code: http.StatusConflict, msg: "请求已达上限"}, "状态冲突"},
	}
	for _, tc := range cases {
		got := describeFileTransferServerError(tc.err)
		if got == nil || !strings.Contains(got.Error(), tc.want) {
			t.Fatalf("describe(%v) = %v, want contains %q", tc.err, got, tc.want)
		}
	}
	plain := errors.New("plain error")
	if got := describeFileTransferServerError(plain); got != plain {
		t.Fatalf("plain error changed: %v", got)
	}
}
