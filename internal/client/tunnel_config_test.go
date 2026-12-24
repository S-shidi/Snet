package client

import (
	"reflect"
	"testing"
)

func TestBSDInetConfigArgsUseHostNetmask(t *testing.T) {
	got := bsdInetConfigArgs("utun4", "10.18.18.3")
	want := []string{"utun4", "inet", "10.18.18.3", "10.18.18.3", "netmask", "255.255.255.255", "up"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ifconfig args = %v, want %v", got, want)
	}
}
