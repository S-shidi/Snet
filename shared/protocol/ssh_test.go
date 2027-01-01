package protocol

import "testing"

func TestSSHCapabilityRoundTrip(t *testing.T) {
	port, ok := ParseSSHCapability([]string{"file-transfer", SSHCapability(2223)})
	if !ok || port != 2223 {
		t.Fatalf("parsed port = %d, ok=%v, want 2223", port, ok)
	}
	port, ok = ParseSSHCapability([]string{RemoteSSHCapability})
	if !ok || port != DefaultSSHGatewayPort {
		t.Fatalf("bare capability = %d, ok=%v", port, ok)
	}
	if _, ok := ParseSSHCapability([]string{"file-transfer"}); ok {
		t.Fatal("file-transfer must not be parsed as remote-ssh")
	}
	if _, ok := ParseSSHCapability([]string{"remote-ssh:0", "remote-ssh:bad"}); ok {
		t.Fatal("invalid port must not be accepted")
	}
}
