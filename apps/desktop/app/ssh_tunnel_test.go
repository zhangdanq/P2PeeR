package app

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zth/p2peer/apps/shared/protocol"
)

func TestDesktopSSHTunnelBridgesLocalOpenSSHClient(t *testing.T) {
	channel := newFakeDesktopSSHDataChannel()
	client := newSSHTunnelClient(channel)
	t.Cleanup(func() { _ = client.Close() })

	info, err := client.Start(context.Background(), "node-dev-001", "z", nil)
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	if info.Host != "127.0.0.1" || info.Port == 0 {
		t.Fatalf("tunnel endpoint = %s:%d", info.Host, info.Port)
	}
	if !strings.Contains(info.Command, fmt.Sprintf("-p %d", info.Port)) || !strings.Contains(info.Command, "z@127.0.0.1") {
		t.Fatalf("SSH command = %q", info.Command)
	}

	local, err := net.Dial("tcp", net.JoinHostPort(info.Host, fmt.Sprint(info.Port)))
	if err != nil {
		t.Fatalf("Dial(local proxy) error = %v", err)
	}
	t.Cleanup(func() { _ = local.Close() })

	open := channel.waitEnvelope(t, protocol.SSHOpenRequestType)
	if _, err := protocol.ParseTransferID(open.RequestID); err != nil {
		t.Fatalf("open tunnel ID = %q: %v", open.RequestID, err)
	}
	if err := client.handleText(mustEncodeDesktopSSHEnvelope(t, protocol.NewEnvelope(
		protocol.SSHOpenAcceptedType,
		open.RequestID,
		protocol.SSHOpenAcceptedPayload{Service: "ssh"},
	))); err != nil {
		t.Fatalf("handleText(accepted) error = %v", err)
	}

	clientPayload := []byte("SSH-2.0-OpenSSH-client\r\n")
	if _, err := local.Write(clientPayload); err != nil {
		t.Fatalf("local Write() error = %v", err)
	}
	frame := channel.waitBinary(t)
	decoded, err := protocol.DecodeSSHData(frame)
	if err != nil {
		t.Fatalf("DecodeSSHData() error = %v", err)
	}
	if decoded.TunnelID != open.RequestID || !bytes.Equal(decoded.Data, clientPayload) {
		t.Fatalf("outbound SSH frame = %#v", decoded)
	}

	serverPayload := []byte("SSH-2.0-OpenSSH-server\r\n")
	serverFrame, err := protocol.EncodeSSHData(open.RequestID, serverPayload)
	if err != nil {
		t.Fatal(err)
	}
	if err := client.handleBinary(serverFrame); err != nil {
		t.Fatalf("handleBinary() error = %v", err)
	}
	if err := local.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	received := make([]byte, len(serverPayload))
	if _, err := local.Read(received); err != nil {
		t.Fatalf("local Read() error = %v", err)
	}
	if !bytes.Equal(received, serverPayload) {
		t.Fatalf("local payload = %q", received)
	}
}

func TestDesktopSSHTunnelValidatesUsernameAndSingleListener(t *testing.T) {
	client := newSSHTunnelClient(newFakeDesktopSSHDataChannel())
	t.Cleanup(func() { _ = client.Close() })

	if _, err := client.Start(context.Background(), "node-dev-001", "bad user", nil); err == nil {
		t.Fatal("expected invalid username rejection")
	}
	if _, err := client.Start(context.Background(), "node-dev-001", "z", nil); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	if _, err := client.Start(context.Background(), "node-dev-001", "z", nil); err == nil {
		t.Fatal("expected duplicate listener rejection")
	}
}

func TestDesktopSSHTunnelAllowsConcurrentLocalConnections(t *testing.T) {
	channel := newFakeDesktopSSHDataChannel()
	client := newSSHTunnelClient(channel)
	t.Cleanup(func() { _ = client.Close() })
	info, err := client.Start(context.Background(), "node-dev-001", "z", nil)
	if err != nil {
		t.Fatal(err)
	}
	first, err := net.Dial("tcp", net.JoinHostPort(info.Host, fmt.Sprint(info.Port)))
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	second, err := net.Dial("tcp", net.JoinHostPort(info.Host, fmt.Sprint(info.Port)))
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()

	firstOpen := channel.waitEnvelope(t, protocol.SSHOpenRequestType)
	secondOpen := channel.waitEnvelope(t, protocol.SSHOpenRequestType)
	if firstOpen.RequestID == secondOpen.RequestID {
		t.Fatal("concurrent connections reused a tunnel ID")
	}
	for _, open := range []protocol.Envelope{firstOpen, secondOpen} {
		if err := client.handleText(mustEncodeDesktopSSHEnvelope(t, protocol.NewEnvelope(protocol.SSHOpenAcceptedType, open.RequestID, protocol.SSHOpenAcceptedPayload{Service: "ssh"}))); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := first.Write([]byte("first")); err != nil {
		t.Fatal(err)
	}
	if _, err := second.Write([]byte("second")); err != nil {
		t.Fatal(err)
	}
	frames := map[string]string{}
	for range 2 {
		frame, err := protocol.DecodeSSHData(channel.waitBinary(t))
		if err != nil {
			t.Fatal(err)
		}
		frames[frame.TunnelID] = string(frame.Data)
	}
	if frames[firstOpen.RequestID] != "first" || frames[secondOpen.RequestID] != "second" {
		t.Fatalf("concurrent frames = %#v", frames)
	}
}

func TestDesktopSSHTunnelRemoteErrorClosesLocalConnection(t *testing.T) {
	channel := newFakeDesktopSSHDataChannel()
	client := newSSHTunnelClient(channel)
	t.Cleanup(func() { _ = client.Close() })
	updates := make(chan SSHTunnelInfo, 8)
	info, err := client.Start(context.Background(), "node-dev-001", "z", func(update SSHTunnelInfo) {
		updates <- update
	})
	if err != nil {
		t.Fatal(err)
	}

	local, err := net.Dial("tcp", net.JoinHostPort(info.Host, fmt.Sprint(info.Port)))
	if err != nil {
		t.Fatal(err)
	}
	defer local.Close()
	open := channel.waitEnvelope(t, protocol.SSHOpenRequestType)
	errEnvelope := protocol.Envelope{
		Type:      protocol.SSHErrorType,
		RequestID: open.RequestID,
		Error: &protocol.ErrorBody{
			Code:    "ssh_connect_failed",
			Message: "connection refused",
		},
	}
	if err := client.handleText(mustEncodeDesktopSSHEnvelope(t, errEnvelope)); err != nil {
		t.Fatalf("handleText(error) error = %v", err)
	}
	if err := local.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := local.Read(make([]byte, 1)); err == nil {
		t.Fatal("expected local connection to close")
	}

	for {
		select {
		case update := <-updates:
			if update.Error != "connection refused" {
				continue
			}
			if update.State != sshTunnelStateListening {
				t.Fatalf("state after remote error = %q, want %q", update.State, sshTunnelStateListening)
			}
			return
		case <-time.After(time.Second):
			t.Fatal("timed out waiting for retryable listener state")
		}
	}
}

func TestDesktopSSHTunnelStopNotifiesRemoteAndIsolatesRestart(t *testing.T) {
	channel := newFakeDesktopSSHDataChannel()
	client := newSSHTunnelClient(channel)
	t.Cleanup(func() { _ = client.Close() })

	firstInfo, err := client.Start(context.Background(), "node-dev-001", "z", nil)
	if err != nil {
		t.Fatal(err)
	}
	firstLocal, err := net.Dial("tcp", net.JoinHostPort(firstInfo.Host, fmt.Sprint(firstInfo.Port)))
	if err != nil {
		t.Fatal(err)
	}
	firstOpen := channel.waitEnvelope(t, protocol.SSHOpenRequestType)
	if err := client.handleText(mustEncodeDesktopSSHEnvelope(t, protocol.NewEnvelope(
		protocol.SSHOpenAcceptedType,
		firstOpen.RequestID,
		protocol.SSHOpenAcceptedPayload{Service: "ssh"},
	))); err != nil {
		t.Fatal(err)
	}

	if err := client.Stop(); err != nil {
		t.Fatalf("Stop() error = %v", err)
	}
	defer firstLocal.Close()
	closed := channel.waitEnvelope(t, protocol.SSHCloseType)
	if closed.RequestID != firstOpen.RequestID {
		t.Fatalf("close request ID = %q, want %q", closed.RequestID, firstOpen.RequestID)
	}

	secondInfo, err := client.Start(context.Background(), "node-dev-001", "z", nil)
	if err != nil {
		t.Fatalf("Start() after Stop() error = %v", err)
	}
	secondLocal, err := net.Dial("tcp", net.JoinHostPort(secondInfo.Host, fmt.Sprint(secondInfo.Port)))
	if err != nil {
		t.Fatal(err)
	}
	defer secondLocal.Close()
	secondOpen := channel.waitEnvelope(t, protocol.SSHOpenRequestType)
	if secondOpen.RequestID == firstOpen.RequestID {
		t.Fatal("restart reused the previous tunnel ID")
	}
	if err := client.handleText(mustEncodeDesktopSSHEnvelope(t, protocol.NewEnvelope(
		protocol.SSHOpenAcceptedType,
		secondOpen.RequestID,
		protocol.SSHOpenAcceptedPayload{Service: "ssh"},
	))); err != nil {
		t.Fatal(err)
	}

	staleFrame, err := protocol.EncodeSSHData(firstOpen.RequestID, []byte("stale"))
	if err != nil {
		t.Fatal(err)
	}
	if err := client.handleBinary(staleFrame); err != nil {
		t.Fatal(err)
	}
	want := []byte("current")
	currentFrame, err := protocol.EncodeSSHData(secondOpen.RequestID, want)
	if err != nil {
		t.Fatal(err)
	}
	if err := client.handleBinary(currentFrame); err != nil {
		t.Fatal(err)
	}
	if err := secondLocal.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, len(want))
	if _, err := io.ReadFull(secondLocal, got); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("payload after restart = %q, want %q", got, want)
	}
}

type fakeDesktopSSHDataChannel struct {
	mu            sync.Mutex
	text          chan string
	binary        chan []byte
	buffered      uint64
	lowThreshold  uint64
	bufferLowCall func()
}

func newFakeDesktopSSHDataChannel() *fakeDesktopSSHDataChannel {
	return &fakeDesktopSSHDataChannel{
		text:   make(chan string, 16),
		binary: make(chan []byte, 16),
	}
}

func (c *fakeDesktopSSHDataChannel) Send(raw []byte) error {
	c.binary <- append([]byte(nil), raw...)
	return nil
}

func (c *fakeDesktopSSHDataChannel) SendText(value string) error {
	c.text <- value
	return nil
}

func (c *fakeDesktopSSHDataChannel) BufferedAmount() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.buffered
}

func (c *fakeDesktopSSHDataChannel) SetBufferedAmountLowThreshold(value uint64) {
	c.mu.Lock()
	c.lowThreshold = value
	c.mu.Unlock()
}

func (c *fakeDesktopSSHDataChannel) OnBufferedAmountLow(callback func()) {
	c.mu.Lock()
	c.bufferLowCall = callback
	c.mu.Unlock()
}

func (c *fakeDesktopSSHDataChannel) waitEnvelope(t *testing.T, messageType string) protocol.Envelope {
	t.Helper()
	select {
	case raw := <-c.text:
		message, err := protocol.Decode([]byte(raw))
		if err != nil {
			t.Fatalf("Decode() error = %v", err)
		}
		if message.Type != messageType {
			t.Fatalf("message type = %q, want %q", message.Type, messageType)
		}
		return *message
	case <-time.After(time.Second):
		t.Fatalf("timed out waiting for %s", messageType)
		return protocol.Envelope{}
	}
}

func (c *fakeDesktopSSHDataChannel) waitBinary(t *testing.T) []byte {
	t.Helper()
	select {
	case raw := <-c.binary:
		return raw
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for SSH binary frame")
		return nil
	}
}

func mustEncodeDesktopSSHEnvelope(t *testing.T, envelope protocol.Envelope) []byte {
	t.Helper()
	raw, err := protocol.Encode(envelope)
	if err != nil {
		t.Fatalf("Encode() error = %v", err)
	}
	return raw
}
