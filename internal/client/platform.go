package client

import (
	"os"
	"runtime"
	"strings"

	"github.com/S-shidi/snet/shared/buildinfo"
	"github.com/S-shidi/snet/shared/protocol"
)

const (
	// PlatformOpenWRT identifies OpenWrt-based hardware firmware. Firmware
	// builds inject it through buildinfo.Platform; a runtime check keeps
	// hand-built images working too.
	PlatformOpenWRT = "openwrt"

	// PlatformContainer identifies the Docker client when the image opts in
	// through SNET_RUNTIME=container. It is unused while the Docker client
	// keeps the host-side compose upgrade flow.
	PlatformContainer = "container"

	// UpdateKindOverlayProcd is the file-overlay updater used by the
	// WankeCloud firmware (procd-managed snetd).
	UpdateKindOverlayProcd = "overlay-procd"
)

// PlatformKind returns the platform used for update selection. Firmware
// builds carry an explicit value; otherwise OpenWrt is detected from the
// release marker so plain Linux servers and containers keep the docker
// compose upgrade flow.
func PlatformKind() string {
	if p := strings.TrimSpace(buildinfo.Platform); p != "" {
		return strings.ToLower(p)
	}
	if v := strings.TrimSpace(os.Getenv("SNET_RUNTIME")); v != "" {
		return strings.ToLower(v)
	}
	if runtime.GOOS == "linux" && isOpenWRTFirmware() {
		return PlatformOpenWRT
	}
	return runtime.GOOS
}

// ClientCapabilities returns the optional member interactions supported by
// this client build. The server stores and advertises these capabilities so
// peers can decide which member actions to show.
func ClientCapabilities() []string {
	if PlatformKind() == "android" {
		return []string{protocol.FileTransferCapability, protocol.FileTransferCapabilityV2, "screen-share"}
	}
	return []string{protocol.FileTransferCapability, protocol.FileTransferCapabilityV2}
}

// TargetKind returns the hardware target ID embedded at build time, e.g.
// "wankecloud-s805". It is empty on generic desktop/container builds.
func TargetKind() string {
	return strings.TrimSpace(buildinfo.Target)
}

// UpdateKind reports the installer strategy for this build. Only the
// WankeCloud overlay updater is implemented today; other targets return "".
func UpdateKind() string {
	if PlatformKind() == PlatformOpenWRT {
		return UpdateKindOverlayProcd
	}
	return ""
}

// FirmwareUpdateSupported reports whether snetd can install an overlay update
// on this device. It must be an OpenWrt firmware with the paths the updater
// replaces.
func FirmwareUpdateSupported() bool {
	if PlatformKind() != PlatformOpenWRT {
		return false
	}
	for _, p := range []string{"/usr/bin", "/www/snet", "/etc/init.d/snetd"} {
		if _, err := os.Stat(p); err != nil {
			return false
		}
	}
	return true
}

func isOpenWRTFirmware() bool {
	if _, err := os.Stat("/etc/openwrt_release"); err == nil {
		return true
	}
	// Minimal OpenWrt images can omit openwrt_release but still run procd and
	// the SNET init script.
	if _, err := os.Stat("/etc/rc.common"); err == nil {
		if _, err := os.Stat("/etc/init.d/snetd"); err == nil {
			return true
		}
	}
	return false
}
