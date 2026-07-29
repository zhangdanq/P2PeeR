package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/creack/pty"
)

const (
	sshTerminalDataEventName  = "ssh:terminal:data"
	sshTerminalStateEventName = "ssh:terminal:state"

	sshTerminalStateStarting = "starting"
	sshTerminalStateRunning  = "running"
	sshTerminalStateStopping = "stopping"
	sshTerminalStateStopped  = "stopped"
	sshTerminalStateFailed   = "failed"
)

type SSHTerminalState struct {
	State string `json:"state"`
	Error string `json:"error,omitempty"`
}

type sshTerminalProcess interface {
	io.Reader
	io.Writer
	Resize(cols, rows int) error
	Wait() error
	Stop() error
}

type sshTerminalLauncher func(context.Context, SSHTunnelInfo, int, int) (sshTerminalProcess, error)

type ptySSHProcess struct {
	file     *os.File
	command  *exec.Cmd
	cancel   context.CancelFunc
	stopOnce sync.Once
	stopErr  error
}

// launchSSHTerminal starts the system ssh client inside a pseudo-terminal. A
// PTY is necessary because interactive shells, password prompts, colors and
// full-screen tools expect terminal semantics rather than plain stdin/stdout.
func launchSSHTerminal(ctx context.Context, tunnel SSHTunnelInfo, cols, rows int) (sshTerminalProcess, error) {
	if tunnel.Port <= 0 || tunnel.Port > 65535 {
		return nil, errors.New("SSH tunnel port is invalid")
	}
	if !sshUsernamePattern.MatchString(tunnel.Username) {
		return nil, errors.New("SSH username is invalid")
	}
	if strings.TrimSpace(tunnel.Host) == "" {
		return nil, errors.New("SSH tunnel host is required")
	}

	alias := strings.TrimSpace(tunnel.HostAlias)
	if alias == "" {
		alias = "p2peer-home"
	}
	terminalCtx, cancel := context.WithCancel(ctx)
	command := exec.CommandContext(terminalCtx, "/usr/bin/ssh", buildSSHTerminalArgs(tunnel, alias)...)
	command.Env = append(os.Environ(), "TERM=xterm-256color", "COLORTERM=truecolor")
	file, err := pty.StartWithSize(command, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
	if err != nil {
		cancel()
		return nil, fmt.Errorf("start SSH terminal: %w", err)
	}
	return &ptySSHProcess{file: file, command: command, cancel: cancel}, nil
}

// buildSSHTerminalArgs pins host-key storage to a stable alias. The local port
// changes on every P2P session, so storing host keys by 127.0.0.1:port would
// incorrectly ask the user to trust the same node again after each reconnect.
func buildSSHTerminalArgs(tunnel SSHTunnelInfo, alias string) []string {
	return []string{
		"-tt",
		"-o", "HostKeyAlias=" + alias,
		"-o", "StrictHostKeyChecking=accept-new",
		"-o", "ServerAliveInterval=15",
		"-o", "ServerAliveCountMax=3",
		"-o", "ConnectTimeout=15",
		"-p", strconv.Itoa(tunnel.Port),
		tunnel.Username + "@" + tunnel.Host,
	}
}

func (p *ptySSHProcess) Read(data []byte) (int, error)  { return p.file.Read(data) }
func (p *ptySSHProcess) Write(data []byte) (int, error) { return p.file.Write(data) }
func (p *ptySSHProcess) Wait() error                    { return p.command.Wait() }

func (p *ptySSHProcess) Resize(cols, rows int) error {
	return pty.Setsize(p.file, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
}

func (p *ptySSHProcess) Stop() error {
	p.stopOnce.Do(func() {
		p.cancel()
		p.stopErr = p.file.Close()
	})
	return p.stopErr
}

func normalizeTerminalSize(cols, rows int) (int, int, error) {
	if cols == 0 {
		cols = 100
	}
	if rows == 0 {
		rows = 30
	}
	if cols < 20 || cols > 500 || rows < 5 || rows > 200 {
		return 0, 0, errors.New("terminal size is outside the supported range")
	}
	return cols, rows, nil
}

// StartSSHTerminal opens one embedded system terminal over a fresh P2P SSH
// tunnel. The single-instance check is intentional: the current UI has one
// terminal stream and no session IDs. Multi-terminal support must add isolated
// PTYs and front-end tabs rather than removing this guard.
func (a *App) StartSSHTerminal(username string, cols, rows int) (*SSHTerminalState, error) {
	cols, rows, err := normalizeTerminalSize(cols, rows)
	if err != nil {
		return nil, err
	}

	a.terminalMu.Lock()
	if a.sshTerminal != nil {
		a.terminalMu.Unlock()
		return nil, errors.New("SSH terminal is already running")
	}
	a.terminalMu.Unlock()

	a.emitSSHTerminalState(SSHTerminalState{State: sshTerminalStateStarting})
	tunnel, err := a.StartSSHTunnel(username)
	if err != nil {
		state := SSHTerminalState{State: sshTerminalStateFailed, Error: err.Error()}
		a.emitSSHTerminalState(state)
		return nil, err
	}

	process, err := a.terminalLauncher(a.context(), *tunnel, cols, rows)
	if err != nil {
		_ = a.StopSSHTunnel()
		state := SSHTerminalState{State: sshTerminalStateFailed, Error: err.Error()}
		a.emitSSHTerminalState(state)
		return nil, err
	}

	done := make(chan struct{})
	a.terminalMu.Lock()
	a.sshTerminal = process
	a.terminalDone = done
	a.terminalStopping = false
	a.terminalMu.Unlock()

	state := SSHTerminalState{State: sshTerminalStateRunning}
	a.emitSSHTerminalState(state)
	go a.readSSHTerminal(process, done)
	return &state, nil
}

func (a *App) WriteSSHTerminal(data string) error {
	a.terminalMu.Lock()
	process := a.sshTerminal
	a.terminalMu.Unlock()
	if process == nil {
		return errors.New("SSH terminal is not running")
	}
	return writeAllSSH(process, []byte(data))
}

func (a *App) ResizeSSHTerminal(cols, rows int) error {
	cols, rows, err := normalizeTerminalSize(cols, rows)
	if err != nil {
		return err
	}
	a.terminalMu.Lock()
	process := a.sshTerminal
	a.terminalMu.Unlock()
	if process == nil {
		return errors.New("SSH terminal is not running")
	}
	return process.Resize(cols, rows)
}

func (a *App) StopSSHTerminal() error {
	a.terminalMu.Lock()
	process := a.sshTerminal
	done := a.terminalDone
	if process == nil {
		a.terminalMu.Unlock()
		return nil
	}
	a.terminalStopping = true
	a.terminalMu.Unlock()

	a.emitSSHTerminalState(SSHTerminalState{State: sshTerminalStateStopping})
	processErr := process.Stop()
	tunnelErr := a.stopTerminalTunnel()
	if done != nil {
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
	}
	return errors.Join(processErr, tunnelErr)
}

// readSSHTerminal forwards terminal output to the Wails frontend until the PTY
// closes, then clears the guarded process pointer before stopping the P2P
// tunnel. Clearing it is what permits the next terminal to be started.
func (a *App) readSSHTerminal(process sshTerminalProcess, done chan struct{}) {
	defer close(done)
	buffer := make([]byte, 32*1024)
	for {
		n, err := process.Read(buffer)
		if n > 0 {
			a.emitSSHTerminalData(string(buffer[:n]))
		}
		if err != nil {
			break
		}
	}
	waitErr := process.Wait()

	a.terminalMu.Lock()
	if a.sshTerminal != process {
		a.terminalMu.Unlock()
		return
	}
	stopping := a.terminalStopping
	a.sshTerminal = nil
	a.terminalDone = nil
	a.terminalStopping = false
	a.terminalMu.Unlock()

	_ = a.stopTerminalTunnel()
	if stopping || waitErr == nil {
		a.emitSSHTerminalState(SSHTerminalState{State: sshTerminalStateStopped})
		return
	}
	a.emitSSHTerminalState(SSHTerminalState{State: sshTerminalStateFailed, Error: waitErr.Error()})
}

func (a *App) stopTerminalTunnel() error {
	session, err := a.currentSession()
	if err != nil {
		return nil
	}
	return session.StopSSHTunnel()
}

func (a *App) emitSSHTerminalData(data string) {
	if data == "" || a.eventsEmit == nil {
		return
	}
	a.eventsEmit(a.context(), sshTerminalDataEventName, data)
}

func (a *App) emitSSHTerminalState(state SSHTerminalState) {
	if a.eventsEmit == nil {
		return
	}
	a.eventsEmit(a.context(), sshTerminalStateEventName, state)
}
