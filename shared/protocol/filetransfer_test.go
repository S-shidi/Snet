package protocol

import (
	"strings"
	"testing"
)

func TestSanitizeAndValidateFileTransferName(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"../../etc/passwd", "passwd"},
		{"..\\..\\evil.txt", "evil.txt"},
		{"  report.  ", "report"},
		{"CON.txt", "_CON.txt"},
		{"lpt1", "_lpt1"},
		{"a\x00b\nc.txt", "a_b_c.txt"},
		{"文件🙂.txt", "文件🙂.txt"},
	}
	for _, tc := range cases {
		got := SanitizeFileTransferName(tc.in)
		if got != tc.want {
			t.Errorf("Sanitize(%q) = %q, want %q", tc.in, got, tc.want)
		}
		if !FileTransferNameValid(got) {
			t.Errorf("sanitized name %q is not valid", got)
		}
	}
	for _, bad := range []string{"", ".", "..", "a/b", "a\\b", "a\x00b", "bad\nname", "trailing.", "trailing ", "CON"} {
		if FileTransferNameValid(bad) {
			t.Errorf("FileTransferNameValid(%q) = true, want false", bad)
		}
	}
}

func TestSanitizeFileTransferNameTruncatesUTF8AndKeepsExtension(t *testing.T) {
	name := strings.Repeat("文件", 80) + ".txt"
	got := SanitizeFileTransferName(name)
	if len(got) > FileTransferMaxNameBytes {
		t.Fatalf("len = %d, max = %d", len(got), FileTransferMaxNameBytes)
	}
	if !strings.HasSuffix(got, ".txt") {
		t.Fatalf("extension lost: %q", got)
	}
	if !FileTransferNameValid(got) {
		t.Fatalf("truncated name is not valid: %q", got)
	}
}
