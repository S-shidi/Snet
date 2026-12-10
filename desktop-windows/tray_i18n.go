package main

import (
	"os"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/application"
)

var (
	trayLang      = "zh-CN"
	trayLangDirty bool
)

type trayMenuItems struct {
	status     *application.MenuItem
	allowRelay *application.MenuItem
	routeMenu  *application.MenuItem
	open       *application.MenuItem
	quit       *application.MenuItem
}

var trayItems trayMenuItems

func resolveTrayLanguage(pref string) string {
	switch pref {
	case "zh-CN", "zh-TW", "en":
		return pref
	}
	loc := strings.ToLower(os.Getenv("LC_ALL") + " " + os.Getenv("LANG"))
	if strings.Contains(loc, "zh") {
		if strings.Contains(loc, "tw") || strings.Contains(loc, "hk") || strings.Contains(loc, "mo") || strings.Contains(loc, "hant") {
			return "zh-TW"
		}
		return "zh-CN"
	}
	if strings.Contains(loc, "en") {
		return "en"
	}
	return "zh-CN"
}

func setTrayLanguage(pref string) bool {
	next := resolveTrayLanguage(pref)
	if next == trayLang {
		return false
	}
	trayLang = next
	trayLangDirty = true
	return true
}

var trayMessages = map[string]map[string]string{
	"zh-CN": {
		"notConnected": "未连接", "allowRelay": "允许本设备作为中继网关", "subnetRoutes": "子网路由",
		"loading": "正在加载…", "openPanel": "打开控制面板", "quit": "退出 Snet", "noRoutes": "暂无子网路由",
		"disconnected": "已断开", "error": "异常", "connected": "已连接", "waitingPath": "等待路径", "starting": "启动中",
	},
	"zh-TW": {
		"notConnected": "未連線", "allowRelay": "允許本裝置作為中繼閘道器", "subnetRoutes": "子網路路由",
		"loading": "正在載入…", "openPanel": "開啟控制台", "quit": "結束 Snet", "noRoutes": "暫無子網路路由",
		"disconnected": "已中斷", "error": "異常", "connected": "已連線", "waitingPath": "等待路徑", "starting": "啟動中",
	},
	"en": {
		"notConnected": "Not connected", "allowRelay": "Allow this device as a relay gateway", "subnetRoutes": "Subnet routes",
		"loading": "Loading…", "openPanel": "Open dashboard", "quit": "Quit Snet", "noRoutes": "No subnet routes",
		"disconnected": "Disconnected", "error": "Error", "connected": "Connected", "waitingPath": "Waiting for path", "starting": "Starting",
	},
}

func trayT(key string) string {
	if m := trayMessages[trayLang]; m != nil {
		if v := m[key]; v != "" {
			return v
		}
	}
	return trayMessages["zh-CN"][key]
}

func applyTrayLanguage() {
	if trayItems.allowRelay != nil {
		trayItems.allowRelay.SetLabel(trayT("allowRelay"))
	}
	if trayItems.routeMenu != nil {
		trayItems.routeMenu.SetLabel(trayT("subnetRoutes"))
	}
	if trayItems.open != nil {
		trayItems.open.SetLabel(trayT("openPanel"))
	}
	if trayItems.quit != nil {
		trayItems.quit.SetLabel(trayT("quit"))
	}
}
