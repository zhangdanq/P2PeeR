package integration

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"testing"
	"time"

	hometestsupport "github.com/zth/p2peer/apps/homenode/testsupport"
)

func TestRealPionSSHTunnelBridgesLocalTCP(t *testing.T) {
	sshListener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen(fake SSH) error = %v", err)
	}
	defer sshListener.Close()

	serverDone := make(chan error, 1)
	clientBanner := []byte("SSH-2.0-P2PeeR-client\r\n")
	serverBanner := []byte("SSH-2.0-P2PeeR-server\r\n")
	go func() {
		conn, acceptErr := sshListener.Accept()
		if acceptErr != nil {
			serverDone <- acceptErr
			return
		}
		defer conn.Close()
		received := make([]byte, len(clientBanner))
		if _, readErr := io.ReadFull(conn, received); readErr != nil {
			serverDone <- readErr
			return
		}
		if !bytes.Equal(received, clientBanner) {
			serverDone <- fmt.Errorf("fake SSH received %q", received)
			return
		}
		_, writeErr := conn.Write(serverBanner)
		serverDone <- writeErr
	}()

	env := NewWebRTCTestEnv(t, hometestsupport.WithSSHTarget(sshListener.Addr().String()))
	if err := env.ConnectPeers(); err != nil {
		t.Fatalf("ConnectPeers() error = %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	info, err := env.Client().StartSSHTunnel(ctx, "z", nil)
	if err != nil {
		t.Fatalf("StartSSHTunnel() error = %v", err)
	}
	defer env.Client().StopSSHTunnel()

	local, err := net.DialTimeout("tcp", net.JoinHostPort(info.Host, fmt.Sprint(info.Port)), 2*time.Second)
	if err != nil {
		t.Fatalf("Dial(local SSH proxy) error = %v", err)
	}
	defer local.Close()
	if _, err := local.Write(clientBanner); err != nil {
		t.Fatalf("local Write() error = %v", err)
	}
	if err := local.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	received := make([]byte, len(serverBanner))
	if _, err := io.ReadFull(local, received); err != nil {
		t.Fatalf("local Read() error = %v", err)
	}
	if !bytes.Equal(received, serverBanner) {
		t.Fatalf("desktop received %q", received)
	}

	select {
	case err := <-serverDone:
		if err != nil {
			t.Fatalf("fake SSH server error = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("fake SSH server did not finish")
	}
}
