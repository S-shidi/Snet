package client

import (
	"errors"
	"net/http"
	"strings"
	"testing"
)

func TestWrapNetGoneDistinguishesOutdatedServer(t *testing.T) {
	cases := []struct {
		name       string
		err        error
		wantGone   bool
		wantSubstr string
	}{
		{name: "explicit not found", err: &httpStatusErr{code: http.StatusNotFound, msg: "not found"}, wantGone: true},
		{name: "explicit network not found", err: &httpStatusErr{code: http.StatusNotFound, msg: "network not found"}, wantGone: true},
		{name: "plain 404 from old server", err: &httpStatusErr{code: http.StatusNotFound, msg: "404 page not found"}, wantSubstr: "升级服务端"},
		{name: "empty 404 from old server", err: &httpStatusErr{code: http.StatusNotFound, msg: ""}, wantSubstr: "升级服务端"},
		{name: "acl group not found stays", err: &httpStatusErr{code: http.StatusNotFound, msg: `ACL group "dev" not found`}, wantSubstr: "ACL group"},
		{name: "other errors untouched", err: &httpStatusErr{code: http.StatusForbidden, msg: "forbidden"}, wantSubstr: "forbidden"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := wrapNetGone(tc.err)
			if tc.wantGone {
				if !errors.Is(got, netGoneErr) {
					t.Fatalf("wrapNetGone(%v) = %v, want netGoneErr", tc.err, got)
				}
				return
			}
			if errors.Is(got, netGoneErr) {
				t.Fatalf("wrapNetGone(%v) wrongly matched netGoneErr", tc.err)
			}
			if !strings.Contains(got.Error(), tc.wantSubstr) {
				t.Fatalf("wrapNetGone(%v) = %v, want substring %q", tc.err, got, tc.wantSubstr)
			}
		})
	}
}
