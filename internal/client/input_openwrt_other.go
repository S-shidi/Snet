//go:build !linux || android

package client

func applyOpenWRTInputRules(entries []openWRTInputRule) error { return nil }
