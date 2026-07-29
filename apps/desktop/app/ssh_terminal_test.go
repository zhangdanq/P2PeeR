package app

import (
	"bytes"
	"context"
	"io"
	"reflect"
	"sync"
	"testing"
	"time"
)

type fakeSSHTerminalProcess struct {
	mu       sync.Mutex
	writes   bytes.Buffer
	cols     int
	rows     int
	stopOnce sync.Once
	stopped  chan struct{}
}

func newFakeSSHTerminalProcess() *fakeSSHTerminalProcess {
	return &fakeSSHTerminalProcess{stopped: make(chan struct{})}
}

func (p *fakeSSHTerminalProcess) Read(_ []byte) (int, error) {
	<-p.stopped
	return 0, io.EOF
}

func (p *fakeSSHTerminalProcess) Write(data []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.writes.Write(data)
}

func (p *fakeSSHTerminalProcess) Resize(cols, rows int) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cols = cols
	p.rows = rows
	return nil
}

func (p *fakeSSHTerminalProcess) Wait() error {
	<-p.stopped
	return nil
}

func (p *fakeSSHTerminalProcess) Stop() error {
	p.stopOnce.Do(func() { close(p.stopped) })
	return nil
}

func TestBuildSSHTerminalArgs(t *testing.T) {
	tunnel := SSHTunnelInfo{Host: "127.0.0.1", Port: 22001, Username: "z"}
	got := buildSSHTerminalArgs(tunnel, "p2peer-node-dev-001")
	want := []string{
		"-tt",
		"-o", "HostKeyAlias=p2peer-node-dev-001",
		"-o", "StrictHostKeyChecking=accept-new",
		"-o", "ServerAliveInterval=15",
		"-o", "ServerAliveCountMax=3",
		"-o", "ConnectTimeout=15",
		"-p", "22001",
		"z@127.0.0.1",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("buildSSHTerminalArgs() = %#v, want %#v", got, want)
	}
}

func TestNormalizeTerminalSize(t *testing.T) {
	cols, rows, err := normalizeTerminalSize(0, 0)
	if err != nil {
		t.Fatalf("normalizeTerminalSize() error = %v", err)
	}
	if cols != 100 || rows != 30 {
		t.Fatalf("normalizeTerminalSize() = %dx%d", cols, rows)
	}
	if _, _, err := normalizeTerminalSize(10, 30); err == nil {
		t.Fatal("expected invalid terminal width to fail")
	}
}

func TestApp_SSHTerminalLifecycle(t *testing.T) {
	session := &fakeWebRTCSession{
		sshResult: &SSHTunnelInfo{
			State:     sshTunnelStateListening,
			Host:      "127.0.0.1",
			Port:      22001,
			Username:  "z",
			HostAlias: "p2peer-node-dev-001",
		},
	}
	runtime := &fakeRuntime{}
	process := newFakeSSHTerminalProcess()
	a := New(&fakeControlPlane{}, WithEventsEmit(runtime.eventsEmit))
	a.setCurrentSession(session)
	a.terminalLauncher = func(_ context.Context, tunnel SSHTunnelInfo, cols, rows int) (sshTerminalProcess, error) {
		if tunnel.Port != 22001 || cols != 120 || rows != 36 {
			t.Fatalf("launcher tunnel=%#v size=%dx%d", tunnel, cols, rows)
		}
		return process, nil
	}

	state, err := a.StartSSHTerminal("z", 120, 36)
	if err != nil {
		t.Fatalf("StartSSHTerminal() error = %v", err)
	}
	if state.State != sshTerminalStateRunning {
		t.Fatalf("terminal state = %#v", state)
	}
	if err := a.WriteSSHTerminal("printf test\r"); err != nil {
		t.Fatalf("WriteSSHTerminal() error = %v", err)
	}
	if err := a.ResizeSSHTerminal(140, 42); err != nil {
		t.Fatalf("ResizeSSHTerminal() error = %v", err)
	}
	if err := a.StopSSHTerminal(); err != nil {
		t.Fatalf("StopSSHTerminal() error = %v", err)
	}

	process.mu.Lock()
	written := process.writes.String()
	cols, rows := process.cols, process.rows
	process.mu.Unlock()
	if written != "printf test\r" {
		t.Fatalf("terminal input = %q", written)
	}
	if cols != 140 || rows != 42 {
		t.Fatalf("terminal resize = %dx%d", cols, rows)
	}

	deadline := time.Now().Add(time.Second)
	for {
		session.mu.Lock()
		stopCalls := session.sshStopCalls
		session.mu.Unlock()
		if stopCalls > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("SSH tunnel was not stopped with the terminal")
		}
		time.Sleep(time.Millisecond)
	}

	runtime.mu.Lock()
	defer runtime.mu.Unlock()
	foundRunning := false
	foundStopped := false
	for _, event := range runtime.events {
		if event.name != sshTerminalStateEventName || len(event.data) != 1 {
			continue
		}
		terminalState, ok := event.data[0].(SSHTerminalState)
		if !ok {
			continue
		}
		foundRunning = foundRunning || terminalState.State == sshTerminalStateRunning
		foundStopped = foundStopped || terminalState.State == sshTerminalStateStopped
	}
	if !foundRunning || !foundStopped {
		t.Fatalf("terminal events = %#v", runtime.events)
	}
}
