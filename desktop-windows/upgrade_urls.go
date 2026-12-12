// SPDX-License-Identifier: BSD-3-Clause
package main

import (
	"fmt"
	"strings"
)

// stableAssetBases lists the Aliyun stable download roots in preference order.
// The OSS default endpoint works before ICP filing; dl.snet.ink is the CDN.
var stableAssetBases = []string{
	"https://snet-ink-dl.oss-cn-hangzhou.aliyuncs.com/stable",
	"https://dl.snet.ink/stable",
}

func winUpgradeCandidates(version string) []string {
	v := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(version), "v"), "V")
	out := make([]string, 0, len(stableAssetBases)+1)
	for _, base := range stableAssetBases {
		out = append(out, strings.TrimRight(base, "/")+"/Snet-latest-win.exe")
	}
	if v != "" {
		out = append(out, fmt.Sprintf("https://github.com/S-shidi/Snet/releases/download/v%s/Snet-Setup-v%s.exe", v, v))
	}
	return out
}
