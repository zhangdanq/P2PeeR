package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"regexp"
	"strings"
	"sync"

	"github.com/zth/p2peer/apps/shared/protocol"
)

const (
	sshTunnelStateListening    = "listening"
	sshTunnelStateConnecting   = "connecting"
	sshTunnelStateConnected    = "connected"
	sshTunnelStateReconnecting = "reconnecting"
	sshTunnelStateStopped      = "stopped"
	sshTunnelStateFailed       = "failed"
)

var sshUsernamePattern = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

type SSHTunnelInfo struct {
	State          string `json:"state"`
	Host           string `json:"host"`
	Port           int    `json:"port"`
	Username       string `json:"username"`
	HostAlias      string `json:"host_alias"`
	Command        string `json:"command"`
	ConnectionPath string `json:"connection_path,omitempty"`
	Error          string `json:"error,omitempty"`
}

type SSHProgress func(SSHTunnelInfo)

type sshDataChannel interface {
	Send([]byte) error
	SendText(string) error
	BufferedAmount() uint64
	SetBufferedAmountLowThreshold(uint64)
	OnBufferedAmountLow(func())
}

type desktopSSHConnection struct {
	id        string
	conn      net.Conn
	ctx       context.Context
	cancel    context.CancelFunc
	accepted  bool
	closeOnce sync.Once
}

type sshClientInboundMessage struct {
	isString bool
	data     []byte
}

type sshTunnelClient struct {
	dc sshDataChannel

	mu               sync.Mutex
	listener         net.Listener
	connections      map[string]*desktopSSHConnection
	info             SSHTunnelInfo
	progress         SSHProgress
	closedErr        error
	acceptDone       chan struct{}
	inbound          chan sshClientInboundMessage
	inboundStop      chan struct{}
	inboundDone      chan struct{}
	inboundCloseOnce sync.Once

	sendMu    sync.Mutex
	bufferLow chan struct{}

	connectionPath string
}

func newSSHTunnelClient(dc sshDataChannel) *sshTunnelClient {
	client := &sshTunnelClient{
		dc:          dc,
		bufferLow:   make(chan struct{}, 1),
		inbound:     make(chan sshClientInboundMessage, 64),
		inboundStop: make(chan struct{}),
		inboundDone: make(chan struct{}),
	}
	if dc != nil {
		dc.SetBufferedAmountLowThreshold(protocol.SSHBufferLowWater)
		dc.OnBufferedAmountLow(func() {
			select {
			case client.bufferLow <- struct{}{}:
			default:
			}
		})
	}
	go client.runInbound()
	return client
}

func (c *sshTunnelClient) Start(ctx context.Context, nodeID, username string, progress SSHProgress) (*SSHTunnelInfo, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	username = strings.TrimSpace(username)
	if !sshUsernamePattern.MatchString(username) {
		return nil, errors.New("SSH username must contain only letters, digits, dot, underscore, or hyphen")
	}
	if c.dc == nil {
		return nil, errors.New("SSH data channel is not ready")
	}

	c.mu.Lock()
	if c.closedErr != nil {
		err := c.closedErr
		c.mu.Unlock()
		return nil, err
	}
	if c.listener != nil {
		c.mu.Unlock()
		return nil, errors.New("SSH tunnel listener is already running")
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		c.mu.Unlock()
		return nil, fmt.Errorf("listen for local SSH client: %w", err)
	}
	address, ok := listener.Addr().(*net.TCPAddr)
	if !ok {
		_ = listener.Close()
		c.mu.Unlock()
		return nil, fmt.Errorf("unexpected SSH listener address %T", listener.Addr())
	}
	info := SSHTunnelInfo{
		State:     sshTunnelStateListening,
		Host:      "127.0.0.1",
		Port:      address.Port,
		Username:  username,
		HostAlias: sanitizeSSHHostAlias(nodeID),
		Command:   buildSSHCommand(nodeID, username, address.Port),
	}
	c.listener = listener
	c.connections = make(map[string]*desktopSSHConnection)
	c.progress = progress
	c.info = info
	c.acceptDone = make(chan struct{})
	acceptDone := c.acceptDone
	c.mu.Unlock()

	c.emit(info)
	go c.acceptLoop(listener, acceptDone)
	result := info
	return &result, nil
}

func (c *sshTunnelClient) Stop() error {
	return c.stop(nil, false)
}

func (c *sshTunnelClient) Close() error {
	err := c.stop(errors.New("SSH tunnel client is closed"), true)
	c.closeInbound()
	return err
}

func (c *sshTunnelClient) closeWithError(err error) error {
	if err == nil {
		err = errors.New("SSH tunnel client is closed")
	}
	stopErr := c.stop(err, true)
	c.closeInbound()
	return stopErr
}

func (c *sshTunnelClient) SetConnectionPath(path string) {
	c.mu.Lock()
	info := c.info
	info.ConnectionPath = path
	c.info = info
	c.mu.Unlock()
	c.emit(info)
}

func (c *sshTunnelClient) EnterReconnecting() {
	c.mu.Lock()
	if c.closedErr != nil || c.listener == nil {
		c.mu.Unlock()
		return
	}
	connections := c.detachConnectionsLocked()
	info := c.info
	info.State = sshTunnelStateReconnecting
	info.Error = ""
	c.info = info
	c.mu.Unlock()

	for _, connection := range connections {
		c.closeConnection(connection, false, "")
	}
	c.emit(info)
}

func (c *sshTunnelClient) ExitReconnecting() {
	c.mu.Lock()
	if c.closedErr != nil || c.listener == nil {
		c.mu.Unlock()
		return
	}
	info := c.info
	if info.State == sshTunnelStateReconnecting {
		info.State = sshTunnelStateListening
		info.Error = ""
		c.info = info
	}
	c.mu.Unlock()
	c.emit(info)
}

func (c *sshTunnelClient) enqueueInbound(raw []byte, isString bool) bool {
	c.mu.Lock()
	closed := c.closedErr != nil
	c.mu.Unlock()
	if closed {
		return false
	}
	message := sshClientInboundMessage{
		isString: isString,
		data:     append([]byte(nil), raw...),
	}
	select {
	case c.inbound <- message:
		return true
	default:
		return false
	}
}

func (c *sshTunnelClient) runInbound() {
	defer close(c.inboundDone)
	for {
		select {
		case <-c.inboundStop:
			return
		case message := <-c.inbound:
			var err error
			if message.isString {
				err = c.handleText(message.data)
			} else {
				err = c.handleBinary(message.data)
			}
			if err != nil {
				_ = c.stop(err, true)
				return
			}
		}
	}
}

func (c *sshTunnelClient) closeInbound() {
	c.inboundCloseOnce.Do(func() {
		close(c.inboundStop)
		<-c.inboundDone
	})
}

func (c *sshTunnelClient) stop(closeErr error, permanent bool) error {
	c.mu.Lock()
	listener := c.listener
	connections := c.detachConnectionsLocked()
	acceptDone := c.acceptDone
	c.listener = nil
	c.acceptDone = nil
	if permanent && c.closedErr == nil {
		c.closedErr = closeErr
	}
	info := c.info
	info.State = sshTunnelStateStopped
	if closeErr != nil && !errors.Is(closeErr, net.ErrClosed) {
		info.Error = closeErr.Error()
	}
	c.info = info
	c.mu.Unlock()

	if listener != nil {
		_ = listener.Close()
	}
	for _, connection := range connections {
		c.closeConnection(connection, !permanent, "")
	}
	if acceptDone != nil {
		<-acceptDone
	}
	c.emit(info)
	return nil
}

func (c *sshTunnelClient) acceptLoop(listener net.Listener, done chan struct{}) {
	defer close(done)
	for {
		conn, err := listener.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			c.updateState(sshTunnelStateFailed, err.Error())
			return
		}
		c.beginConnection(conn)
	}
}

func (c *sshTunnelClient) beginConnection(conn net.Conn) {
	id, err := protocol.NewSSHTunnelID()
	if err != nil {
		_ = conn.Close()
		c.updateState(sshTunnelStateFailed, err.Error())
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	connection := &desktopSSHConnection{
		id:     id,
		conn:   conn,
		ctx:    ctx,
		cancel: cancel,
	}

	c.mu.Lock()
	if c.listener == nil || c.closedErr != nil {
		c.mu.Unlock()
		cancel()
		_ = conn.Close()
		return
	}
	c.connections[connection.id] = connection
	info := c.info
	info.State = sshTunnelStateConnecting
	info.Error = ""
	c.info = info
	c.mu.Unlock()
	c.emit(info)

	if err := c.sendEnvelope(protocol.NewEnvelope(protocol.SSHOpenRequestType, id, protocol.SSHOpenRequestPayload{
		ClientVersion: "p2peer-desktop/1",
	})); err != nil {
		c.finishConnection(connection, false, err)
	}
}

func (c *sshTunnelClient) handleText(raw []byte) error {
	message, err := protocol.Decode(raw)
	if err != nil {
		return err
	}
	if err := protocol.ValidateSSHEnvelope(*message); err != nil {
		return err
	}

	connection := c.activeConnection(message.RequestID)
	if connection == nil {
		return nil
	}
	switch message.Type {
	case protocol.SSHOpenAcceptedType:
		c.mu.Lock()
		if c.connections[connection.id] == connection && !connection.accepted {
			connection.accepted = true
			info := c.info
			info.State = sshTunnelStateConnected
			info.Error = ""
			c.info = info
			c.mu.Unlock()
			c.emit(info)
			go c.copyLocalToDataChannel(connection)
			return nil
		}
		c.mu.Unlock()
		return nil
	case protocol.SSHCloseType:
		c.finishConnection(connection, false, nil)
		return nil
	case protocol.SSHErrorType:
		messageText := "remote SSH tunnel error"
		if message.Error != nil && strings.TrimSpace(message.Error.Message) != "" {
			messageText = message.Error.Message
		}
		c.finishConnection(connection, false, errors.New(messageText))
		return nil
	default:
		return nil
	}
}

func (c *sshTunnelClient) handleBinary(raw []byte) error {
	frame, err := protocol.DecodeSSHData(raw)
	if err != nil {
		return err
	}
	connection := c.activeConnection(frame.TunnelID)
	if connection == nil {
		return nil
	}
	if err := writeAllSSH(connection.conn, frame.Data); err != nil {
		c.finishConnection(connection, true, err)
		return err
	}
	return nil
}

func (c *sshTunnelClient) copyLocalToDataChannel(connection *desktopSSHConnection) {
	buffer := make([]byte, protocol.SSHDataMaxSize)
	for {
		n, err := connection.conn.Read(buffer)
		if n > 0 {
			frame, encodeErr := protocol.EncodeSSHData(connection.id, buffer[:n])
			if encodeErr != nil {
				c.finishConnection(connection, true, encodeErr)
				return
			}
			if sendErr := c.sendBinary(connection, frame); sendErr != nil {
				c.finishConnection(connection, false, sendErr)
				return
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, net.ErrClosed) {
				c.finishConnection(connection, true, nil)
			} else {
				c.finishConnection(connection, true, err)
			}
			return
		}
	}
}

func (c *sshTunnelClient) sendBinary(connection *desktopSSHConnection, raw []byte) error {
	if err := connection.ctx.Err(); err != nil {
		return err
	}
	for c.dc.BufferedAmount() > protocol.SSHBufferHighWater {
		select {
		case <-connection.ctx.Done():
			return connection.ctx.Err()
		case <-c.bufferLow:
		}
	}
	c.sendMu.Lock()
	defer c.sendMu.Unlock()
	if err := connection.ctx.Err(); err != nil {
		return err
	}
	return c.dc.Send(raw)
}

func (c *sshTunnelClient) sendEnvelope(envelope protocol.Envelope) error {
	raw, err := protocol.Encode(envelope)
	if err != nil {
		return err
	}
	c.sendMu.Lock()
	defer c.sendMu.Unlock()
	return c.dc.SendText(string(raw))
}

func (c *sshTunnelClient) finishConnection(connection *desktopSSHConnection, notify bool, connectionErr error) {
	if connection == nil {
		return
	}
	connection.closeOnce.Do(func() {
		connection.cancel()
		_ = connection.conn.Close()
		if notify {
			reason := "client_closed"
			if connectionErr != nil {
				reason = connectionErr.Error()
			}
			_ = c.sendEnvelope(protocol.NewEnvelope(protocol.SSHCloseType, connection.id, protocol.SSHClosePayload{Reason: reason}))
		}
		c.mu.Lock()
		delete(c.connections, connection.id)
		info := c.info
		if len(c.connections) > 0 {
			if c.hasAcceptedConnectionLocked() {
				info.State = sshTunnelStateConnected
			} else {
				info.State = sshTunnelStateConnecting
			}
			info.Error = ""
		} else if connectionErr != nil && c.listener != nil {
			info.State = sshTunnelStateListening
			info.Error = connectionErr.Error()
		} else if connectionErr != nil {
			info.State = sshTunnelStateFailed
			info.Error = connectionErr.Error()
		} else if c.listener != nil {
			info.State = sshTunnelStateListening
			info.Error = ""
		} else {
			info.State = sshTunnelStateStopped
		}
		c.info = info
		c.mu.Unlock()
		c.emit(info)
	})
}

func (c *sshTunnelClient) closeConnection(connection *desktopSSHConnection, notify bool, reason string) {
	var err error
	if reason != "" {
		err = errors.New(reason)
	}
	c.finishConnection(connection, notify, err)
}

func (c *sshTunnelClient) activeConnection(id string) *desktopSSHConnection {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.connections[id]
}

func (c *sshTunnelClient) detachConnectionsLocked() []*desktopSSHConnection {
	connections := make([]*desktopSSHConnection, 0, len(c.connections))
	for _, connection := range c.connections {
		connections = append(connections, connection)
	}
	c.connections = make(map[string]*desktopSSHConnection)
	return connections
}

func (c *sshTunnelClient) hasAcceptedConnectionLocked() bool {
	for _, connection := range c.connections {
		if connection.accepted {
			return true
		}
	}
	return false
}

func (c *sshTunnelClient) updateState(state, errorText string) {
	c.mu.Lock()
	info := c.info
	info.State = state
	info.Error = errorText
	c.info = info
	c.mu.Unlock()
	c.emit(info)
}

func (c *sshTunnelClient) emit(info SSHTunnelInfo) {
	c.mu.Lock()
	progress := c.progress
	c.mu.Unlock()
	if progress != nil {
		progress(info)
	}
}

func buildSSHCommand(nodeID, username string, port int) string {
	alias := sanitizeSSHHostAlias(nodeID)
	return fmt.Sprintf("ssh -o HostKeyAlias=%s -p %d %s@127.0.0.1", alias, port, username)
}

func sanitizeSSHHostAlias(nodeID string) string {
	nodeID = strings.TrimSpace(nodeID)
	if nodeID == "" {
		return "p2peer-home"
	}
	var builder strings.Builder
	builder.WriteString("p2peer-")
	for _, value := range nodeID {
		switch {
		case value >= 'a' && value <= 'z', value >= 'A' && value <= 'Z', value >= '0' && value <= '9', value == '.', value == '_', value == '-':
			builder.WriteRune(value)
		default:
			builder.WriteByte('-')
		}
	}
	return builder.String()
}

func writeAllSSH(writer io.Writer, data []byte) error {
	for len(data) > 0 {
		n, err := writer.Write(data)
		if err != nil {
			return err
		}
		if n <= 0 {
			return io.ErrShortWrite
		}
		data = data[n:]
	}
	return nil
}
