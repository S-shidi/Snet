package main

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

var (
	sshWindowMu     sync.Mutex
	sshWindowOpenFn func(nid, nodeID, name string) error
)

func (s *SnetService) OpenSSHWindow(nid, nodeID, name string) error {
	sshWindowMu.Lock()
	fn := sshWindowOpenFn
	sshWindowMu.Unlock()
	if fn == nil {
		return errors.New("SSH 窗口尚未初始化")
	}
	return fn(strings.TrimSpace(nid), strings.TrimSpace(nodeID), strings.TrimSpace(name))
}

func validSSHWindowID(v string) bool {
	if v == "" || len(v) > 64 {
		return false
	}
	for _, r := range v {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-') {
			return false
		}
	}
	return true
}

func installSSHWindow(app *application.App, mainWindow *application.WebviewWindow) {
	windows := map[string]*application.WebviewWindow{}
	openFn := func(nid, nodeID, name string) error {
		if !validSSHWindowID(nid) || !validSSHWindowID(nodeID) {
			return errors.New("无效的 SSH 参数")
		}
		key := nid + "|" + nodeID
		sshWindowMu.Lock()
		if existing := windows[key]; existing != nil {
			sshWindowMu.Unlock()
			application.InvokeSync(func() {
				existing.Show()
				existing.Focus()
			})
			return nil
		}
		sshWindowMu.Unlock()
		title := "Snet SSH"
		if name != "" {
			title = "Snet SSH · " + name
		}
		targetURL := "/?window=ssh&nid=" + url.QueryEscape(nid) + "&node=" + url.QueryEscape(nodeID)
		if name != "" {
			targetURL += "&name=" + url.QueryEscape(name)
		}
		var created *application.WebviewWindow
		err := application.InvokeSyncWithError(func() error {
			w := app.Window.NewWithOptions(application.WebviewWindowOptions{
				Name:             "ssh-terminal-" + nid + "-" + nodeID,
				Title:            title,
				Width:            1200,
				Height:           820,
				MinWidth:         760,
				MinHeight:        520,
				URL:              targetURL,
				BackgroundColour: application.NewRGB(11, 16, 24),
				Mac: application.MacWindow{
					TitleBar:   application.MacTitleBarHiddenInset,
					Appearance: application.NSAppearanceNameDarkAqua,
				},
			})
			if w == nil {
				return fmt.Errorf("创建 SSH 窗口失败")
			}
			w.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
				sshWindowMu.Lock()
				if windows[key] == w {
					delete(windows, key)
				}
				sshWindowMu.Unlock()
			})
			created = w
			return nil
		})
		if err != nil {
			return err
		}
		sshWindowMu.Lock()
		windows[key] = created
		sshWindowMu.Unlock()
		created.Show()
		created.Focus()
		return nil
	}
	sshWindowMu.Lock()
	sshWindowOpenFn = openFn
	sshWindowMu.Unlock()
}
