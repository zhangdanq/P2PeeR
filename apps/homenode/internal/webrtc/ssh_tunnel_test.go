package webrtc

import (
	"bytes"
	"context"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/zth/p2peer/apps/shared/protocol"
)

func TestNodeSSHHandlerBridgesLoopbackSSH(t *testing.T) {
	desktopSide, sshServerSide := net.Pipe()
	t.Cleanup(func() {
		_ = desktopSide.Close()
		_ = sshServerSide.Close()
	})

	dialed := make(chan string, 1)
	handler := newNodeSSHHandler("127.0.0.1:22", func(_ context.Context, network, address string) (net.Conn, error) {
		if network != "tcp" {
			t.Fatalf("network = %q, want tcp", network)
		}
		dialed <- address
		return desktopSide, nil
	})
	t.Cleanup(func() { _ = handler.Close() })

	channel := newFakeSSHDataChannel()
	handler.Bind(channel)
	tunnelID := "00112233445566778899aabbccddeeff"
	open := mustEncodeSSHEnvelope(t, protocol.NewEnvelope(protocol.SSHOpenRequestType, tunnelID, protocol.SSHOpenRequestPayload{}))
	if err := handler.Enqueue(channel, true, open); err != nil {
		t.Fatalf("Enqueue(open) error = %v", err)
	}

	select {
	case address := <-dialed:
		if address != "127.0.0.1:22" {
			t.Fatalf("dial address = %q", address)
		}
	case <-time.After(time.Second):
		t.Fatal("SSH target was not dialed")
	}
	accepted := channel.waitEnvelope(t, protocol.SSHOpenAcceptedType)
	if accepted.RequestID != tunnelID {
		t.Fatalf("accepted request ID = %q", accepted.RequestID)
	}

	clientPayload := []byte("SSH-2.0-client\r\n")
	clientFrame, err := protocol.EncodeSSHData(tunnelID, clientPayload)
	if err != nil {
		t.Fatal(err)
	}
	if err := handler.Enqueue(channel, false, clientFrame); err != nil {
		t.Fatalf("Enqueue(data) error = %v", err)
	}
	serverRead := make([]byte, len(clientPayload))
	if _, err := sshServerSide.Read(serverRead); err != nil {
		t.Fatalf("server Read() error = %v", err)
	}
	if !bytes.Equal(serverRead, clientPayload) {
		t.Fatalf("server payload = %q", serverRead)
	}

	serverPayload := []byte("SSH-2.0-server\r\n")
	if _, err := sshServerSide.Write(serverPayload); err != nil {
		t.Fatalf("server Write() error = %v", err)
	}
	serverFrame := channel.waitBinary(t)
	decoded, err := protocol.DecodeSSHData(serverFrame)
	if err != nil {
		t.Fatalf("DecodeSSHData() error = %v", err)
	}
	if decoded.TunnelID != tunnelID || !bytes.Equal(decoded.Data, serverPayload) {
		t.Fatalf("desktop frame = %#v", decoded)
	}
}

func TestNodeSSHHandlerAcceptsConcurrentTunnels(t *testing.T) {
	firstClient, firstServer := net.Pipe()
	secondClient, secondServer := net.Pipe()
	t.Cleanup(func() {
		_ = firstClient.Close()
		_ = firstServer.Close()
		_ = secondClient.Close()
		_ = secondServer.Close()
	})

	dials := 0
	handler := newNodeSSHHandler("127.0.0.1:22", func(context.Context, string, string) (net.Conn, error) {
		dials++
		if dials == 1 {
			return firstClient, nil
		}
		return secondClient, nil
	})
	t.Cleanup(func() { _ = handler.Close() })
	channel := newFakeSSHDataChannel()
	handler.Bind(channel)

	firstID := "00112233445566778899aabbccddeeff"
	secondID := "ffeeddccbbaa99887766554433221100"
	if err := handler.Enqueue(channel, true, mustEncodeSSHEnvelope(t, protocol.NewEnvelope(protocol.SSHOpenRequestType, firstID, nil))); err != nil {
		t.Fatal(err)
	}
	channel.waitEnvelope(t, protocol.SSHOpenAcceptedType)

	if err := handler.Enqueue(channel, true, mustEncodeSSHEnvelope(t, protocol.NewEnvelope(protocol.SSHOpenRequestType, secondID, nil))); err != nil {
		t.Fatal(err)
	}
	response := channel.waitEnvelope(t, protocol.SSHOpenAcceptedType)
	if response.RequestID != secondID {
		t.Fatalf("second accepted response = %#v", response)
	}

	firstFrame, err := protocol.EncodeSSHData(firstID, []byte("first"))
	if err != nil {
		t.Fatal(err)
	}
	secondFrame, err := protocol.EncodeSSHData(secondID, []byte("second"))
	if err != nil {
		t.Fatal(err)
	}
	if err := handler.Enqueue(channel, false, firstFrame); err != nil {
		t.Fatal(err)
	}
	if err := handler.Enqueue(channel, false, secondFrame); err != nil {
		t.Fatal(err)
	}
	firstPayload := make([]byte, len("first"))
	if _, err := firstServer.Read(firstPayload); err != nil || string(firstPayload) != "first" {
		t.Fatalf("first tunnel payload = %q, err = %v", firstPayload, err)
	}
	secondPayload := make([]byte, len("second"))
	if _, err := secondServer.Read(secondPayload); err != nil || string(secondPayload) != "second" {
		t.Fatalf("second tunnel payload = %q, err = %v", secondPayload, err)
	}
}

func TestNodeSSHHandlerCloseMessageClosesTCP(t *testing.T) {
	client, server := net.Pipe()
	t.Cleanup(func() { _ = server.Close() })
	handler := newNodeSSHHandler("127.0.0.1:22", func(context.Context, string, string) (net.Conn, error) {
		return client, nil
	})
	channel := newFakeSSHDataChannel()
	handler.Bind(channel)
	id := "00112233445566778899aabbccddeeff"
	if err := handler.Enqueue(channel, true, mustEncodeSSHEnvelope(t, protocol.NewEnvelope(protocol.SSHOpenRequestType, id, nil))); err != nil {
		t.Fatal(err)
	}
	channel.waitEnvelope(t, protocol.SSHOpenAcceptedType)

	if err := handler.Enqueue(channel, true, mustEncodeSSHEnvelope(t, protocol.NewEnvelope(protocol.SSHCloseType, id, protocol.SSHClosePayload{Reason: "client_closed"}))); err != nil {
		t.Fatal(err)
	}
	if err := server.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := server.Read(make([]byte, 1)); err == nil {
		t.Fatal("expected TCP connection to close")
	}
}

func TestNodeSSHHandlerCloseInterruptsBlockedTCPWrite(t *testing.T) {
	client, server := net.Pipe()
	observed := &writeObservedConn{
		Conn:    client,
		started: make(chan struct{}),
		closed:  make(chan struct{}),
	}
	t.Cleanup(func() { _ = server.Close() })
	handler := newNodeSSHHandler("127.0.0.1:22", func(context.Context, string, string) (net.Conn, error) {
		return observed, nil
	})
	t.Cleanup(func() { _ = handler.Close() })
	channel := newFakeSSHDataChannel()
	handler.Bind(channel)
	id := "44444444444444444444444444444444"
	if err := handler.Enqueue(channel, true, mustEncodeSSHEnvelope(t, protocol.NewEnvelope(protocol.SSHOpenRequestType, id, nil))); err != nil {
		t.Fatal(err)
	}
	channel.waitEnvelope(t, protocol.SSHOpenAcceptedType)
	frame, err := protocol.EncodeSSHData(id, []byte("blocked"))
	if err != nil {
		t.Fatal(err)
	}
	if err := handler.Enqueue(channel, false, frame); err != nil {
		t.Fatal(err)
	}
	waitForEvent(t, observed.started, "blocked loopback write")
	if err := handler.Enqueue(channel, true, mustEncodeSSHEnvelope(t, protocol.NewEnvelope(protocol.SSHCloseType, id, nil))); err != nil {
		t.Fatal(err)
	}
	select {
	case <-observed.closed:
	case <-time.After(250 * time.Millisecond):
		t.Fatal("close message was blocked behind loopback write")
	}
}

type writeObservedConn struct {
	net.Conn
	started   chan struct{}
	closed    chan struct{}
	writeOnce sync.Once
	closeOnce sync.Once
}

func (c *writeObservedConn) Write(data []byte) (int, error) {
	c.writeOnce.Do(func() { close(c.started) })
	return c.Conn.Write(data)
}

func (c *writeObservedConn) Close() error {
	c.closeOnce.Do(func() { close(c.closed) })
	return c.Conn.Close()
}

type fakeSSHDataChannel struct {
	mu            sync.Mutex
	text          chan string
	binary        chan []byte
	buffered      uint64
	lowThreshold  uint64
	bufferLowCall func()
	sendTextStart chan struct{}
	sendTextWait  chan struct{}
	sendTextOnce  sync.Once
}

func newFakeSSHDataChannel() *fakeSSHDataChannel {
	return &fakeSSHDataChannel{
		text:   make(chan string, 16),
		binary: make(chan []byte, 16),
	}
}

func (c *fakeSSHDataChannel) Send(raw []byte) error {
	c.binary <- append([]byte(nil), raw...)
	return nil
}

func (c *fakeSSHDataChannel) SendText(value string) error {
	c.mu.Lock()
	started := c.sendTextStart
	wait := c.sendTextWait
	c.mu.Unlock()
	if started != nil {
		c.sendTextOnce.Do(func() { close(started) })
	}
	if wait != nil {
		<-wait
	}
	c.text <- value
	return nil
}

func (c *fakeSSHDataChannel) blockTextSends() (<-chan struct{}, chan struct{}) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sendTextStart = make(chan struct{})
	c.sendTextWait = make(chan struct{})
	return c.sendTextStart, c.sendTextWait
}

func (c *fakeSSHDataChannel) BufferedAmount() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.buffered
}

func (c *fakeSSHDataChannel) SetBufferedAmountLowThreshold(value uint64) {
	c.mu.Lock()
	c.lowThreshold = value
	c.mu.Unlock()
}

func (c *fakeSSHDataChannel) OnBufferedAmountLow(callback func()) {
	c.mu.Lock()
	c.bufferLowCall = callback
	c.mu.Unlock()
}

func (c *fakeSSHDataChannel) waitEnvelope(t *testing.T, messageType string) protocol.Envelope {
	t.Helper()
	select {
	case raw := <-c.text:
		msg, err := protocol.Decode([]byte(raw))
		if err != nil {
			t.Fatalf("Decode() error = %v", err)
		}
		if msg.Type != messageType {
			t.Fatalf("message type = %q, want %q", msg.Type, messageType)
		}
		return *msg
	case <-time.After(time.Second):
		t.Fatalf("timed out waiting for %s", messageType)
		return protocol.Envelope{}
	}
}

func (c *fakeSSHDataChannel) waitBinary(t *testing.T) []byte {
	t.Helper()
	select {
	case raw := <-c.binary:
		return raw
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for binary SSH data")
		return nil
	}
}

func mustEncodeSSHEnvelope(t *testing.T, envelope protocol.Envelope) []byte {
	t.Helper()
	raw, err := protocol.Encode(envelope)
	if err != nil {
		t.Fatalf("Encode() error = %v", err)
	}
	return raw
}
