package client

import (
	"testing"

	"github.com/S-shidi/snet/shared/buildinfo"
)

func TestPlatformKindBuildOverride(t *testing.T) {
	oldPlatform, oldTarget := buildinfo.Platform, buildinfo.Target
	t.Cleanup(func() {
		buildinfo.Platform = oldPlatform
		buildinfo.Target = oldTarget
	})

	buildinfo.Platform = "openwrt"
	buildinfo.Target = "wankecloud-s805"

	if got := PlatformKind(); got != PlatformOpenWRT {
		t.Fatalf("PlatformKind() = %q, want %q", got, PlatformOpenWRT)
	}
	if got := TargetKind(); got != "wankecloud-s805" {
		t.Fatalf("TargetKind() = %q", got)
	}
	if got := UpdateKind(); got != UpdateKindOverlayProcd {
		t.Fatalf("UpdateKind() = %q, want %q", got, UpdateKindOverlayProcd)
	}
	if !UpgradeSupportedForPlatform(PlatformOpenWRT) {
		t.Fatal("openwrt must support in-app upgrade")
	}
	if UpgradeSupportedForPlatform("linux") {
		t.Fatal("plain linux must keep the docker compose flow")
	}
}
