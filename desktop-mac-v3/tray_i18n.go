package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/application"
)

var (
	trayLang      = "zh-CN"
	trayLangDirty bool
)

type trayMenuItems struct {
	status      *application.MenuItem
	deviceID    *application.MenuItem
	pending     *application.MenuItem
	allowRelay  *application.MenuItem
	routeMenu   *application.MenuItem
	ingressMenu *application.MenuItem
	join        *application.MenuItem
	manage      *application.MenuItem
	open        *application.MenuItem
	settings    *application.MenuItem
	about       *application.MenuItem
	more        *application.MenuItem
	quit        *application.MenuItem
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
		"notConnected": "未连接", "allowRelay": "允许本设备作为中继网关", "targetRoutes": "目标路由",
		"loading": "正在加载…", "publicAccess": "公网访问", "copyPublicURL": "点击复制公网地址", "openPanel": "打开控制面板", "quit": "退出 Snet", "noRoutes": "暂无目标路由",
		"disconnected": "已断开", "error": "异常", "connected": "已连接", "waitingPath": "等待路径", "starting": "启动中",
		"summaryConnected": "%s · %d 个网络已连接", "summaryConnecting": "%s · 正在连接",
		"summaryNotConnected": "%s · 未连接", "summaryErrors": "%s · %d 个网络异常",
		"deviceID": "设备 ID · %s", "copyDeviceID": "点击复制完整设备 ID", "pending": "待批准请求 (%d)", "join": "加入网络…",
		"manage": "管理网络…", "settings": "设置…", "about": "关于 Snet", "moreNetworks": "更多网络…",
		"quitConfirmTitle": "退出 Snet", "quitConfirmMessage": "退出将断开 %d 个在线网络，确定退出？",
		"cancel": "取消", "toggleFailed": "操作失败：%s",
	},
	"zh-TW": {
		"notConnected": "未連線", "allowRelay": "允許本裝置作為中繼閘道器", "targetRoutes": "目標路由",
		"loading": "正在載入…", "publicAccess": "公網存取", "copyPublicURL": "點擊複製公網位址", "openPanel": "開啟控制台", "quit": "結束 Snet", "noRoutes": "暫無目標路由",
		"disconnected": "已中斷", "error": "異常", "connected": "已連線", "waitingPath": "等待路徑", "starting": "啟動中",
		"summaryConnected": "%s · %d 個網路已連線", "summaryConnecting": "%s · 正在連線",
		"summaryNotConnected": "%s · 未連線", "summaryErrors": "%s · %d 個網路異常",
		"deviceID": "裝置 ID · %s", "copyDeviceID": "點擊複製完整裝置 ID", "pending": "待批准請求 (%d)", "join": "加入網路…",
		"manage": "管理網路…", "settings": "設定…", "about": "關於 Snet", "moreNetworks": "更多網路…",
		"quitConfirmTitle": "結束 Snet", "quitConfirmMessage": "結束將中斷 %d 個線上網路，確定結束？",
		"cancel": "取消", "toggleFailed": "操作失敗：%s",
	},
	"en": {
		"notConnected": "Not connected", "allowRelay": "Allow this device as a relay gateway", "targetRoutes": "Target routes",
		"loading": "Loading…", "publicAccess": "Public access", "copyPublicURL": "Click to copy public URL", "openPanel": "Open dashboard", "quit": "Quit Snet", "noRoutes": "No target routes",
		"disconnected": "Disconnected", "error": "Error", "connected": "Connected", "waitingPath": "Waiting for path", "starting": "Starting",
		"summaryConnected": "%s · %d networks connected", "summaryConnecting": "%s · connecting",
		"summaryNotConnected": "%s · not connected", "summaryErrors": "%s · %d network errors",
		"deviceID": "Device ID · %s", "copyDeviceID": "Click to copy full device ID", "pending": "Pending requests (%d)", "join": "Join network…",
		"manage": "Manage networks…", "settings": "Settings…", "about": "About Snet", "moreNetworks": "More networks…",
		"quitConfirmTitle": "Quit Snet", "quitConfirmMessage": "Quitting disconnects %d active network(s). Quit anyway?",
		"cancel": "Cancel", "toggleFailed": "Action failed: %s",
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

func trayTF(key string, args ...any) string {
	return fmt.Sprintf(trayT(key), args...)
}

func trayProduct(version string) string {
	v := strings.TrimSpace(version)
	if v == "" {
		return "Snet"
	}
	if !strings.HasPrefix(strings.ToLower(v), "v") {
		v = "v" + v
	}
	return "Snet " + v
}

func trayShortID(id string) string {
	id = strings.TrimSpace(id)
	if len(id) <= 16 {
		return id
	}
	return id[:16]
}

func applyTrayLanguage() {
	if trayItems.allowRelay != nil {
		trayItems.allowRelay.SetLabel(trayT("allowRelay"))
	}
	if trayItems.routeMenu != nil {
		trayItems.routeMenu.SetLabel(trayT("targetRoutes"))
	}
	if trayItems.ingressMenu != nil {
		trayItems.ingressMenu.SetLabel(trayT("publicAccess"))
	}
	if trayItems.open != nil {
		trayItems.open.SetLabel(trayT("openPanel"))
	}
	if trayItems.join != nil {
		trayItems.join.SetLabel(trayT("join"))
	}
	if trayItems.manage != nil {
		trayItems.manage.SetLabel(trayT("manage"))
	}
	if trayItems.settings != nil {
		trayItems.settings.SetLabel(trayT("settings"))
	}
	if trayItems.about != nil {
		trayItems.about.SetLabel(trayT("about"))
	}
	if trayItems.more != nil {
		trayItems.more.SetLabel(trayT("moreNetworks"))
	}
	if trayItems.quit != nil {
		trayItems.quit.SetLabel(trayT("quit"))
	}
}
