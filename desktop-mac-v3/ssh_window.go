package main

import (
	"errors"
	"fmt"
	"net/url"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

type macDragRect struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

type macDragState struct {
	Rects  []macDragRect
	Height float64
}

var (
	sshWindowMu         sync.Mutex
	sshWindowOpenFn     func(nid, nodeID, name string) error
	sshWindowDragFn     func(nid, nodeID string, rects []macDragRect, height float64) error
	sshWindowTitlebarFn func(nid, nodeID string) (float64, error)
	sshWindowDragState  = map[string]macDragState{}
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

func (s *SnetService) UpdateSSHWindowDragRegions(nid, nodeID string, rects []macDragRect, height float64) error {
	nid = strings.TrimSpace(nid)
	nodeID = strings.TrimSpace(nodeID)
	if !validSSHWindowID(nid) || !validSSHWindowID(nodeID) {
		return errors.New("无效的 SSH 参数")
	}
	sshWindowMu.Lock()
	fn := sshWindowDragFn
	sshWindowMu.Unlock()
	if fn == nil {
		return errors.New("SSH 窗口尚未初始化")
	}
	return fn(nid, nodeID, rects, height)
}

func (s *SnetService) SSHWindowTitlebarCenter(nid, nodeID string) (float64, error) {
	nid = strings.TrimSpace(nid)
	nodeID = strings.TrimSpace(nodeID)
	if !validSSHWindowID(nid) || !validSSHWindowID(nodeID) {
		return 0, errors.New("无效的 SSH 参数")
	}
	sshWindowMu.Lock()
	fn := sshWindowTitlebarFn
	sshWindowMu.Unlock()
	if fn == nil {
		return 0, errors.New("SSH 窗口尚未初始化")
	}
	return fn(nid, nodeID)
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
					delete(sshWindowDragState, key)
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
		if runtime.GOOS == "darwin" {
			go func() {
				for attempt := 0; attempt < 50; attempt++ {
					installed := false
					application.InvokeSync(func() {
						if native := created.NativeWindow(); native != nil {
							installMacSSHDragRegion(native)
							sshWindowMu.Lock()
							state := sshWindowDragState[key]
							state.Rects = append([]macDragRect(nil), state.Rects...)
							sshWindowMu.Unlock()
							if state.Height > 0 {
								updateMacSSHDragRegionHeight(native, state.Height)
							}
							updateMacSSHDragRegions(native, state.Rects)
							installed = true
						}
					})
					if installed {
						return
					}
					time.Sleep(50 * time.Millisecond)
				}
			}()
		}
		return nil
	}
	dragFn := func(nid, nodeID string, rects []macDragRect, height float64) error {
		key := nid + "|" + nodeID
		sshWindowMu.Lock()
		w := windows[key]
		if w != nil {
			sshWindowDragState[key] = macDragState{
				Rects:  append([]macDragRect(nil), rects...),
				Height: height,
			}
		}
		sshWindowMu.Unlock()
		if w == nil {
			return errors.New("SSH 窗口不存在")
		}
		if runtime.GOOS != "darwin" {
			return nil
		}
		application.InvokeSync(func() {
			if native := w.NativeWindow(); native != nil {
				if height > 0 {
					updateMacSSHDragRegionHeight(native, height)
				}
				updateMacSSHDragRegions(native, rects)
			}
		})
		return nil
	}
	titlebarFn := func(nid, nodeID string) (float64, error) {
		key := nid + "|" + nodeID
		sshWindowMu.Lock()
		w := windows[key]
		sshWindowMu.Unlock()
		if w == nil {
			return 0, errors.New("SSH 窗口不存在")
		}
		if runtime.GOOS != "darwin" {
			return 0, nil
		}
		var centerY float64
		application.InvokeSync(func() {
			if native := w.NativeWindow(); native != nil {
				centerY = macTrafficLightCenterY(native)
			}
		})
		if centerY <= 0 {
			return 0, errors.New("无法读取窗口标题栏位置")
		}
		return centerY, nil
	}
	sshWindowMu.Lock()
	sshWindowOpenFn = openFn
	sshWindowDragFn = dragFn
	sshWindowTitlebarFn = titlebarFn
	sshWindowMu.Unlock()
}
