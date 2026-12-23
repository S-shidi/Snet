// SPDX-License-Identifier: BSD-3-Clause
package upgradeurl

import (
	"reflect"
	"testing"
)

func TestCandidatesOrder(t *testing.T) {
	got := Candidates("1.4.10", "windows", "")
	want := []string{
		"https://dl.snet.ink/stable/Snet-latest-win.exe",
		"https://snet-ink-dl.oss-cn-hangzhou.aliyuncs.com/stable/Snet-latest-win.exe",
		"https://github.com/S-shidi/Snet/releases/download/v1.4.10/Snet-Setup-v1.4.10.exe",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Candidates = %#v, want %#v", got, want)
	}
}

func TestCandidatesPreferredNoDuplicates(t *testing.T) {
	pref := "https://dl.snet.ink/stable/Snet-latest-mac.dmg"
	got := Candidates("v1.4.10", "darwin", pref)
	want := []string{
		pref,
		"https://snet-ink-dl.oss-cn-hangzhou.aliyuncs.com/stable/Snet-latest-mac.dmg",
		"https://github.com/S-shidi/Snet/releases/download/v1.4.10/Snet-v1.4.10-mac.dmg",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Candidates = %#v, want %#v", got, want)
	}
}

func TestStableFileName(t *testing.T) {
	cases := map[string]string{
		"darwin":  "Snet-latest-mac.dmg",
		"windows": "Snet-latest-win.exe",
		"android": "Snet-latest-android.apk",
		"unknown": "",
	}
	for platform, want := range cases {
		if got := StableFileName(platform); got != want {
			t.Errorf("StableFileName(%q) = %q, want %q", platform, got, want)
		}
	}
}
