package protocol

import (
	"bytes"
	"strings"
	"testing"
)

func TestSSHDataFrameRoundTrip(t *testing.T) {
	id := "00112233445566778899aabbccddeeff"
	payload := bytes.Repeat([]byte{0x5a}, SSHDataMaxSize)
	raw, err := EncodeSSHData(id, payload)
	if err != nil {
		t.Fatalf("EncodeSSHData() error = %v", err)
	}

	frame, err := DecodeSSHData(raw)
	if err != nil {
		t.Fatalf("DecodeSSHData() error = %v", err)
	}
	if frame.TunnelID != id || !bytes.Equal(frame.Data, payload) {
		t.Fatalf("decoded frame = %#v", frame)
	}
}

func TestSSHDataFrameRejectsMalformedInput(t *testing.T) {
	id := "00112233445566778899aabbccddeeff"
	valid, err := EncodeSSHData(id, []byte("ssh"))
	if err != nil {
		t.Fatal(err)
	}

	cases := map[string][]byte{
		"short":       valid[:SSHDataHeaderSize-1],
		"bad magic":   append([]byte("FAIL"), valid[4:]...),
		"bad version": append(append([]byte(nil), valid[:4]...), append([]byte{9}, valid[5:]...)...),
		"empty":       valid[:SSHDataHeaderSize],
		"too large":   append(valid[:SSHDataHeaderSize], bytes.Repeat([]byte{1}, SSHDataMaxSize+1)...),
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := DecodeSSHData(raw); err == nil {
				t.Fatal("expected malformed SSH data frame error")
			}
		})
	}
}

func TestValidateSSHEnvelope(t *testing.T) {
	id := "00112233445566778899aabbccddeeff"
	for _, messageType := range []string{
		SSHOpenRequestType,
		SSHOpenAcceptedType,
		SSHCloseType,
		SSHErrorType,
	} {
		if err := ValidateSSHEnvelope(NewEnvelope(messageType, id, nil)); err != nil {
			t.Fatalf("ValidateSSHEnvelope(%q) error = %v", messageType, err)
		}
	}

	if err := ValidateSSHEnvelope(NewEnvelope("ssh.unknown", id, nil)); err == nil {
		t.Fatal("expected unknown SSH message type error")
	}
	if err := ValidateSSHEnvelope(NewEnvelope(SSHCloseType, strings.Repeat("x", 32), nil)); err == nil {
		t.Fatal("expected invalid tunnel ID error")
	}
}

func TestEncodeSSHDataRejectsInvalidInput(t *testing.T) {
	id := "00112233445566778899aabbccddeeff"
	if _, err := EncodeSSHData(id, nil); err == nil {
		t.Fatal("expected empty payload error")
	}
	if _, err := EncodeSSHData(id, bytes.Repeat([]byte{1}, SSHDataMaxSize+1)); err == nil {
		t.Fatal("expected oversized payload error")
	}
	if _, err := EncodeSSHData("bad", []byte("ssh")); err == nil {
		t.Fatal("expected invalid tunnel ID error")
	}
}
