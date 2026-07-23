package main

import (
	"net"
	"testing"

	"github.com/pion/stun/v3"
)

func TestBuildBindingResponse(t *testing.T) {
	request := stun.MustBuild(stun.TransactionID, stun.BindingRequest, stun.Fingerprint)
	remote := &net.UDPAddr{IP: net.ParseIP("203.0.113.8"), Port: 54321}

	raw, err := buildBindingResponse(request.Raw, remote)
	if err != nil {
		t.Fatalf("buildBindingResponse() error = %v", err)
	}
	response := &stun.Message{Raw: raw}
	if err := response.Decode(); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if response.Type != stun.BindingSuccess {
		t.Fatalf("response type = %v", response.Type)
	}
	var mapped stun.XORMappedAddress
	if err := mapped.GetFrom(response); err != nil {
		t.Fatalf("mapped address: %v", err)
	}
	if !mapped.IP.Equal(remote.IP) || mapped.Port != remote.Port {
		t.Fatalf("mapped = %s, want %s", mapped.String(), remote.String())
	}
}
