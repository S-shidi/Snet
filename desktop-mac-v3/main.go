// SPDX-License-Identifier: BSD-3-Clause
package main

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"
)

//go:embed all:frontend/dist
var assets embed.FS

//go:embed assets/tray.png
var trayIcon []byte

func main() {
	release, first := acquireSingleInstance()
	if !first {
		return
	}
	defer release()
	initLogging()
	log.Printf("Snet: starting")
	cleanupFileHelper, err := startFileHelper()
	if err != nil {
		log.Printf("Snet: file helper unavailable: %v", err)
	} else {
		defer cleanupFileHelper()
	}
	svc := &SnetService{}
	notificationService := notifications.New()
	app := application.New(application.Options{
		Services: []application.Service{
			application.NewService(notificationService),
		},
		Name:        "Snet",
		Description: "SNET macOS client",
		Assets: application.AssetOptions{
			Handler: newCtlProxy(svc, application.AssetFileServerFS(assets)),
		},
		Mac: application.MacOptions{
			ActivationPolicy: application.ActivationPolicyAccessory,
			ApplicationShouldTerminateAfterLastWindowClosed: false,
		},
	})
	app.RegisterService(application.NewService(svc))
	app.OnShutdown(func() {
		log.Printf("Snet: shutdown requested")
		svc.ShutdownDaemon()
	})

	window := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:            "Snet",
		Width:            560,
		Height:           800,
		MinWidth:         480,
		MinHeight:        600,
		Hidden:           false,
		URL:              "/",
		BackgroundColour: application.NewRGB(13, 16, 23),
		Mac: application.MacWindow{
			TitleBar:   application.MacTitleBarHiddenInset,
			Appearance: application.NSAppearanceNameDarkAqua,
		},
	})
	installScreenShareWindow(app, window)
	installSSHWindow(app, window)
	notifier := newDesktopNotifier(app, window, notificationService)
	notificationService.OnNotificationResponse(notifier.handleResponse)
	window.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		log.Printf("Snet: window closing, hiding instead")
		e.Cancel()
		window.EmitEvent("snet-window-hidden")
		window.Hide()
	})
	window.RegisterHook(events.Common.WindowHide, func(*application.WindowEvent) {
		window.EmitEvent("snet-window-hidden")
	})
	window.RegisterHook(events.Common.WindowMinimise, func(*application.WindowEvent) {
		window.EmitEvent("snet-window-hidden")
	})
	statusItem, allowRelayItem, networkItems, routeRoot, ingressRoot, menu := setupSystray(app, window, svc)
	var trayWatchOnce sync.Once
	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		log.Printf("Snet: application started")
		showWindow(window)
		go notifier.run()
		// Install the native title-bar drag handle once AppKit has created the
		// NSWindow. Dispatch from a goroutine so InvokeSync can never wait on
		// the main thread that is currently delivering this callback.
		go func() {
			for attempt := 0; attempt < 50; attempt++ {
				installed := false
				application.InvokeSync(func() {
					if native := window.NativeWindow(); native != nil {
						installMacDragRegion(native)
						installed = true
					}
				})
				if installed {
					log.Printf("Snet: native drag region installed")
					return
				}
				time.Sleep(50 * time.Millisecond)
			}
			log.Printf("Snet: native drag region not installed: no NSWindow")
		}()
		trayWatchOnce.Do(func() {
			go watchTrayStatus(statusItem, allowRelayItem, networkItems, routeRoot, ingressRoot, menu)
		})
	})

	log.Printf("Snet: starting snetd")
	if err := svc.StartDaemon(); err != nil {
		log.Printf("snetd: %v", err)
	}

	log.Printf("Snet: entering app.Run")
	if err := app.Run(); err != nil {
		log.Fatalf("Snet: app.Run failed: %v", err)
	}
	log.Printf("Snet: app.Run returned without error")
}

func initLogging() {
	f, err := os.OpenFile("/tmp/Snet-startup.log", os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	log.SetOutput(io.MultiWriter(os.Stderr, f))
}

func showWindow(window *application.WebviewWindow) {
	window.Show()
	window.Focus()
	_ = exec.Command("osascript", "-e", `tell application "System Events" to set frontmost of process "Snet" to true`).Run()
}

var (
	trayNetworksMu      sync.Mutex
	trayNetworkSnapshot []trayNetwork
	trayBusyNetworks    = map[string]bool{}
	trayCurrentDeviceID string
)

func setNetworkActive(nid string, active bool) error {
	path := "/ctl/leave"
	if active {
		path = "/ctl/rejoin"
	}
	token, err := readCtlToken()
	if err != nil {
		return err
	}
	body, _ := json.Marshal(map[string]string{"nid": nid})
	req, err := http.NewRequest(http.MethodPost, "http://"+ctlAddr+path, strings.NewReader(string(body)))
	if err != nil {
		return err
	}
	req.Header.Set("X-Ctl-Token", token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(resp.Body)
		msg := strings.TrimSpace(string(b))
		if msg == "" {
			msg = resp.Status
		}
		return fmt.Errorf("%s", msg)
	}
	return nil
}

func toggleTrayNetwork(idx int, want bool, item *application.MenuItem, menu *application.Menu) {
	trayNetworksMu.Lock()
	if idx >= len(trayNetworkSnapshot) {
		trayNetworksMu.Unlock()
		return
	}
	n := trayNetworkSnapshot[idx]
	if trayBusyNetworks[n.NID] || n.Active == want {
		trayNetworksMu.Unlock()
		return
	}
	trayBusyNetworks[n.NID] = true
	trayNetworksMu.Unlock()
	go func() {
		err := setNetworkActive(n.NID, want)
		trayNetworksMu.Lock()
		delete(trayBusyNetworks, n.NID)
		trayNetworksMu.Unlock()
		if err != nil {
			log.Printf("tray network %s active=%v: %v", n.NID, want, err)
		}
	}()
}

func activeNetworkCount() int {
	trayNetworksMu.Lock()
	defer trayNetworksMu.Unlock()
	n := 0
	for _, network := range trayNetworkSnapshot {
		if network.Active {
			n++
		}
	}
	return n
}

func confirmQuit(app *application.App, window *application.WebviewWindow, svc *SnetService) {
	n := activeNetworkCount()
	if n == 0 {
		svc.ShutdownDaemon()
		app.Quit()
		return
	}
	dlg := app.Dialog.Question().
		SetTitle(trayT("quitConfirmTitle")).
		SetMessage(trayTF("quitConfirmMessage", n)).
		AttachToWindow(window)
	dlg.AddButton(trayT("quit")).SetAsDefault().OnClick(func() {
		svc.ShutdownDaemon()
		app.Quit()
	})
	dlg.AddButton(trayT("cancel")).SetAsCancel()
	dlg.Show()
}

var (
	trayRelayAllow bool
)

func setupSystray(app *application.App, window *application.WebviewWindow, svc *SnetService) (*application.MenuItem, *application.MenuItem, []*application.MenuItem, *application.Menu, *application.Menu, *application.Menu) {
	tray := app.SystemTray.New()
	if len(trayIcon) == 0 {
		log.Printf("Snet: tray icon is empty; continuing without template icon")
	} else {
		tray.SetTemplateIcon(trayIcon)
	}
	tray.SetTooltip("Snet")
	var trayClickMu sync.Mutex
	var trayClickTimer *time.Timer
	var trayLastClick time.Time
	tray.OnClick(func() {
		trayClickMu.Lock()
		now := time.Now()
		if !trayLastClick.IsZero() && now.Sub(trayLastClick) < 500*time.Millisecond {
			trayLastClick = time.Time{}
			if trayClickTimer != nil {
				trayClickTimer.Stop()
				trayClickTimer = nil
			}
			trayClickMu.Unlock()
			showWindow(window)
			return
		}
		trayLastClick = now
		if trayClickTimer != nil {
			trayClickMu.Unlock()
			return
		}
		trayClickTimer = time.AfterFunc(500*time.Millisecond, func() {
			application.InvokeSync(func() { tray.OpenMenu() })
			trayClickMu.Lock()
			trayClickTimer = nil
			trayLastClick = time.Time{}
			trayClickMu.Unlock()
		})
		trayClickMu.Unlock()
	})
	tray.OnRightClick(func() { tray.OpenMenu() })
	tray.OnDoubleClick(func() {
		trayClickMu.Lock()
		trayLastClick = time.Time{}
		if trayClickTimer != nil {
			trayClickTimer.Stop()
			trayClickTimer = nil
		}
		trayClickMu.Unlock()
		showWindow(window)
	})

	menu := app.NewMenu()
	statusItem := menu.Add(trayT("notConnected")).SetBitmap(windowIcon())

	deviceItem := menu.Add(trayTF("deviceID", "-")).SetBitmap(idIcon())
	deviceItem.OnClick(func(*application.Context) {
		trayNetworksMu.Lock()
		id := trayCurrentDeviceID
		trayNetworksMu.Unlock()
		if id != "" && !copyTrayText(app, id) {
			log.Printf("tray: copy device id failed")
		}
	})
	menu.AddSeparator()

	const maxTrayNetworks = 16
	networkItems := make([]*application.MenuItem, 0, maxTrayNetworks)
	for i := 0; i < maxTrayNetworks; i++ {
		idx := i
		var item *application.MenuItem
		item = menu.Add("").SetBitmap(dotIcon(color.RGBA{R: 239, G: 68, B: 68, A: 255})).SetHidden(true)
		item.OnClick(func(*application.Context) {
			trayNetworksMu.Lock()
			active := idx < len(trayNetworkSnapshot) && trayNetworkSnapshot[idx].Active
			trayNetworksMu.Unlock()
			toggleTrayNetwork(idx, !active, item, menu)
		})
		networkItems = append(networkItems, item)
	}
	menu.AddSeparator()
	routeRoot := menu.AddSubmenu(trayT("targetRoutes"))
	routeMenuItem := menu.FindByLabel(trayT("targetRoutes"))
	if routeMenuItem != nil {
		routeMenuItem.SetBitmap(subnetIcon())
	}
	routeRoot.Add(trayT("loading")).SetEnabled(false).SetBitmap(blankIcon())
	ingressRoot := menu.AddSubmenu(trayT("publicAccess"))
	ingressMenuItem := menu.FindByLabel(trayT("publicAccess"))
	if ingressMenuItem == nil {
		ingressMenuItem = menu.ItemAt(3 + maxTrayNetworks + 2)
	}
	if ingressMenuItem != nil {
		ingressMenuItem.SetBitmap(globeIcon()).SetHidden(true)
	}
	ingressRoot.Add(trayT("loading")).SetEnabled(false)
	menu.AddSeparator()

	allowRelayItem := menu.Add(trayT("allowRelay")).SetBitmap(relayCheckIcon(trayRelayAllow))
	allowRelayItem.OnClick(func(*application.Context) {
		next := !trayRelayAllow
		if err := setRelayOptions(next, true); err != nil {
			log.Printf("tray relay options: %v", err)
			return
		}
		trayRelayAllow = next
		allowRelayItem.SetBitmap(relayCheckIcon(trayRelayAllow))
	})
	openItem := menu.Add(trayT("openPanel")).SetBitmap(windowIcon())
	openItem.OnClick(func(*application.Context) { showWindow(window) })

	menu.AddSeparator()
	quitItem := menu.Add(trayT("quit")).SetBitmap(quitIcon())
	quitItem.OnClick(func(*application.Context) { confirmQuit(app, window, svc) })

	tray.SetMenu(menu)
	trayItems = trayMenuItems{
		status: statusItem, deviceID: deviceItem,
		allowRelay: allowRelayItem, routeMenu: routeMenuItem,
		ingressMenu: ingressMenuItem, open: openItem, quit: quitItem,
	}
	return statusItem, allowRelayItem, networkItems, routeRoot, ingressRoot, menu
}

func blankIcon() []byte {
	return makeIcon(func(*image.RGBA) {})
}

func copyTrayText(app *application.App, text string) bool {
	text = strings.TrimSpace(text)
	if text == "" {
		return false
	}
	if app != nil && app.Clipboard != nil && app.Clipboard.SetText(text) {
		return true
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("pbcopy")
	case "windows":
		cmd = exec.Command("cmd", "/c", "clip")
	default:
		return false
	}
	cmd.Stdin = strings.NewReader(text)
	return cmd.Run() == nil
}

func relayCheckIcon(on bool) []byte {
	if !on {
		return dotIcon(color.RGBA{R: 105, G: 118, B: 140, A: 255})
	}
	ink := color.RGBA{R: 52, G: 211, B: 153, A: 255}
	return makeIcon(func(img *image.RGBA) {
		drawThickLine(img, 3, 8, 6, 11, ink)
		drawThickLine(img, 6, 11, 13, 4, ink)
	})
}

func makeIcon(draw func(*image.RGBA)) []byte {
	const size = 16
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	draw(img)
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

func setPixel(img *image.RGBA, x, y int, c color.RGBA) {
	if x >= 0 && x < 16 && y >= 0 && y < 16 {
		img.SetRGBA(x, y, c)
	}
}

func drawLine(img *image.RGBA, x0, y0, x1, y1 int, c color.RGBA) {
	dx, dy := x1-x0, y1-y0
	if dx < 0 {
		dx = -dx
	}
	if dy < 0 {
		dy = -dy
	}
	sx, sy := 1, 1
	if x0 > x1 {
		sx = -1
	}
	if y0 > y1 {
		sy = -1
	}
	err := dx - dy
	for {
		setPixel(img, x0, y0, c)
		if x0 == x1 && y0 == y1 {
			break
		}
		e2 := 2 * err
		if e2 > -dy {
			err -= dy
			x0 += sx
		}
		if e2 < dx {
			err += dx
			y0 += sy
		}
	}
}

func drawThickLine(img *image.RGBA, x0, y0, x1, y1 int, c color.RGBA) {
	for _, d := range [][2]int{{0, 0}, {-1, 0}, {1, 0}, {0, -1}, {0, 1}} {
		drawLine(img, x0+d[0], y0+d[1], x1+d[0], y1+d[1], c)
	}
}

func dotIcon(c color.RGBA) []byte {
	return makeIcon(func(img *image.RGBA) {
		for y := 0; y < 16; y++ {
			for x := 0; x < 16; x++ {
				dx, dy := float64(x)-7.5, float64(y)-7.5
				if dx*dx+dy*dy <= 5.5*5.5 {
					setPixel(img, x, y, c)
				}
			}
		}
	})
}

func subnetIcon() []byte {
	ink := color.RGBA{R: 0, G: 0, B: 0, A: 255}
	return makeIcon(func(img *image.RGBA) {
		for _, p := range [][2]int{{3, 8}, {12, 3}, {12, 13}} {
			for y := p[1] - 1; y <= p[1]+1; y++ {
				for x := p[0] - 1; x <= p[0]+1; x++ {
					setPixel(img, x, y, ink)
				}
			}
		}
		drawLine(img, 4, 8, 11, 4, ink)
		drawLine(img, 4, 8, 11, 12, ink)
	})
}

func routeStateIcon(route trayRoute) []byte {
	if route.Active && route.Enabled {
		return routeIcon()
	}
	return routeCrossIcon()
}

func routeCrossIcon() []byte {
	ink := color.RGBA{R: 0, G: 0, B: 0, A: 255}
	return makeIcon(func(img *image.RGBA) {
		drawLine(img, 4, 4, 11, 11, ink)
		drawLine(img, 11, 4, 4, 11, ink)
	})
}

func routeIcon() []byte {
	ink := color.RGBA{R: 0, G: 0, B: 0, A: 255}
	return makeIcon(func(img *image.RGBA) {
		drawLine(img, 3, 8, 12, 8, ink)
		drawLine(img, 9, 5, 12, 8, ink)
		drawLine(img, 9, 11, 12, 8, ink)
	})
}

func windowIcon() []byte {
	ink := color.RGBA{R: 0, G: 0, B: 0, A: 255}
	return makeIcon(func(img *image.RGBA) {
		drawLine(img, 3, 4, 12, 4, ink)
		drawLine(img, 3, 12, 12, 12, ink)
		drawLine(img, 3, 4, 3, 12, ink)
		drawLine(img, 12, 4, 12, 12, ink)
		drawLine(img, 3, 7, 12, 7, ink)
	})
}

func idIcon() []byte {
	ink := color.RGBA{R: 0, G: 0, B: 0, A: 255}
	return makeIcon(func(img *image.RGBA) {
		drawLine(img, 2, 4, 13, 4, ink)
		drawLine(img, 2, 4, 2, 12, ink)
		drawLine(img, 13, 4, 13, 12, ink)
		drawLine(img, 2, 12, 13, 12, ink)
		drawLine(img, 5, 7, 10, 7, ink)
		drawLine(img, 5, 10, 8, 10, ink)
	})
}

func globeIcon() []byte {
	ink := color.RGBA{R: 0, G: 0, B: 0, A: 255}
	return makeIcon(func(img *image.RGBA) {
		drawLine(img, 3, 13, 11, 5, ink)
		drawLine(img, 7, 4, 12, 4, ink)
		drawLine(img, 12, 4, 12, 9, ink)
	})
}

func quitIcon() []byte {
	ink := color.RGBA{R: 239, G: 68, B: 68, A: 255}
	return makeIcon(func(img *image.RGBA) {
		drawLine(img, 4, 4, 11, 11, ink)
		drawLine(img, 11, 4, 4, 11, ink)
	})
}

type trayStatusResponse struct {
	Networks []struct {
		NetworkID   string `json:"networkId"`
		NodeID      string `json:"nodeId"`
		Name        string `json:"name"`
		IP          string `json:"ip"`
		Active      bool   `json:"active"`
		Interface   string `json:"interface"`
		ServerState string `json:"serverState"`
		State       string `json:"state"`
		Owner       bool   `json:"owner"`
		JoinedAt    string `json:"joinedAt"`
		PeerStats   map[string]struct {
			RxBytes int64 `json:"RxBytes"`
			TxBytes int64 `json:"TxBytes"`
		} `json:"peerStats"`
		RelayPath *struct {
			Ready       bool   `json:"ready"`
			DirectReady int    `json:"directReady"`
			RelayReady  int    `json:"relayReady"`
			PublicIP    string `json:"publicIP"`
			NATType     string `json:"natType"`
		} `json:"relayPath"`
	} `json:"networks"`
	AllowRelay   bool   `json:"allowRelay"`
	UseRelay     bool   `json:"useRelay"`
	Language     string `json:"language"`
	Version      string `json:"version"`
	DeviceID     string `json:"deviceId"`
	PendingJoins []struct {
		PendingID string `json:"pendingId"`
		NetworkID string `json:"networkId"`
		Status    string `json:"status"`
		Err       string `json:"error"`
	} `json:"pendingJoins"`
}

type trayRoute struct {
	Key     string // CIDR or "domain:<host>" route rule key
	Label   string
	Enabled bool
	Active  bool
}

type trayIngress struct {
	Domain    string
	Scheme    string
	Port      int
	Status    string
	LastError string
	Enabled   bool
}

type trayNetwork struct {
	NID      string
	NodeID   string
	Name     string
	IP       string
	Status   string
	Active   bool
	Online   bool
	Owner    bool
	JoinedAt string
	Color    color.RGBA
	Routes   []trayRoute
	Ingress  []trayIngress
}

type trayStatus struct {
	Label        string
	Color        color.RGBA
	AllowRelay   bool
	Version      string
	DeviceID     string
	PendingCount int
	Active       int
	Online       int
	Errors       int
	Networks     []trayNetwork
}

func queryTrayStatus() trayStatus {
	red := color.RGBA{R: 239, G: 68, B: 68, A: 255}
	yellow := color.RGBA{R: 217, G: 161, B: 58, A: 255}
	green := color.RGBA{R: 52, G: 199, B: 123, A: 255}
	gray := color.RGBA{R: 105, G: 118, B: 140, A: 255}
	empty := trayStatus{Label: trayT("notConnected"), Color: red}
	token, err := readCtlToken()
	if err != nil {
		return empty
	}
	req, err := http.NewRequest(http.MethodGet, "http://"+ctlAddr+"/ctl/status", nil)
	if err != nil {
		return empty
	}
	req.Header.Set("X-Ctl-Token", token)
	resp, err := (&http.Client{Timeout: 3 * time.Second}).Do(req)
	if err != nil {
		return empty
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return empty
	}
	var st trayStatusResponse
	if err := json.NewDecoder(resp.Body).Decode(&st); err != nil {
		return empty
	}
	setTrayLanguage(st.Language)
	out := empty
	out.AllowRelay = st.AllowRelay
	out.Version = st.Version
	out.DeviceID = st.DeviceID
	for _, p := range st.PendingJoins {
		if p.Status != "denied" {
			out.PendingCount++
		}
	}
	for _, n := range st.Networks {
		if n.ServerState == "gone" {
			continue
		}
		name := n.Name
		if name == "" {
			name = n.NetworkID
		}
		hasTraffic := false
		for _, ps := range n.PeerStats {
			if ps.RxBytes > 0 || ps.TxBytes > 0 {
				hasTraffic = true
				break
			}
		}
		online := n.Active && n.State != "error" && n.Interface != "" && n.RelayPath != nil &&
			(n.RelayPath.Ready || n.RelayPath.DirectReady > 0 || n.RelayPath.RelayReady > 0 || hasTraffic)
		status := trayT("disconnected")
		statusColor := gray
		switch {
		case !n.Active:
		case n.State == "error":
			status = trayT("error")
			statusColor = red
		case online:
			status = trayT("connected")
			statusColor = green
		case n.Interface != "":
			status = trayT("waitingPath")
			statusColor = yellow
		case n.State == "active":
			status = trayT("starting")
			statusColor = yellow
		}
		ip := n.IP
		if ip == "" {
			ip = "-"
		}
		routes := queryTrayRoutes(token, n.NetworkID)
		ingress := queryTrayIngress(token, n.NetworkID, n.NodeID, st.DeviceID)
		out.Networks = append(out.Networks, trayNetwork{
			NID: n.NetworkID, NodeID: n.NodeID, Name: name, IP: ip,
			Active: n.Active, Status: status, Online: online,
			Owner: n.Owner, JoinedAt: n.JoinedAt, Color: statusColor,
			Routes: routes, Ingress: ingress,
		})
		if n.Active {
			out.Active++
		}
		if online {
			out.Online++
		}
		if n.State == "error" {
			out.Errors++
		}
	}
	sort.SliceStable(out.Networks, func(i, j int) bool {
		a, b := out.Networks[i], out.Networks[j]
		if a.Owner != b.Owner {
			return a.Owner
		}
		if a.JoinedAt != b.JoinedAt {
			if a.JoinedAt == "" {
				return false
			}
			if b.JoinedAt == "" {
				return true
			}
			return a.JoinedAt < b.JoinedAt
		}
		return a.Name < b.Name
	})
	v := trayProduct(st.Version)
	switch {
	case len(out.Networks) == 0:
		out.Label = trayTF("summaryNotConnected", v)
		out.Color = red
	case out.Errors > 0:
		out.Label = trayTF("summaryErrors", v, out.Errors)
		out.Color = red
	case out.Online > 0:
		out.Label = trayTF("summaryConnected", v, out.Online)
		out.Color = green
	case out.Active > 0:
		out.Label = trayTF("summaryConnecting", v)
		out.Color = yellow
	default:
		out.Label = trayTF("summaryNotConnected", v)
		out.Color = gray
	}
	return out
}

func queryTrayRoutes(token, nid string) []trayRoute {
	req, err := http.NewRequest(http.MethodGet, "http://"+ctlAddr+"/ctl/peers?nid="+url.QueryEscape(nid), nil)
	if err != nil {
		return nil
	}
	req.Header.Set("X-Ctl-Token", token)
	resp, err := (&http.Client{Timeout: 3 * time.Second}).Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	var peers struct {
		Routes []trayRouteWire `json:"routes"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&peers); err != nil {
		return nil
	}
	return parseTrayRoutes(peers.Routes)
}

type trayRouteWire struct {
	CIDR    string `json:"cidr"`
	Domain  string `json:"domain"`
	Status  string `json:"status"`
	Enabled *bool  `json:"enabled"`
}

func parseTrayRoutes(in []trayRouteWire) []trayRoute {
	out := make([]trayRoute, 0, len(in))
	seen := make(map[string]struct{}, len(in))
	for _, r := range in {
		key := strings.TrimSpace(r.CIDR)
		label := key
		if domain := strings.ToLower(strings.TrimSpace(r.Domain)); domain != "" {
			key = "domain:" + domain
			label = domain
		}
		if key == "" || label == "" {
			continue
		}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		enabled := true
		if r.Enabled != nil {
			enabled = *r.Enabled
		}
		out = append(out, trayRoute{Key: key, Label: label, Enabled: enabled, Active: r.Status == "active"})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Label < out[j].Label })
	return out
}

var (
	trayIngressMu    sync.Mutex
	trayIngressCache = map[string]trayIngressCacheEntry{}
)

type trayIngressCacheEntry struct {
	at     time.Time
	routes []trayIngress
}

func queryTrayIngress(token, nid, nodeID, deviceID string) []trayIngress {
	trayIngressMu.Lock()
	if entry, ok := trayIngressCache[nid]; ok && time.Since(entry.at) < 20*time.Second {
		out := append([]trayIngress(nil), entry.routes...)
		trayIngressMu.Unlock()
		return out
	}
	trayIngressMu.Unlock()

	req, err := http.NewRequest(http.MethodGet, "http://"+ctlAddr+"/ctl/ingress?nid="+url.QueryEscape(nid), nil)
	if err != nil {
		return nil
	}
	req.Header.Set("X-Ctl-Token", token)
	resp, err := (&http.Client{Timeout: 3 * time.Second}).Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	var routes []struct {
		TargetNodeID   string `json:"targetNodeId"`
		TargetDeviceID string `json:"targetDeviceId"`
		Domain         string `json:"domain"`
		Scheme         string `json:"scheme"`
		Port           int    `json:"port"`
		Enabled        bool   `json:"enabled"`
		Status         string `json:"status"`
		LastError      string `json:"lastError"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&routes); err != nil {
		return nil
	}
	out := make([]trayIngress, 0, len(routes))
	for _, r := range routes {
		if r.Domain == "" || r.Port <= 0 {
			continue
		}
		if deviceID != "" && r.TargetDeviceID == deviceID || nodeID != "" && r.TargetNodeID == nodeID {
			scheme := strings.TrimSpace(r.Scheme)
			if scheme == "" {
				scheme = "http"
			}
			out = append(out, trayIngress{
				Domain: r.Domain, Scheme: scheme, Port: r.Port,
				Status: r.Status, LastError: r.LastError, Enabled: r.Enabled,
			})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Domain < out[j].Domain })
	trayIngressMu.Lock()
	trayIngressCache[nid] = trayIngressCacheEntry{at: time.Now(), routes: append([]trayIngress(nil), out...)}
	trayIngressMu.Unlock()
	return out
}

func updateTrayNetworkItems(items []*application.MenuItem, networks []trayNetwork) {
	for i, item := range items {
		if i >= len(networks) {
			item.SetHidden(true)
			continue
		}
		network := networks[i]
		label := network.Name + " · " + network.IP
		if network.IP == "-" {
			label = network.Name
		}
		tooltip := network.Status
		item.SetLabel(label).SetBitmap(dotIcon(network.Color)).SetTooltip(tooltip).SetHidden(false)
	}
}

func updateTrayMenu(menu *application.Menu) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("tray menu update: %v", r)
		}
	}()
	menu.Update()
}

func rebuildTrayRoutes(root *application.Menu, networks []trayNetwork) {
	root.Clear()
	total := 0
	for _, network := range networks {
		if len(network.Routes) == 0 {
			continue
		}
		if total > 0 {
			root.AddSeparator()
		}
		total++
		root.Add(network.Name).SetEnabled(false)
		for _, route := range network.Routes {
			route := route
			nid := network.NID
			item := root.AddCheckbox(route.Label, route.Enabled).SetBitmap(routeStateIcon(route))
			item.OnClick(func(ctx *application.Context) {
				checked := ctx.IsChecked()
				go func() {
					if err := setRouteEnabled(nid, route.Key, checked); err != nil {
						log.Printf("tray route %s/%s: %v", nid, route.Key, err)
					}
				}()
			})
		}
	}
	if total == 0 {
		root.Add(trayT("noRoutes")).SetEnabled(false).SetBitmap(subnetIcon())
	}
}

func rebuildTrayIngress(root *application.Menu, menuItem *application.MenuItem, networks []trayNetwork) {
	root.Clear()
	total := 0
	for _, network := range networks {
		if len(network.Ingress) == 0 {
			continue
		}
		if total > 0 {
			root.AddSeparator()
		}
		total++
		root.Add(network.Name).SetEnabled(false)
		for _, ing := range network.Ingress {
			publicURL := "https://" + ing.Domain
			upstream := ing.Scheme + "://127.0.0.1:" + fmt.Sprint(ing.Port)
			label := publicURL + " → " + upstream
			item := root.Add(label)
			item.SetTooltip(trayT("copyPublicURL"))
			item.OnClick(func(*application.Context) {
				if !copyTrayText(nil, publicURL) {
					log.Printf("tray: copy public url failed")
				}
			})
		}
	}
	if menuItem != nil {
		menuItem.SetHidden(total == 0)
	}
}

func watchTrayStatus(statusItem, allowRelayItem *application.MenuItem, networkItems []*application.MenuItem, routeRoot, ingressRoot, menu *application.Menu) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	lastRoutes := "\x00"
	lastIngress := "\x00"
	lastNetworkState := "\x00"
	for {
		langChanged := trayLangDirty
		trayLangDirty = false
		st := queryTrayStatus()
		trayNetworksMu.Lock()
		trayNetworkSnapshot = append([]trayNetwork(nil), st.Networks...)
		trayCurrentDeviceID = st.DeviceID
		trayNetworksMu.Unlock()
		sig := trayRouteSignature(st.Networks)
		ingressSig := trayIngressSignature(st.Networks)
		netSig := trayNetworkSignature(st.Networks)
		changed := false
		application.InvokeSync(func() {
			if langChanged {
				applyTrayLanguage()
				lastRoutes = "\x00"
				lastIngress = "\x00"
				lastNetworkState = "\x00"
			}
			statusItem.SetLabel(st.Label)
			statusItem.SetHidden(false)
			if trayItems.deviceID != nil {
				trayItems.deviceID.SetLabel(trayTF("deviceID", trayShortID(st.DeviceID)))
				trayItems.deviceID.SetTooltip(trayT("copyDeviceID"))
			}
			trayRelayAllow = st.AllowRelay
			allowRelayItem.SetBitmap(relayCheckIcon(st.AllowRelay))
			if netSig != lastNetworkState {
				updateTrayNetworkItems(networkItems, st.Networks)
				lastNetworkState = netSig
				changed = true
			}
			if sig != lastRoutes {
				rebuildTrayRoutes(routeRoot, st.Networks)
				lastRoutes = sig
				changed = true
			}
			if ingressSig != lastIngress {
				rebuildTrayIngress(ingressRoot, trayItems.ingressMenu, st.Networks)
				lastIngress = ingressSig
				changed = true
			}
		})
		if changed {
			updateTrayMenu(menu)
		}
		<-ticker.C
	}
}

func trayIngressSignature(networks []trayNetwork) string {
	var b strings.Builder
	for _, n := range networks {
		b.WriteString(n.NID)
		b.WriteByte(':')
		for _, r := range n.Ingress {
			b.WriteString(r.Domain)
			b.WriteByte(':')
			b.WriteString(r.Scheme)
			b.WriteByte(':')
			fmt.Fprint(&b, r.Port)
			b.WriteByte(':')
			b.WriteString(r.Status)
			if r.Enabled {
				b.WriteByte('+')
			} else {
				b.WriteByte('-')
			}
			b.WriteByte(',')
		}
		b.WriteByte(';')
	}
	return b.String()
}

func trayNetworkSignature(networks []trayNetwork) string {
	var b strings.Builder
	for _, n := range networks {
		b.WriteString(n.NID)
		b.WriteByte(':')
		b.WriteString(n.Name)
		b.WriteByte(':')
		b.WriteString(n.Status)
		b.WriteByte(':')
		b.WriteString(n.IP)
		b.WriteByte(';')
	}
	return b.String()
}

func trayRouteSignature(networks []trayNetwork) string {
	var b strings.Builder
	for _, n := range networks {
		b.WriteString(n.NID)
		b.WriteByte(':')
		for _, r := range n.Routes {
			b.WriteString(r.Key)
			b.WriteByte('=')
			b.WriteString(r.Label)
			if r.Active {
				b.WriteByte('a')
			} else {
				b.WriteByte('i')
			}
			if r.Enabled {
				b.WriteString("+")
			} else {
				b.WriteString("-")
			}
			b.WriteByte(',')
		}
		b.WriteByte(';')
	}
	return b.String()
}
