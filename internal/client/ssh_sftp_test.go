package client

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/S-shidi/snet/shared/protocol"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

func startSFTPTestServer(t *testing.T, root string) (int, chan *ssh.ServerConn) {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	serverCfg := &ssh.ServerConfig{
		PasswordCallback: func(c ssh.ConnMetadata, pass []byte) (*ssh.Permissions, error) {
			if c.User() == "tester" && string(pass) == "secret" {
				return nil, nil
			}
			return nil, fmt.Errorf("unauthorized")
		},
	}
	serverCfg.AddHostKey(signer)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	accepted := make(chan *ssh.ServerConn, 4)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				sc, chans, reqs, err := ssh.NewServerConn(c, serverCfg)
				if err != nil {
					_ = c.Close()
					return
				}
				select {
				case accepted <- sc:
				default:
				}
				go ssh.DiscardRequests(reqs)
				for nc := range chans {
					if nc.ChannelType() != "session" {
						_ = nc.Reject(ssh.UnknownChannelType, "session only")
						continue
					}
					ch, requests, err := nc.Accept()
					if err != nil {
						continue
					}
					go func(ch ssh.Channel, requests <-chan *ssh.Request) {
						for req := range requests {
							switch req.Type {
							case "pty-req":
								_ = req.Reply(true, nil)
							case "shell":
								_ = req.Reply(true, nil)
								go func() {
									buf := make([]byte, 1024)
									for {
										n, err := ch.Read(buf)
										if n > 0 {
											_, _ = ch.Write([]byte("echo:" + string(buf[:n])))
										}
										if err != nil {
											_ = ch.Close()
											return
										}
									}
								}()
							case "subsystem":
								var payload struct{ Subsystem string }
								if err := ssh.Unmarshal(req.Payload, &payload); err != nil || payload.Subsystem != "sftp" {
									_ = req.Reply(false, nil)
									continue
								}
								_ = req.Reply(true, nil)
								svr, err := sftp.NewServer(ch, sftp.WithServerWorkingDirectory(root))
								if err == nil {
									_ = svr.Serve()
									_ = svr.Close()
								}
								_ = ch.Close()
								return
							case "window-change":
								_ = req.Reply(true, nil)
							default:
								_ = req.Reply(false, nil)
							}
						}
						_ = ch.Close()
					}(ch, requests)
				}
			}(conn)
		}
	}()
	t.Cleanup(func() { _ = ln.Close() })
	return ln.Addr().(*net.TCPAddr).Port, accepted
}

func TestSFTPPathHelpers(t *testing.T) {
	if got := normalizeSFTPPath("", "/home/alice", "/home/alice"); got != "/home/alice" {
		t.Fatalf("home path = %q", got)
	}
	if got := normalizeSFTPPath("sub/file", "/home/alice", "/home/alice"); got != "/home/alice/sub/file" {
		t.Fatalf("relative path = %q", got)
	}
	if got := normalizeSFTPPath("~/docs", "/tmp", "/home/alice"); got != "/home/alice/docs" {
		t.Fatalf("tilde path = %q", got)
	}
	if got := normalizeSFTPPath(`C:\Users\alice`, "/", "C:/Users/alice"); got != "C:/Users/alice" {
		t.Fatalf("windows path = %q", got)
	}
	if got := sftpParentPath("/home/alice"); got != "/home" {
		t.Fatalf("parent = %q", got)
	}
	if got := sftpParentPath("/"); got != "" {
		t.Fatalf("root parent = %q", got)
	}
	if got := sftpParentPath("C:/Users"); got != "C:/" {
		t.Fatalf("drive parent = %q", got)
	}
	if !isSFTPRootPath("/") || !isSFTPRootPath("C:/") || !isSFTPRootPath("/C:/") {
		t.Fatal("root detection failed")
	}
}

func TestSFTPOperationsAndReconnect(t *testing.T) {
	root := t.TempDir()
	port, accepted := startSFTPTestServer(t, root)
	path := filepath.Join(t.TempDir(), "config.json")
	d := NewDaemonAt(&Config{
		WireguardPort: protocol.DefaultWGPort,
		DeviceID:      "dev-ssh-sftp",
		PrivateKey:    strings.Repeat("44", 32),
		Networks: map[string]*NetworkCfg{
			"N1": {NodeID: "NODE1", IP: "127.0.0.2", Subnet: "127.0.0.0/8", Active: true},
		},
	}, path)
	defer d.Close()

	req := SSHSessionReq{
		NID: "N1", NodeID: "NODE1", NodeName: "target", Host: "127.0.0.1", Port: port,
		Username: "tester", Password: "secret", Cols: 80, Rows: 24,
	}
	resp, err := d.CreateSSHSession(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Status != "host_key_required" {
		t.Fatalf("first status = %s", resp.Status)
	}
	if err := d.trustSSHHostKey("N1", "NODE1", resp.Fingerprint); err != nil {
		t.Fatal(err)
	}
	resp, err = d.CreateSSHSession(req)
	if err != nil {
		t.Fatal(err)
	}
	sid := resp.SessionID
	if sid == "" {
		t.Fatal("missing session id")
	}
	defer d.CloseSSHSession(sid)
	_ = accepted

	list, err := d.SFTPList(sid, "")
	if err != nil {
		t.Fatalf("list home: %v", err)
	}
	if list.Path == "" || list.Home == "" {
		t.Fatalf("home list = %+v", list)
	}
	if err := d.SFTPMkdir(sid, list.Path, "docs"); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	payload := []byte("hello sftp content")
	written, err := d.SFTPUpload(context.Background(), sid, list.Path, "hello.txt", false, bytes.NewReader(payload))
	if err != nil || written != int64(len(payload)) {
		t.Fatalf("upload written=%d err=%v", written, err)
	}
	if _, err := d.SFTPUpload(context.Background(), sid, list.Path, "hello.txt", false, bytes.NewReader(payload)); err != errSFTPTargetExists {
		t.Fatalf("duplicate upload err = %v", err)
	}
	updated := []byte("updated")
	if _, err := d.SFTPUpload(context.Background(), sid, list.Path, "hello.txt", true, bytes.NewReader(updated)); err != nil {
		t.Fatalf("overwrite upload: %v", err)
	}
	list, err = d.SFTPList(sid, list.Path)
	if err != nil {
		t.Fatal(err)
	}
	var hello *SSHFileEntry
	var docs *SSHFileEntry
	for i := range list.Entries {
		switch list.Entries[i].Name {
		case "hello.txt":
			hello = &list.Entries[i]
		case "docs":
			docs = &list.Entries[i]
		}
	}
	if hello == nil || hello.IsDir || hello.Size != int64(len(updated)) {
		t.Fatalf("hello entry = %+v", hello)
	}
	if docs == nil || !docs.IsDir {
		t.Fatalf("docs entry = %+v", docs)
	}
	if err := d.SFTPRename(sid, hello.Path, "renamed.txt"); err != nil {
		t.Fatalf("rename: %v", err)
	}
	renamedPath := sftpJoin(list.Path, "renamed.txt")
	file, info, err := d.SFTPOpenRead(sid, renamedPath)
	if err != nil {
		t.Fatalf("open read: %v", err)
	}
	data, _ := io.ReadAll(file)
	_ = file.Close()
	if string(data) != string(updated) || info.Size() != int64(len(updated)) {
		t.Fatalf("download data=%q info=%v", data, info.Size())
	}
	if err := d.SFTPDelete(sid, docs.Path, false); err != nil {
		t.Fatalf("delete empty dir: %v", err)
	}
	if err := d.SFTPDelete(sid, list.Path, true); err == nil {
		t.Fatal("deleting home/root should be rejected")
	}
	if err := d.SFTPDelete(sid, "/", true); err == nil {
		t.Fatal("deleting filesystem root should be rejected")
	}
	if err := d.SFTPDelete(sid, renamedPath, false); err != nil {
		t.Fatalf("delete file: %v", err)
	}
	if _, err := d.SFTPList(sid, renamedPath); err == nil {
		t.Fatal("deleted file still listed")
	}

	// Drop the SSH connection and ensure SFTP is rebuilt on the same session.
	first := <-accepted
	_ = first.Close()
	sess := d.sshSessions.get(sid)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		sess.mu.Lock()
		closed := sess.closed
		sess.mu.Unlock()
		if closed {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := d.ReconnectSSHSession(sid); err != nil {
		t.Fatalf("reconnect: %v", err)
	}
	if _, err := d.SFTPList(sid, ""); err != nil {
		t.Fatalf("list after reconnect: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "local-check.txt"), []byte("ok"), 0o644); err == nil {
		if _, err := d.SFTPList(sid, ""); err != nil {
			t.Fatal(err)
		}
	}
}
