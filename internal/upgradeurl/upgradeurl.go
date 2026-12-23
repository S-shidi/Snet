// SPDX-License-Identifier: BSD-3-Clause
//
// Package upgradeurl centralises download URL construction for client
// updates. The dl.snet.ink CDN is the primary source, the Aliyun OSS default
// endpoint is the fallback, and GitHub releases remain the last-resort fallback.
package upgradeurl

import (
	"fmt"
	"strings"
)

// stableBases lists the stable download roots in preference order.
//
// dl.snet.ink is the primary HTTPS CDN endpoint; the OSS default endpoint is
// kept as a fallback in case the CDN domain is unavailable.
var stableBases = []string{
	"https://dl.snet.ink/stable",
	"https://snet-ink-dl.oss-cn-hangzhou.aliyuncs.com/stable",
}

const githubReleaseBase = "https://github.com/S-shidi/Snet/releases/download"

// StableBases returns the stable download roots in preference order.
func StableBases() []string {
	out := make([]string, len(stableBases))
	copy(out, stableBases)
	return out
}

// ManifestURLs returns the version.json URLs to probe, in order.
func ManifestURLs() []string {
	out := make([]string, 0, len(stableBases))
	for _, b := range stableBases {
		out = append(out, b+"/version.json")
	}
	return out
}

func normalizePlatform(platform string) string {
	return strings.ToLower(strings.TrimSpace(platform))
}

func normalizeVersion(version string) string {
	return strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(version), "v"), "V")
}

// StableFileName returns the canonical stable asset name for a platform.
func StableFileName(platform string) string {
	switch normalizePlatform(platform) {
	case "darwin":
		return "Snet-latest-mac.dmg"
	case "windows":
		return "Snet-latest-win.exe"
	case "android":
		return "Snet-latest-android.apk"
	case "openwrt":
		return "Snet-latest-wankecloud-overlay.tar.gz"
	}
	return ""
}

// GitHubFileName returns the release asset name used on GitHub for a platform.
func GitHubFileName(version, platform string) string {
	v := normalizeVersion(version)
	if v == "" {
		return ""
	}
	switch normalizePlatform(platform) {
	case "darwin":
		return fmt.Sprintf("Snet-v%s-mac.dmg", v)
	case "windows":
		return fmt.Sprintf("Snet-Setup-v%s.exe", v)
	case "android":
		return fmt.Sprintf("Snet-v%s-android.apk", v)
	case "openwrt":
		return fmt.Sprintf("Snet-v%s-wankecloud-overlay.tar.gz", v)
	}
	return ""
}

// GitHubURL returns the GitHub release asset URL for a platform, or "" if the
// platform is unknown.
func GitHubURL(version, platform string) string {
	name := GitHubFileName(version, platform)
	if name == "" {
		return ""
	}
	return fmt.Sprintf("%s/v%s/%s", githubReleaseBase, normalizeVersion(version), name)
}

// Candidates returns ordered download URLs: preferred first (when non-empty),
// then the stable mirrors, then the GitHub release asset. Duplicates are
// removed.
func Candidates(version, platform, preferred string) []string {
	out := make([]string, 0, len(stableBases)+2)
	seen := make(map[string]bool)
	add := func(u string) {
		u = strings.TrimSpace(u)
		if u == "" || seen[u] {
			return
		}
		seen[u] = true
		out = append(out, u)
	}

	add(preferred)
	if name := StableFileName(platform); name != "" {
		for _, base := range stableBases {
			add(strings.TrimRight(base, "/") + "/" + name)
		}
	}
	add(GitHubURL(version, platform))
	return out
}
