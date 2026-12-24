package client

import (
	"encoding/json"
	"fmt"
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

type fakeFileTransferServer struct {
	mu         sync.Mutex
	transfer   protocol.FileTransfer
	status     string
	tamperHash bool
}

func (f *fakeFileTransferServer) viewLocked(caller string) protocol.FileTransfer {
	tr := f.transfer
	if caller != "stok" && caller != "rtok" {
		// ignore
	}
	if tr.Status != protocol.FileTransferAccepted && tr.Status != protocol.FileTransferTransferring {
		tr.Port = 0
		tr.Token = ""
	}
	if tr.Status == protocol.FileTransferCompleted || tr.Status == protocol.FileTransferFailed || tr.Status == protocol.FileTransferCancelled {
		tr.Port = 0
		tr.Token = ""
	}
	return tr
}

func (f *fakeFileTransferServer) handler(nodeForToken map[string]string) http.Handler {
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
		caller := callerOf(r)
		if caller != "send" {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		var req protocol.FileTransferOfferReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var total int64
		for i := range req.Files {
			if f.tamperHash {
				req.Files[i].SHA256 = strings.Repeat("0", 64)
			}
			total += req.Files[i].Size
		}
		f.mu.Lock()
		f.transfer = protocol.FileTransfer{
			ID:             "ft_test",
			NetworkID:      nid,
			SenderNodeID:   "send",
			ReceiverNodeID: req.TargetNodeID,
			Files:          req.Files,
			TotalBytes:     total,
			Status:         protocol.FileTransferPending,
			CreatedAt:      time.Now().Unix(),
			UpdatedAt:      time.Now().Unix(),
			ExpiresAt:      time.Now().Add(2 * time.Minute).Unix(),
		}
		view := f.transfer
		f.mu.Unlock()
		writeJSON(w, view)
	})
	mux.HandleFunc("GET "+base+"/{id}", func(w http.ResponseWriter, r *http.Request) {
		caller := callerOf(r)
		f.mu.Lock()
		view := f.viewLocked(caller)
		f.mu.Unlock()
		writeJSON(w, protocol.FileTransferStateResp{Transfer: &view})
	})
	mux.HandleFunc("POST "+base+"/{id}/accept", func(w http.ResponseWriter, r *http.Request) {
		if callerOf(r) != "recv" {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		var req protocol.FileTransferAcceptReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		if f.transfer.Status != protocol.FileTransferPending {
			f.mu.Unlock()
			http.Error(w, "not pending", http.StatusConflict)
			return
		}
		f.transfer.Status = protocol.FileTransferAccepted
		f.transfer.Port = req.Port
		f.transfer.Token = req.Token
		view := f.transfer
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
		f.transfer.Status = req.Status
		f.status = req.Status
		view := f.viewLocked(callerOf(r))
		f.mu.Unlock()
		writeJSON(w, view)
	})
	mux.HandleFunc("POST "+base+"/{id}/cancel", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.transfer.Status = protocol.FileTransferCancelled
		f.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /api/v1/networks/"+nid+"/peers", func(w http.ResponseWriter, r *http.Request) {
		caller := callerOf(r)
		writeJSON(w, protocol.PeersResp{
			Self:   &protocol.Node{ID: caller, IP: "127.0.0.1"},
			Peers:  []protocol.Node{{ID: "recv", IP: "127.0.0.1"}, {ID: "send", IP: "127.0.0.1"}},
			Subnet: "10.0.0.0/24",
		})
	})
	return mux
}

func TestFileTransferEndToEndOverLoopback(t *testing.T) {
	fake := &fakeFileTransferServer{}
	srv := httptest.NewServer(fake.handler(map[string]string{
		"stok": "send",
		"rtok": "recv",
	}))
	defer srv.Close()

	recvDir := t.TempDir()
	recv, _ := newTestDaemon(t)
	if recv.cfg.Networks == nil {
		recv.cfg.Networks = map[string]*NetworkCfg{}
	}
	recv.cfg.Networks["nid"] = &NetworkCfg{NodeID: "recv", Token: "rtok", IP: "127.0.0.1", SnetServURL: srv.URL}
	if _, err := recv.SetFileTransferDir(recvDir); err != nil {
		t.Fatal(err)
	}

	sender, _ := newTestDaemon(t)
	if sender.cfg.Networks == nil {
		sender.cfg.Networks = map[string]*NetworkCfg{}
	}
	sender.cfg.Networks["nid"] = &NetworkCfg{NodeID: "send", Token: "stok", IP: "127.0.0.1", SnetServURL: srv.URL}

	srcDir := t.TempDir()
	srcPath := filepath.Join(srcDir, "photo.jpg")
	payload := []byte(strings.Repeat("snet-file-transfer-payload-", 4096))
	if err := os.WriteFile(srcPath, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	emptyPath := filepath.Join(srcDir, "empty.txt")
	if err := os.WriteFile(emptyPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	offer, err := sender.OfferFileTransfer("nid", "recv", []string{srcPath, emptyPath})
	if err != nil {
		t.Fatalf("offer: %v", err)
	}
	if offer.ID != "ft_test" || offer.Status != protocol.FileTransferPending || offer.LocalPaths == nil || len(offer.Files) != 2 {
		t.Fatalf("offer = %+v", offer)
	}
	accepted, err := recv.AcceptFileTransfer("nid", offer.ID)
	if err != nil {
		t.Fatalf("accept: %v", err)
	}
	if accepted.Port == 0 || accepted.Token == "" {
		t.Fatalf("accepted = %+v", accepted)
	}

	// A wrong token must be rejected without consuming the one-time token or
	// tearing down the listener.
	wrongReq, _ := http.NewRequest(http.MethodPost, fmt.Sprintf("http://127.0.0.1:%d/upload?transfer=ft_test", accepted.Port), strings.NewReader("x"))
	wrongReq.Header.Set("X-File-Transfer-Token", "wrong-token-0123456789")
	resp, err := http.DefaultClient.Do(wrongReq)
	if err != nil {
		t.Fatalf("wrong token request: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong token status = %d", resp.StatusCode)
	}

	if _, err := sender.StartFileTransfer("nid", offer.ID); err != nil {
		t.Fatalf("start send: %v", err)
	}
	deadline := time.Now().Add(8 * time.Second)
	for {
		fake.mu.Lock()
		status := fake.transfer.Status
		fake.mu.Unlock()
		dest := filepath.Join(recvDir, "photo.jpg")
		done, _ := os.ReadFile(dest)
		emptyInfo, emptyErr := os.Stat(filepath.Join(recvDir, "empty.txt"))
		if status == protocol.FileTransferCompleted && string(done) == string(payload) && emptyErr == nil && emptyInfo.Size() == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("transfer did not complete: status=%s err=%v", status, err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func newFileTransferTestDaemons(t *testing.T, fake *fakeFileTransferServer, srvURL string) (sender, recv *Daemon, recvDir string) {
	t.Helper()
	recvDir = t.TempDir()
	recv, _ = newTestDaemon(t)
	if recv.cfg.Networks == nil {
		recv.cfg.Networks = map[string]*NetworkCfg{}
	}
	recv.cfg.Networks["nid"] = &NetworkCfg{NodeID: "recv", Token: "rtok", IP: "127.0.0.1", SnetServURL: srvURL}
	if _, err := recv.SetFileTransferDir(recvDir); err != nil {
		t.Fatal(err)
	}
	sender, _ = newTestDaemon(t)
	if sender.cfg.Networks == nil {
		sender.cfg.Networks = map[string]*NetworkCfg{}
	}
	sender.cfg.Networks["nid"] = &NetworkCfg{NodeID: "send", Token: "stok", IP: "127.0.0.1", SnetServURL: srvURL}
	_ = fake
	return sender, recv, recvDir
}

func TestFileTransferChecksumFailureLeavesNoFile(t *testing.T) {
	fake := &fakeFileTransferServer{tamperHash: true}
	srv := httptest.NewServer(fake.handler(map[string]string{"stok": "send", "rtok": "recv"}))
	defer srv.Close()
	sender, recv, recvDir := newFileTransferTestDaemons(t, fake, srv.URL)

	srcPath := filepath.Join(t.TempDir(), "doc.txt")
	if err := os.WriteFile(srcPath, []byte("hello world"), 0o600); err != nil {
		t.Fatal(err)
	}
	offer, err := sender.OfferFileTransfer("nid", "recv", []string{srcPath})
	if err != nil {
		t.Fatalf("offer: %v", err)
	}
	if len(offer.Files) != 1 || len(offer.Files[0].SHA256) != 64 {
		t.Fatalf("offer should include sha256: %+v", offer.Files)
	}
	if _, err := recv.AcceptFileTransfer("nid", offer.ID); err != nil {
		t.Fatalf("accept: %v", err)
	}
	if _, err := sender.StartFileTransfer("nid", offer.ID); err != nil {
		t.Fatalf("start send: %v", err)
	}
	deadline := time.Now().Add(8 * time.Second)
	for {
		fake.mu.Lock()
		status := fake.transfer.Status
		fake.mu.Unlock()
		if status == protocol.FileTransferFailed {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("checksum rejection did not fail transfer: status=%s", status)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if entries, err := os.ReadDir(recvDir); err != nil {
		t.Fatal(err)
	} else if len(entries) != 0 {
		t.Fatalf("failed transfer left files in save dir: %v", entries)
	}
	res, err := recv.GetFileTransfer("nid", offer.ID)
	if err != nil || res.Transfer == nil {
		t.Fatalf("get failed state: %+v err=%v", res, err)
	}
	if res.Transfer.Error == "" || !strings.Contains(res.Transfer.Error, "校验失败") {
		t.Fatalf("receiver error = %q", res.Transfer.Error)
	}
	// Path sanitization and collision naming must stay inside the save folder.
	if got := sanitizeTransferFileName("../../etc/passwd"); got != "passwd" {
		t.Fatalf("sanitize = %q", got)
	}
	dest := uniqueDestination(recvDir, "doc.txt", map[string]bool{})
	if filepath.Dir(dest) != recvDir {
		t.Fatalf("dest escaped save dir: %q", dest)
	}
}

func TestFileTransferCancelClosesListener(t *testing.T) {
	fake := &fakeFileTransferServer{}
	srv := httptest.NewServer(fake.handler(map[string]string{"stok": "send", "rtok": "recv"}))
	defer srv.Close()
	sender, recv, _ := newFileTransferTestDaemons(t, fake, srv.URL)
	srcPath := filepath.Join(t.TempDir(), "a.txt")
	if err := os.WriteFile(srcPath, []byte("abc"), 0o600); err != nil {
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
	if err := recv.CancelFileTransfer("nid", offer.ID); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		conn, err := net.DialTimeout("tcp4", fmt.Sprintf("127.0.0.1:%d", accepted.Port), 150*time.Millisecond)
		if err != nil {
			break
		}
		_ = conn.Close()
		if time.Now().After(deadline) {
			t.Fatalf("receiver listener still open after cancel on port %d", accepted.Port)
		}
		time.Sleep(30 * time.Millisecond)
	}
	fake.mu.Lock()
	status := fake.transfer.Status
	fake.mu.Unlock()
	if status != protocol.FileTransferCancelled {
		t.Fatalf("server status = %s", status)
	}
}

func TestFileTransferCancelActiveConnectionDoesNotSave(t *testing.T) {
	fake := &fakeFileTransferServer{}
	srv := httptest.NewServer(fake.handler(map[string]string{"stok": "send", "rtok": "recv"}))
	defer srv.Close()
	sender, recv, recvDir := newFileTransferTestDaemons(t, fake, srv.URL)
	srcPath := filepath.Join(t.TempDir(), "big.bin")
	payload := []byte(strings.Repeat("active-cancel-payload-", 4096))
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
	conn, err := net.DialTimeout("tcp4", fmt.Sprintf("127.0.0.1:%d", accepted.Port), 2*time.Second)
	if err != nil {
		t.Fatalf("dial receiver: %v", err)
	}
	if _, err := fmt.Fprintf(conn, "POST /upload?transfer=%s HTTP/1.1\r\nHost: test\r\nX-File-Transfer-Token: %s\r\nContent-Length: %d\r\nConnection: close\r\n\r\n",
		offer.ID, accepted.Token, len(payload)); err != nil {
		t.Fatalf("write headers: %v", err)
	}
	if _, err := conn.Write(payload[:len(payload)/2]); err != nil {
		t.Fatalf("write partial body: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		fake.mu.Lock()
		status := fake.transfer.Status
		fake.mu.Unlock()
		if status == protocol.FileTransferTransferring {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("receiver never entered transferring: status=%s", status)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := recv.CancelFileTransfer("nid", offer.ID); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	_ = conn.Close()
	deadline = time.Now().Add(3 * time.Second)
	for {
		if entries, err := os.ReadDir(recvDir); err == nil && len(entries) == 0 {
			it := recv.fileTransfers.get(offer.ID)
			if it != nil {
				recv.fileTransfers.mu.Lock()
				listening := it.listener != nil || it.conn != nil
				recv.fileTransfers.mu.Unlock()
				if !listening {
					break
				}
			}
		}
		if time.Now().After(deadline) {
			entries, _ := os.ReadDir(recvDir)
			t.Fatalf("cancelled active transfer left files or open connection: %v", entries)
		}
		time.Sleep(30 * time.Millisecond)
	}
	res, err := recv.GetFileTransfer("nid", offer.ID)
	if err != nil || res.Transfer == nil || res.Transfer.Status != protocol.FileTransferCancelled {
		t.Fatalf("cancelled state = %+v err=%v", res.Transfer, err)
	}
}

func TestFileTransferDirConfig(t *testing.T) {
	d, _ := newTestDaemon(t)
	cfg := d.FileTransferConfig()
	if cfg.Dir == "" || cfg.Custom {
		t.Fatalf("default config = %+v", cfg)
	}
	blocker := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := d.SetFileTransferDir(blocker); err == nil {
		t.Fatal("expected error for non-directory save path")
	}
	if _, err := d.SetFileTransferDir("alias Macintosh HD:Users:shidi:Downloads:"); err == nil {
		t.Fatal("expected error for AppleScript alias directory")
	}
	custom := filepath.Join(t.TempDir(), "nested", "receive")
	updated, err := d.SetFileTransferDir(custom)
	if err != nil {
		t.Fatalf("set custom dir: %v", err)
	}
	abs, _ := filepath.Abs(custom)
	if !updated.Custom || updated.Dir != abs {
		t.Fatalf("updated config = %+v", updated)
	}
	if st, err := os.Stat(abs); err != nil || !st.IsDir() {
		t.Fatalf("custom dir not created: %v", err)
	}
	cleared, err := d.SetFileTransferDir("")
	if err != nil {
		t.Fatalf("clear dir: %v", err)
	}
	if cleared.Custom || cleared.Dir != cleared.DefaultDir {
		t.Fatalf("cleared config = %+v", cleared)
	}
}

func TestFileTransferOpenDirValidatesLocalCompletedReceive(t *testing.T) {
	oldCanOpen, oldOpen := fileTransferCanOpenDir, openFileTransferPath
	t.Cleanup(func() {
		fileTransferCanOpenDir = oldCanOpen
		openFileTransferPath = oldOpen
	})
	fileTransferCanOpenDir = func() bool { return true }
	var opened string
	openFileTransferPath = func(dir string) error {
		opened = dir
		return nil
	}

	d, _ := newTestDaemon(t)
	saveDir := t.TempDir()
	it := d.fileTransfers.ensure("done-id", "nid", false)
	d.fileTransfers.mu.Lock()
	it.status = protocol.FileTransferCompleted
	it.saveDir = saveDir
	it.destPaths = []string{filepath.Join(saveDir, "a.txt")}
	d.fileTransfers.mu.Unlock()
	if err := d.OpenFileTransferDir("nid", "done-id"); err != nil {
		t.Fatalf("open completed receive dir: %v", err)
	}
	if opened != saveDir {
		t.Fatalf("opened = %q, want %q", opened, saveDir)
	}

	// Only completed incoming transfers in the requested network are eligible.
	if err := d.OpenFileTransferDir("other", "done-id"); err == nil || opened != saveDir {
		t.Fatalf("wrong nid should not open: err=%v opened=%q", err, opened)
	}
	if err := d.OpenFileTransferDir("nid", "missing"); err == nil {
		t.Fatal("unknown transfer should not open")
	}
	out := d.fileTransfers.ensure("out-id", "nid", true)
	d.fileTransfers.mu.Lock()
	out.status = protocol.FileTransferCompleted
	out.saveDir = saveDir
	out.destPaths = []string{filepath.Join(saveDir, "b.txt")}
	d.fileTransfers.mu.Unlock()
	if err := d.OpenFileTransferDir("nid", "out-id"); err == nil {
		t.Fatal("outgoing transfer should not open")
	}
	d.fileTransfers.mu.Lock()
	it.status = protocol.FileTransferTransferring
	d.fileTransfers.mu.Unlock()
	if err := d.OpenFileTransferDir("nid", "done-id"); err == nil {
		t.Fatal("unfinished transfer should not open")
	}
	d.fileTransfers.mu.Lock()
	it.status = protocol.FileTransferCompleted
	d.fileTransfers.mu.Unlock()
	fileTransferCanOpenDir = func() bool { return false }
	if err := d.OpenFileTransferDir("nid", "done-id"); err == nil {
		t.Fatal("unsupported environment should report an error")
	}
	if cfg := d.FileTransferConfig(); cfg.CanOpenDir {
		t.Fatalf("config canOpenDir = true when probe disabled: %+v", cfg)
	}
	fileTransferCanOpenDir = func() bool { return true }
	if cfg := d.FileTransferConfig(); !cfg.CanOpenDir {
		t.Fatalf("config canOpenDir = false when probe enabled: %+v", cfg)
	}
}

type fakeMultiFileTransferServer struct {
	mu        sync.Mutex
	transfers map[string]*protocol.FileTransfer
	order     []string
}

func (f *fakeMultiFileTransferServer) view(tr *protocol.FileTransfer) protocol.FileTransfer {
	out := *tr
	out.Files = append([]protocol.FileTransferFile(nil), tr.Files...)
	if out.Status != protocol.FileTransferAccepted && out.Status != protocol.FileTransferTransferring {
		out.Port = 0
		out.Token = ""
	}
	if out.Status == protocol.FileTransferCompleted || out.Status == protocol.FileTransferFailed || out.Status == protocol.FileTransferCancelled {
		out.Port = 0
		out.Token = ""
	}
	return out
}

func (f *fakeMultiFileTransferServer) handler(nodeForToken map[string]string) http.Handler {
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
		for _, file := range req.Files {
			total += file.Size
		}
		f.mu.Lock()
		id := fmt.Sprintf("ft_multi_%d", len(f.order)+1)
		tr := &protocol.FileTransfer{
			ID:             id,
			NetworkID:      nid,
			SessionID:      req.SessionID,
			SenderNodeID:   "send",
			ReceiverNodeID: req.TargetNodeID,
			Files:          append([]protocol.FileTransferFile(nil), req.Files...),
			TotalBytes:     total,
			Status:         protocol.FileTransferPending,
			CreatedAt:      time.Now().Unix() + int64(len(f.order)),
			UpdatedAt:      time.Now().Unix(),
			ExpiresAt:      time.Now().Add(2 * time.Minute).Unix(),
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
		tr.Status = req.Status
		tr.Reason = req.Reason
		tr.UpdatedAt = time.Now().Unix()
		view := f.view(tr)
		f.mu.Unlock()
		writeJSON(w, view)
	})
	mux.HandleFunc("POST "+base+"/{id}/cancel", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		if tr := f.transfers[r.PathValue("id")]; tr != nil {
			tr.Status = protocol.FileTransferCancelled
		}
		f.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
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

func TestFileTransferContinuousSessionAutoAcceptAndClose(t *testing.T) {
	fake := &fakeMultiFileTransferServer{transfers: make(map[string]*protocol.FileTransfer)}
	srv := httptest.NewServer(fake.handler(map[string]string{"stok": "send", "rtok": "recv"}))
	defer srv.Close()
	sender, recv, recvDir := newFileTransferTestDaemons(t, nil, srv.URL)
	srcDir := t.TempDir()

	waitFile := func(name string, want []byte) {
		t.Helper()
		deadline := time.Now().Add(8 * time.Second)
		path := filepath.Join(recvDir, name)
		for {
			got, err := os.ReadFile(path)
			if err == nil && string(got) == string(want) {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("file %s did not arrive: %v", name, err)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	waitStatus := func(id, status string) {
		t.Helper()
		deadline := time.Now().Add(8 * time.Second)
		for {
			fake.mu.Lock()
			tr := fake.transfers[id]
			got := ""
			if tr != nil {
				got = tr.Status
			}
			fake.mu.Unlock()
			if got == status {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("transfer %s status = %q, want %q", id, got, status)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	runSenderSend := func(id string) {
		t.Helper()
		for attempt := 0; attempt < 20; attempt++ {
			if _, err := sender.StartFileTransfer("nid", id); err == nil {
				return
			}
			time.Sleep(30 * time.Millisecond)
		}
		t.Fatalf("start send %s failed", id)
	}

	// First explicit accept establishes the session.
	src1 := filepath.Join(srcDir, "first.txt")
	payload1 := []byte("first continuous file")
	if err := os.WriteFile(src1, payload1, 0o600); err != nil {
		t.Fatal(err)
	}
	offer1, err := sender.OfferFileTransfer("nid", "recv", []string{src1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := recv.AcceptFileTransfer("nid", offer1.ID); err != nil {
		t.Fatal(err)
	}
	runSenderSend(offer1.ID)
	waitStatus(offer1.ID, protocol.FileTransferCompleted)
	waitFile("first.txt", payload1)
	if err := recv.TouchFileTransferSession("nid", offer1.ID); err != nil {
		t.Fatal(err)
	}

	// A continuation carrying the session ID is auto-accepted by the receiver.
	src2 := filepath.Join(srcDir, "second.txt")
	payload2 := []byte("second continuous file")
	if err := os.WriteFile(src2, payload2, 0o600); err != nil {
		t.Fatal(err)
	}
	offer2, err := sender.OfferFileTransfer("nid", "recv", []string{src2}, offer1.ID)
	if err != nil {
		t.Fatal(err)
	}
	if offer2.SessionID != offer1.ID {
		t.Fatalf("continuation session = %q, want %q", offer2.SessionID, offer1.ID)
	}
	list, err := recv.ListFileTransfers("nid")
	if err != nil {
		t.Fatal(err)
	}
	foundAccepted := false
	for _, tr := range list.Incoming {
		if tr.ID == offer2.ID && tr.Status == protocol.FileTransferAccepted && tr.Port != 0 && tr.Token != "" {
			foundAccepted = true
		}
	}
	if !foundAccepted {
		t.Fatalf("continuation was not auto-accepted: %+v", list.Incoming)
	}
	runSenderSend(offer2.ID)
	waitStatus(offer2.ID, protocol.FileTransferCompleted)
	waitFile("second.txt", payload2)

	// Closing the receiver prompt revokes the grant; the next offer waits for
	// explicit approval again.
	if err := recv.CloseFileTransferSession("nid", offer2.ID); err != nil {
		t.Fatal(err)
	}
	src3 := filepath.Join(srcDir, "third.txt")
	payload3 := []byte("third requires approval")
	if err := os.WriteFile(src3, payload3, 0o600); err != nil {
		t.Fatal(err)
	}
	offer3, err := sender.OfferFileTransfer("nid", "recv", []string{src3}, offer1.ID)
	if err != nil {
		t.Fatal(err)
	}
	list, err = recv.ListFileTransfers("nid")
	if err != nil {
		t.Fatal(err)
	}
	foundPending := false
	for _, tr := range list.Incoming {
		if tr.ID == offer3.ID && tr.Status == protocol.FileTransferPending {
			foundPending = true
		}
	}
	if !foundPending {
		t.Fatalf("closed session should require approval: %+v", list.Incoming)
	}
}

func TestFileTransferMultipleNonEmptyFilesOverLoopback(t *testing.T) {
	fake := &fakeFileTransferServer{}
	srv := httptest.NewServer(fake.handler(map[string]string{"stok": "send", "rtok": "recv"}))
	defer srv.Close()
	sender, recv, recvDir := newFileTransferTestDaemons(t, fake, srv.URL)

	srcDir := t.TempDir()
	payloadA := []byte(strings.Repeat("first-non-empty-file-", 1024))
	payloadB := []byte(strings.Repeat("second-non-empty-file-payload-", 2048))
	payloadC := []byte(strings.Repeat("third-file-tail-", 777))
	pathA := filepath.Join(srcDir, "first.bin")
	pathB := filepath.Join(srcDir, "second.bin")
	pathC := filepath.Join(srcDir, "empty.txt")
	if err := os.WriteFile(pathA, payloadA, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pathB, payloadB, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pathC, payloadC, 0o600); err != nil {
		t.Fatal(err)
	}
	emptyPath := filepath.Join(srcDir, "zero.bin")
	if err := os.WriteFile(emptyPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	offer, err := sender.OfferFileTransfer("nid", "recv", []string{pathA, pathB, pathC, emptyPath})
	if err != nil {
		t.Fatalf("offer: %v", err)
	}
	if len(offer.Files) != 4 {
		t.Fatalf("offer files = %d", len(offer.Files))
	}
	if _, err := recv.AcceptFileTransfer("nid", offer.ID); err != nil {
		t.Fatalf("accept: %v", err)
	}
	if _, err := sender.StartFileTransfer("nid", offer.ID); err != nil {
		t.Fatalf("start send: %v", err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		fake.mu.Lock()
		status := fake.transfer.Status
		fake.mu.Unlock()
		allOK := true
		for name, want := range map[string][]byte{
			"first.bin":  payloadA,
			"second.bin": payloadB,
			"empty.txt":  payloadC,
			"zero.bin":   nil,
		} {
			got, readErr := os.ReadFile(filepath.Join(recvDir, name))
			if readErr != nil || string(got) != string(want) {
				allOK = false
				break
			}
		}
		if status == protocol.FileTransferCompleted && allOK {
			break
		}
		if status == protocol.FileTransferFailed {
			res, _ := recv.GetFileTransfer("nid", offer.ID)
			errText := ""
			if res.Transfer != nil {
				errText = res.Transfer.Error
			}
			t.Fatalf("multi-file transfer failed: %s", errText)
		}
		if time.Now().After(deadline) {
			t.Fatalf("multi-file transfer did not complete: status=%s", status)
		}
		time.Sleep(30 * time.Millisecond)
	}
}
