package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

var (
	screenShareHandlerMu       sync.Mutex
	screenShareOpenFn          func(nid, sharer string) error
	screenShareCloseFn         func()
	screenShareFullscreenGetFn func() (bool, error)
	screenShareFullscreenSetFn func(enabled *bool) (bool, error)
)

func (s *SnetService) OpenScreenShareWindow(nid, sharer string) error {
	screenShareHandlerMu.Lock()
	fn := screenShareOpenFn
	screenShareHandlerMu.Unlock()
	if fn == nil {
		return errors.New("观看窗口尚未初始化")
	}
	return fn(strings.TrimSpace(nid), strings.TrimSpace(sharer))
}

func (s *SnetService) CloseScreenShareWindow() {
	screenShareHandlerMu.Lock()
	fn := screenShareCloseFn
	screenShareHandlerMu.Unlock()
	if fn != nil {
		fn()
	}
}

func (s *SnetService) ScreenShareFullscreen() (bool, error) {
	screenShareHandlerMu.Lock()
	fn := screenShareFullscreenGetFn
	screenShareHandlerMu.Unlock()
	if fn == nil {
		return false, errors.New("观看窗口尚未初始化")
	}
	return fn()
}

func (s *SnetService) SetScreenShareFullscreen(enabled *bool) (bool, error) {
	screenShareHandlerMu.Lock()
	fn := screenShareFullscreenSetFn
	screenShareHandlerMu.Unlock()
	if fn == nil {
		return false, errors.New("观看窗口尚未初始化")
	}
	return fn(enabled)
}

func validScreenShareID(v string) bool {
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

func installScreenShareWindow(app *application.App, mainWindow *application.WebviewWindow) {
	var mu sync.Mutex
	var viewer *application.WebviewWindow
	var viewerNID string
	opening := false

	closeViewer := func() {
		mu.Lock()
		w := viewer
		viewer = nil
		viewerNID = ""
		mu.Unlock()
		if w != nil {
			w.Close()
		}
	}

	leaveViewer := func(nid string) {
		if nid == "" {
			return
		}
		token, err := readCtlToken()
		if err != nil {
			return
		}
		body, _ := json.Marshal(map[string]string{"nid": nid})
		req, err := http.NewRequest(http.MethodPost, "http://"+ctlAddr+"/ctl/screen-share/leave", bytes.NewReader(body))
		if err != nil {
			return
		}
		req.Header.Set("X-Ctl-Token", token)
		req.Header.Set("Content-Type", "application/json")
		resp, err := (&http.Client{Timeout: 3 * time.Second}).Do(req)
		if err == nil {
			_ = resp.Body.Close()
		}
	}

	getFullscreen := func() (bool, error) {
		mu.Lock()
		w := viewer
		mu.Unlock()
		if w == nil {
			return false, errors.New("观看窗口未打开")
		}
		return application.InvokeSyncWithResult(func() bool { return w.IsFullscreen() }), nil
	}

	setFullscreen := func(enabled *bool) (bool, error) {
		mu.Lock()
		w := viewer
		mu.Unlock()
		if w == nil {
			return false, errors.New("观看窗口未打开")
		}
		current := application.InvokeSyncWithResult(func() bool { return w.IsFullscreen() })
		want := !current
		if enabled != nil {
			want = *enabled
		}
		if want == current {
			return current, nil
		}
		if err := application.InvokeSyncWithError(func() error {
			if want {
				w.Fullscreen()
			} else {
				w.UnFullscreen()
			}
			return nil
		}); err != nil {
			return current, err
		}
		return want, nil
	}

	openFn := func(nid, sharer string) error {
		if !validScreenShareID(nid) || !validScreenShareID(sharer) {
			return errors.New("无效的屏幕共享参数")
		}
		mu.Lock()
		opening = true
		old := viewer
		oldNID := viewerNID
		viewer = nil
		viewerNID = ""
		mu.Unlock()
		if old != nil {
			old.Close()
			leaveViewer(oldNID)
		}
		viewerURL := "/?viewer=screen-share&nid=" + url.QueryEscape(nid) + "&sharer=" + url.QueryEscape(sharer)
		var created *application.WebviewWindow
		err := application.InvokeSyncWithError(func() error {
			w := app.Window.NewWithOptions(application.WebviewWindowOptions{
				Name:             "screen-share-viewer",
				Title:            "Snet 屏幕共享",
				Width:            720,
				Height:           900,
				MinWidth:         360,
				MinHeight:        320,
				URL:              viewerURL,
				BackgroundColour: application.NewRGB(0, 0, 0),
				Mac: application.MacWindow{
					TitleBar:   application.MacTitleBarHiddenInset,
					Appearance: application.NSAppearanceNameDarkAqua,
				},
			})
			if w == nil {
				return fmt.Errorf("创建观看窗口失败")
			}
			w.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
				mu.Lock()
				if viewer == w {
					viewer = nil
					viewerNID = ""
				}
				mu.Unlock()
				closeNID := nid
				go leaveViewer(closeNID)
				mu.Lock()
				replacing := opening
				mu.Unlock()
				if !replacing {
					go func() {
						time.Sleep(120 * time.Millisecond)
						application.InvokeSync(func() {
							if mainWindow != nil {
								showWindow(mainWindow)
							}
						})
					}()
				}
			})
			created = w
			return nil
		})
		if err != nil {
			return err
		}
		mu.Lock()
		viewer = created
		viewerNID = nid
		opening = false
		mu.Unlock()
		created.Show()
		created.Focus()
		if runtime.GOOS == "darwin" {
			go func() {
				for attempt := 0; attempt < 30; attempt++ {
					installed := false
					application.InvokeSync(func() {
						if native := created.NativeWindow(); native != nil {
							installMacViewerDragRegion(native)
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

	screenShareHandlerMu.Lock()
	screenShareOpenFn = openFn
	screenShareCloseFn = closeViewer
	screenShareFullscreenGetFn = getFullscreen
	screenShareFullscreenSetFn = setFullscreen
	screenShareHandlerMu.Unlock()
}
