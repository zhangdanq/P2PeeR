package webrtc

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/zth/p2peer/apps/shared/protocol"
)

const (
	defaultSSHTarget           = "127.0.0.1:22"
	defaultSSHConnectTimeout   = 5 * time.Second
	defaultSSHInboundQueueSize = 64
	defaultSSHWriteQueueSize   = 64
)

type sshDataChannel interface {
	Send([]byte) error
	SendText(string) error
	BufferedAmount() uint64
	SetBufferedAmountLowThreshold(uint64)
	OnBufferedAmountLow(func())
}

type sshDialFunc func(ctx context.Context, network, address string) (net.Conn, error)

type sshInboundMessage struct {
	ch       sshDataChannel
	isString bool
	data     []byte
}

type nodeSSHHandler struct {
	target string
	dial   sshDialFunc

	mu        sync.Mutex
	tunnels   map[string]*nodeSSHTunnel
	closed    bool
	inbound   chan sshInboundMessage
	stop      chan struct{}
	done      chan struct{}
	closeOnce sync.Once

	sendMu    sync.Mutex
	bufferLow chan struct{}
}

type nodeSSHTunnel struct {
	id         string
	ch         sshDataChannel
	conn       net.Conn
	ctx        context.Context
	cancel     context.CancelFunc
	writeQueue chan []byte
	closeOnce  sync.Once
}

func newNodeSSHHandler(target string, dial sshDialFunc) *nodeSSHHandler {
	if strings.TrimSpace(target) == "" {
		target = defaultSSHTarget
	}
	if dial == nil {
		dialer := &net.Dialer{Timeout: defaultSSHConnectTimeout}
		dial = dialer.DialContext
	}

	handler := &nodeSSHHandler{
		target:    target,
		dial:      dial,
		inbound:   make(chan sshInboundMessage, defaultSSHInboundQueueSize),
		stop:      make(chan struct{}),
		done:      make(chan struct{}),
		bufferLow: make(chan struct{}, 1),
	}
	go handler.run()
	return handler
}

func (h *nodeSSHHandler) Bind(ch sshDataChannel) {
	if h == nil || ch == nil {
		return
	}
	ch.SetBufferedAmountLowThreshold(protocol.SSHBufferLowWater)
	ch.OnBufferedAmountLow(func() {
		select {
		case h.bufferLow <- struct{}{}:
		default:
		}
	})
}

func (h *nodeSSHHandler) Enqueue(ch sshDataChannel, isString bool, raw []byte) error {
	if h == nil {
		return errors.New("SSH handler is not configured")
	}
	message := sshInboundMessage{
		ch:       ch,
		isString: isString,
		data:     append([]byte(nil), raw...),
	}

	h.mu.Lock()
	closed := h.closed
	h.mu.Unlock()
	if closed {
		return errors.New("SSH handler is closed")
	}

	select {
	case h.inbound <- message:
		return nil
	default:
		return errors.New("SSH inbound queue is full")
	}
}

func (h *nodeSSHHandler) Close() error {
	if h == nil {
		return nil
	}
	h.closeOnce.Do(func() {
		h.mu.Lock()
		h.closed = true
		tunnels := h.detachTunnelsLocked()
		close(h.stop)
		h.mu.Unlock()
		for _, tunnel := range tunnels {
			h.closeTunnel(tunnel)
		}
	})
	<-h.done
	return nil
}

func (h *nodeSSHHandler) run() {
	defer close(h.done)
	for {
		select {
		case <-h.stop:
			return
		case message := <-h.inbound:
			if message.isString {
				h.handleText(message.ch, message.data)
			} else {
				h.handleBinary(message.ch, message.data)
			}
		}
	}
}

func (h *nodeSSHHandler) handleText(ch sshDataChannel, raw []byte) {
	message, err := protocol.Decode(raw)
	if err != nil {
		return
	}
	if err := protocol.ValidateSSHEnvelope(*message); err != nil {
		return
	}

	switch message.Type {
	case protocol.SSHOpenRequestType:
		h.handleOpen(ch, message.RequestID)
	case protocol.SSHCloseType:
		h.handleClose(message.RequestID)
	}
}

func (h *nodeSSHHandler) handleOpen(ch sshDataChannel, tunnelID string) {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		_ = h.sendError(ch, tunnelID, "ssh_closed", "SSH handler is closed")
		return
	}
	h.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), defaultSSHConnectTimeout)
	conn, err := h.dial(ctx, "tcp", h.target)
	cancel()
	if err != nil {
		_ = h.sendError(ch, tunnelID, "ssh_connect_failed", err.Error())
		return
	}

	tunnelCtx, tunnelCancel := context.WithCancel(context.Background())
	tunnel := &nodeSSHTunnel{
		id:         tunnelID,
		ch:         ch,
		conn:       conn,
		ctx:        tunnelCtx,
		cancel:     tunnelCancel,
		writeQueue: make(chan []byte, defaultSSHWriteQueueSize),
	}

	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		h.closeTunnel(tunnel)
		_ = h.sendError(ch, tunnelID, "ssh_closed", "SSH handler is closed")
		return
	}
	if h.tunnels == nil {
		h.tunnels = make(map[string]*nodeSSHTunnel)
	}
	if h.tunnels[tunnelID] != nil {
		h.mu.Unlock()
		h.closeTunnel(tunnel)
		_ = h.sendError(ch, tunnelID, "ssh_exists", "SSH tunnel already exists")
		return
	}
	h.tunnels[tunnelID] = tunnel
	h.mu.Unlock()

	if err := h.sendEnvelope(ch, protocol.NewEnvelope(protocol.SSHOpenAcceptedType, tunnelID, protocol.SSHOpenAcceptedPayload{
		Service: "ssh",
	})); err != nil {
		h.finishTunnel(tunnel, false, "")
		return
	}
	go h.copyDataChannelToTCP(tunnel)
	go h.copyTCPToDataChannel(tunnel)
}

func (h *nodeSSHHandler) handleClose(tunnelID string) {
	tunnel := h.activeTunnel(tunnelID)
	if tunnel == nil {
		return
	}
	h.finishTunnel(tunnel, false, "")
}

func (h *nodeSSHHandler) handleBinary(ch sshDataChannel, raw []byte) {
	frame, err := protocol.DecodeSSHData(raw)
	if err != nil {
		return
	}
	tunnel := h.activeTunnel(frame.TunnelID)
	if tunnel == nil || tunnel.ch != ch {
		_ = h.sendError(ch, frame.TunnelID, "ssh_not_open", "SSH tunnel is not open")
		return
	}
	select {
	case <-tunnel.ctx.Done():
		return
	case tunnel.writeQueue <- frame.Data:
		return
	default:
		h.finishTunnel(tunnel, true, "loopback_write_queue_overflow")
	}
}

func (h *nodeSSHHandler) copyDataChannelToTCP(tunnel *nodeSSHTunnel) {
	for {
		select {
		case <-tunnel.ctx.Done():
			return
		case data := <-tunnel.writeQueue:
			if err := writeAll(tunnel.conn, data); err != nil {
				h.finishTunnel(tunnel, true, err.Error())
				return
			}
		}
	}
}

func (h *nodeSSHHandler) copyTCPToDataChannel(tunnel *nodeSSHTunnel) {
	buffer := make([]byte, protocol.SSHDataMaxSize)
	for {
		n, err := tunnel.conn.Read(buffer)
		if n > 0 {
			frame, encodeErr := protocol.EncodeSSHData(tunnel.id, buffer[:n])
			if encodeErr != nil {
				h.finishTunnel(tunnel, true, encodeErr.Error())
				return
			}
			if sendErr := h.sendBinary(tunnel, frame); sendErr != nil {
				h.finishTunnel(tunnel, false, "")
				return
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				h.finishTunnel(tunnel, true, "remote_closed")
			} else {
				h.finishTunnel(tunnel, true, err.Error())
			}
			return
		}
	}
}

func (h *nodeSSHHandler) sendBinary(tunnel *nodeSSHTunnel, raw []byte) error {
	if err := tunnel.ctx.Err(); err != nil {
		return err
	}
	if err := h.waitForBuffer(tunnel.ctx, tunnel.ch); err != nil {
		return err
	}
	h.sendMu.Lock()
	defer h.sendMu.Unlock()
	if err := tunnel.ctx.Err(); err != nil {
		return err
	}
	return tunnel.ch.Send(raw)
}

func (h *nodeSSHHandler) waitForBuffer(ctx context.Context, ch sshDataChannel) error {
	for ch.BufferedAmount() > protocol.SSHBufferHighWater {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-h.stop:
			return errors.New("SSH handler closed")
		case <-h.bufferLow:
		}
	}
	return nil
}

func (h *nodeSSHHandler) sendEnvelope(ch sshDataChannel, envelope protocol.Envelope) error {
	raw, err := protocol.Encode(envelope)
	if err != nil {
		return err
	}
	h.sendMu.Lock()
	defer h.sendMu.Unlock()
	return ch.SendText(string(raw))
}

func (h *nodeSSHHandler) sendError(ch sshDataChannel, tunnelID, code, message string) error {
	return h.sendEnvelope(ch, protocol.Envelope{
		Type:      protocol.SSHErrorType,
		RequestID: tunnelID,
		Error: &protocol.ErrorBody{
			Code:    code,
			Message: message,
		},
	})
}

func (h *nodeSSHHandler) activeTunnel(tunnelID string) *nodeSSHTunnel {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.tunnels[tunnelID]
}

func (h *nodeSSHHandler) CloseChannel(ch sshDataChannel) {
	if h == nil || ch == nil {
		return
	}
	h.mu.Lock()
	tunnels := make([]*nodeSSHTunnel, 0)
	for _, tunnel := range h.tunnels {
		if tunnel.ch == ch {
			tunnels = append(tunnels, tunnel)
		}
	}
	h.mu.Unlock()
	for _, tunnel := range tunnels {
		h.finishTunnel(tunnel, false, "")
	}
}

func (h *nodeSSHHandler) finishTunnel(tunnel *nodeSSHTunnel, notify bool, reason string) {
	if tunnel == nil {
		return
	}
	tunnel.closeOnce.Do(func() {
		tunnel.cancel()
		h.mu.Lock()
		delete(h.tunnels, tunnel.id)
		h.mu.Unlock()
		_ = tunnel.conn.Close()
		if notify {
			_ = h.sendEnvelope(tunnel.ch, protocol.NewEnvelope(protocol.SSHCloseType, tunnel.id, protocol.SSHClosePayload{Reason: reason}))
		}
	})
}

func (h *nodeSSHHandler) detachTunnelsLocked() []*nodeSSHTunnel {
	tunnels := make([]*nodeSSHTunnel, 0, len(h.tunnels))
	for _, tunnel := range h.tunnels {
		tunnels = append(tunnels, tunnel)
	}
	h.tunnels = make(map[string]*nodeSSHTunnel)
	return tunnels
}

func (h *nodeSSHHandler) closeTunnel(tunnel *nodeSSHTunnel) {
	h.finishTunnel(tunnel, false, "")
}

func writeAll(writer io.Writer, data []byte) error {
	for len(data) > 0 {
		n, err := writer.Write(data)
		if err != nil {
			return err
		}
		if n <= 0 {
			return fmt.Errorf("short write")
		}
		data = data[n:]
	}
	return nil
}
