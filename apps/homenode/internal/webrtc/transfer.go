package webrtc

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	hometransfer "github.com/zth/p2peer/apps/homenode/internal/transfer"
	"github.com/zth/p2peer/apps/shared/protocol"
)

type transferDataChannel interface {
	Send([]byte) error
	SendText(string) error
	BufferedAmount() uint64
	SetBufferedAmountLowThreshold(uint64)
	OnBufferedAmountLow(func())
}

const (
	defaultTransferInboundQueueSize = 1024
	defaultTransferIdleTimeout      = 30 * time.Second
)

type nodeTransferHandlerOption func(*nodeTransferHandlerConfig)

type nodeTransferHandlerConfig struct {
	inboundQueueSize int
	idleTimeout      time.Duration
}

func withTransferInboundQueueSize(size int) nodeTransferHandlerOption {
	return func(config *nodeTransferHandlerConfig) {
		if size > 0 {
			config.inboundQueueSize = size
		}
	}
}

func withTransferIdleTimeout(timeout time.Duration) nodeTransferHandlerOption {
	return func(config *nodeTransferHandlerConfig) {
		if timeout > 0 {
			config.idleTimeout = timeout
		}
	}
}

type transferInboundMessage struct {
	ch       transferDataChannel
	isString bool
	data     []byte
}

type nodeTransferHandler struct {
	mediaRoot string

	mu            sync.Mutex
	store         *hometransfer.Store
	current       *activeTransfer
	closed        bool
	closeDone     chan struct{}
	closeErr      error
	inbound       chan transferInboundMessage
	overflow      chan transferInboundMessage
	stopWorker    chan struct{}
	workerDone    chan struct{}
	workerStarted bool
	idleTimeout   time.Duration
}

type activeTransfer struct {
	id        string
	operation string
	ch        transferDataChannel
	upload    *uploadTransferState
	download  *downloadTransferState
	idleTimer *time.Timer
}

type uploadTransferState struct {
	upload      *hometransfer.Upload
	logicalPath string
	expected    int64
	received    int64
}

type downloadTransferState struct {
	file       *os.File
	size       int64
	acked      int64
	finish     protocol.FileFinishPayload
	finishSent bool
	ctx        context.Context
	cancel     context.CancelFunc
	done       chan struct{}
}

func newNodeTransferHandler(mediaRoot string, opts ...nodeTransferHandlerOption) *nodeTransferHandler {
	config := nodeTransferHandlerConfig{
		inboundQueueSize: defaultTransferInboundQueueSize,
		idleTimeout:      defaultTransferIdleTimeout,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&config)
		}
	}

	return &nodeTransferHandler{
		mediaRoot:   strings.TrimSpace(mediaRoot),
		closeDone:   make(chan struct{}),
		inbound:     make(chan transferInboundMessage, config.inboundQueueSize),
		overflow:    make(chan transferInboundMessage, 1),
		stopWorker:  make(chan struct{}),
		workerDone:  make(chan struct{}),
		idleTimeout: config.idleTimeout,
	}
}

func (h *nodeTransferHandler) Close() error {
	if h == nil {
		return nil
	}

	h.mu.Lock()
	if h.closed {
		done := h.closeDone
		h.mu.Unlock()
		<-done
		h.mu.Lock()
		err := h.closeErr
		h.mu.Unlock()
		return err
	}
	h.closed = true
	close(h.stopWorker)
	workerStarted := h.workerStarted
	h.mu.Unlock()

	if workerStarted {
		<-h.workerDone
	}

	h.mu.Lock()
	current := h.current
	if current != nil {
		stopTransferTimer(current)
	}
	h.current = nil
	store := h.store
	h.store = nil
	h.mu.Unlock()

	err := h.cleanupTransfer(current)
	if store != nil {
		err = errors.Join(err, store.Close())
	}

	h.mu.Lock()
	h.closeErr = err
	close(h.closeDone)
	h.mu.Unlock()
	return err
}

func (h *nodeTransferHandler) Enqueue(ch transferDataChannel, isString bool, raw []byte) error {
	message := transferInboundMessage{
		ch:       ch,
		isString: isString,
		data:     append([]byte(nil), raw...),
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return errors.New("transfer handler is closed")
	}
	if !h.workerStarted {
		h.workerStarted = true
		go h.runWorker()
	}

	select {
	case h.inbound <- message:
		return nil
	default:
		select {
		case h.overflow <- message:
		default:
		}
		return errors.New("transfer inbound queue is full")
	}
}

func (h *nodeTransferHandler) runWorker() {
	defer close(h.workerDone)

	for {
		select {
		case <-h.stopWorker:
			return
		default:
		}

		select {
		case overflow := <-h.overflow:
			h.handleQueueOverflow(overflow)
			continue
		default:
		}

		select {
		case <-h.stopWorker:
			return
		case overflow := <-h.overflow:
			h.handleQueueOverflow(overflow)
		case message := <-h.inbound:
			if message.isString {
				_ = h.HandleText(message.ch, message.data)
			} else {
				_ = h.HandleBinary(message.ch, message.data)
			}
		case <-h.idleTimerChannel():
			h.handleIdleTimeout()
		}
	}
}

func (h *nodeTransferHandler) handleQueueOverflow(message transferInboundMessage) {
	for {
		select {
		case <-h.inbound:
		default:
			_ = h.failCurrent(message.ch, "", "transfer_busy", "transfer inbound queue overflow")
			return
		}
	}
}

func (h *nodeTransferHandler) idleTimerChannel() <-chan time.Time {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.current == nil || h.current.idleTimer == nil {
		return nil
	}
	return h.current.idleTimer.C
}

func (h *nodeTransferHandler) handleIdleTimeout() {
	current := h.getCurrent()
	if current == nil {
		return
	}
	_ = h.failCurrent(current.ch, current.id, "transfer_timeout", "transfer idle timeout")
}

func (h *nodeTransferHandler) HandleText(ch transferDataChannel, raw []byte) error {
	msg, err := protocol.Decode(raw)
	if err != nil {
		return h.failCurrent(ch, "", "invalid_frame", fmt.Sprintf("decode transfer envelope: %v", err))
	}
	if err := protocol.ValidateFileEnvelope(*msg); err != nil {
		return h.failCurrent(ch, msg.RequestID, "invalid_frame", err.Error())
	}

	switch msg.Type {
	case protocol.FileOpenRequestType:
		return h.handleOpenRequest(ch, *msg)
	case protocol.FileAckType:
		return h.handleAck(ch, *msg)
	case protocol.FileFinishType:
		return h.handleFinish(ch, *msg)
	case protocol.FileCompleteType:
		return h.handleComplete(ch, *msg)
	case protocol.FileCancelType:
		return h.handleCancel(*msg)
	case protocol.FileErrorType:
		return h.handlePeerError(*msg)
	default:
		return h.failCurrent(ch, msg.RequestID, "invalid_frame", fmt.Sprintf("unsupported transfer message type %q", msg.Type))
	}
}

func (h *nodeTransferHandler) HandleBinary(ch transferDataChannel, raw []byte) error {
	chunk, err := protocol.DecodeFileChunk(raw)
	if err != nil {
		return h.failCurrent(ch, "", "invalid_frame", err.Error())
	}

	current := h.getCurrent()
	if current == nil {
		return h.sendError(ch, chunk.TransferID, "invalid_frame", "no active transfer")
	}
	if current.id != chunk.TransferID || current.upload == nil {
		return h.failCurrent(ch, current.id, "invalid_frame", fmt.Sprintf("unexpected chunk for transfer %q", chunk.TransferID))
	}
	if int64(chunk.Offset) != current.upload.received {
		return h.failCurrent(ch, current.id, "offset_mismatch", fmt.Sprintf("received offset %d, want %d", chunk.Offset, current.upload.received))
	}
	if int64(len(chunk.Data)) > current.upload.expected-current.upload.received {
		return h.failCurrent(ch, current.id, "size_mismatch", fmt.Sprintf(
			"upload chunk would exceed declared size %d",
			current.upload.expected,
		))
	}

	n, err := current.upload.upload.Write(chunk.Data)
	if err != nil {
		return h.failCurrent(ch, current.id, "io_failed", fmt.Sprintf("write upload chunk: %v", err))
	}
	if n != len(chunk.Data) {
		return h.failCurrent(ch, current.id, "io_failed", fmt.Sprintf("short upload write: wrote %d of %d bytes", n, len(chunk.Data)))
	}

	h.mu.Lock()
	if h.current != nil && h.current.id == current.id && h.current.upload != nil {
		h.current.upload.received += int64(n)
		current.upload.received = h.current.upload.received
	}
	received := current.upload.received
	h.mu.Unlock()

	h.resetIdle(current.id)
	if received != current.upload.expected && received%protocol.FileAckInterval != 0 {
		return nil
	}
	return h.sendEnvelope(ch, protocol.NewEnvelope(protocol.FileAckType, current.id, protocol.FileAckPayload{
		ReceivedBytes: received,
	}))
}

func (h *nodeTransferHandler) handleOpenRequest(ch transferDataChannel, msg protocol.Envelope) error {
	if current := h.getCurrent(); current != nil {
		return h.sendError(ch, msg.RequestID, "transfer_busy", fmt.Sprintf("transfer %q is already active", current.id))
	}

	var payload protocol.FileOpenRequestPayload
	if err := msg.DecodePayload(&payload); err != nil {
		return h.sendError(ch, msg.RequestID, "invalid_frame", fmt.Sprintf("decode file open payload: %v", err))
	}

	switch payload.Operation {
	case protocol.FileOperationUpload:
		return h.startUpload(ch, msg.RequestID, payload)
	case protocol.FileOperationDownload:
		return h.startDownload(ch, msg.RequestID, payload)
	default:
		return h.sendError(ch, msg.RequestID, "invalid_frame", fmt.Sprintf("unsupported file operation %q", payload.Operation))
	}
}

func (h *nodeTransferHandler) startUpload(ch transferDataChannel, transferID string, payload protocol.FileOpenRequestPayload) error {
	if payload.SizeBytes < 0 {
		return h.sendError(ch, transferID, "invalid_frame", "upload size must be non-negative")
	}

	store, err := h.ensureStore()
	if err != nil {
		return h.sendError(ch, transferID, classifyTransferError(err), err.Error())
	}
	upload, err := store.BeginUpload(payload.Path, transferID)
	if err != nil {
		return h.sendError(ch, transferID, classifyTransferError(err), err.Error())
	}

	active := &activeTransfer{
		id:        transferID,
		operation: protocol.FileOperationUpload,
		ch:        ch,
		upload: &uploadTransferState{
			upload:      upload,
			logicalPath: payload.Path,
			expected:    payload.SizeBytes,
		},
	}
	if err := h.setCurrent(active); err != nil {
		_ = upload.Abort()
		return h.sendError(ch, transferID, "transfer_busy", err.Error())
	}

	if err := h.sendEnvelope(ch, protocol.NewEnvelope(protocol.FileOpenAcceptedType, transferID, protocol.FileOpenAcceptedPayload{
		Path:      payload.Path,
		SizeBytes: payload.SizeBytes,
		ChunkSize: protocol.FileChunkSize,
	})); err != nil {
		return errors.Join(err, h.abortTransfer(active))
	}
	return nil
}

func (h *nodeTransferHandler) startDownload(ch transferDataChannel, transferID string, payload protocol.FileOpenRequestPayload) error {
	store, err := h.ensureStore()
	if err != nil {
		return h.sendError(ch, transferID, classifyTransferError(err), err.Error())
	}

	file, info, err := store.OpenDownload(payload.Path)
	if err != nil {
		return h.sendError(ch, transferID, classifyTransferError(err), err.Error())
	}

	ctx, cancel := context.WithCancel(context.Background())
	active := &activeTransfer{
		id:        transferID,
		operation: protocol.FileOperationDownload,
		ch:        ch,
		download: &downloadTransferState{
			file:   file,
			size:   info.Size(),
			ctx:    ctx,
			cancel: cancel,
			done:   make(chan struct{}),
		},
	}
	if err := h.setCurrent(active); err != nil {
		cancel()
		_ = file.Close()
		return h.sendError(ch, transferID, "transfer_busy", err.Error())
	}

	if err := h.sendEnvelope(ch, protocol.NewEnvelope(protocol.FileOpenAcceptedType, transferID, protocol.FileOpenAcceptedPayload{
		Path:      payload.Path,
		SizeBytes: info.Size(),
		ChunkSize: protocol.FileChunkSize,
	})); err != nil {
		return errors.Join(err, h.abortTransfer(active))
	}

	go h.streamDownload(active)
	return nil
}

func (h *nodeTransferHandler) handleAck(ch transferDataChannel, msg protocol.Envelope) error {
	current := h.getCurrent()
	if current == nil {
		return h.sendError(ch, msg.RequestID, "invalid_frame", "no active transfer")
	}
	if current.id != msg.RequestID || current.download == nil {
		return h.failCurrent(ch, current.id, "invalid_frame", fmt.Sprintf("unexpected ACK for transfer %q", msg.RequestID))
	}

	var payload protocol.FileAckPayload
	if err := msg.DecodePayload(&payload); err != nil {
		return h.failCurrent(ch, current.id, "invalid_frame", fmt.Sprintf("decode ACK payload: %v", err))
	}
	if payload.ReceivedBytes < current.download.acked || payload.ReceivedBytes > current.download.size {
		return h.failCurrent(ch, current.id, "invalid_frame", fmt.Sprintf("received ACK bytes %d out of range", payload.ReceivedBytes))
	}

	h.mu.Lock()
	if h.current != nil && h.current.id == current.id && h.current.download != nil {
		h.current.download.acked = payload.ReceivedBytes
	}
	h.mu.Unlock()
	h.resetIdle(current.id)
	return nil
}

func (h *nodeTransferHandler) handleFinish(ch transferDataChannel, msg protocol.Envelope) error {
	current := h.getCurrent()
	if current == nil {
		return h.sendError(ch, msg.RequestID, "invalid_frame", "no active transfer")
	}
	if current.id != msg.RequestID || current.upload == nil {
		return h.failCurrent(ch, current.id, "invalid_frame", fmt.Sprintf("unexpected finish for transfer %q", msg.RequestID))
	}

	var payload protocol.FileFinishPayload
	if err := msg.DecodePayload(&payload); err != nil {
		return h.failCurrent(ch, current.id, "invalid_frame", fmt.Sprintf("decode finish payload: %v", err))
	}
	if payload.SizeBytes != current.upload.expected || current.upload.received != current.upload.expected {
		return h.failCurrent(ch, current.id, "size_mismatch", fmt.Sprintf(
			"upload finish size = %d, received = %d, expected = %d",
			payload.SizeBytes,
			current.upload.received,
			current.upload.expected,
		))
	}
	if !isCanonicalSHA256(payload.SHA256) {
		return h.failCurrent(ch, current.id, "invalid_frame", "SHA-256 must be 64 lowercase hexadecimal characters")
	}
	h.resetIdle(current.id)
	if err := current.upload.upload.Commit(payload.SizeBytes, payload.SHA256); err != nil {
		return h.failCurrent(ch, current.id, classifyTransferError(err), err.Error())
	}

	storedPath, err := h.storedPath(current.upload.logicalPath)
	if err != nil {
		return h.failCurrent(ch, current.id, "io_failed", err.Error())
	}
	h.clearCurrent(current.id)
	return h.sendEnvelope(ch, protocol.NewEnvelope(protocol.FileCompleteType, current.id, protocol.FileCompletePayload{
		SizeBytes:  payload.SizeBytes,
		SHA256:     payload.SHA256,
		StoredPath: storedPath,
	}))
}

func (h *nodeTransferHandler) handleComplete(ch transferDataChannel, msg protocol.Envelope) error {
	current := h.getCurrent()
	if current == nil {
		return h.sendError(ch, msg.RequestID, "invalid_frame", "no active transfer")
	}
	if current.id != msg.RequestID || current.download == nil {
		return h.failCurrent(ch, current.id, "invalid_frame", fmt.Sprintf("unexpected complete for transfer %q", msg.RequestID))
	}

	var payload protocol.FileCompletePayload
	if err := msg.DecodePayload(&payload); err != nil {
		return h.failCurrent(ch, current.id, "invalid_frame", fmt.Sprintf("decode complete payload: %v", err))
	}
	if !current.download.finishSent {
		return h.failCurrent(ch, current.id, "invalid_frame", "download completion arrived before finish")
	}
	if payload.SizeBytes != current.download.finish.SizeBytes {
		return h.failCurrent(ch, current.id, "size_mismatch", fmt.Sprintf("download size = %d, want %d", current.download.finish.SizeBytes, payload.SizeBytes))
	}
	if payload.SHA256 != current.download.finish.SHA256 {
		return h.failCurrent(ch, current.id, "checksum_mismatch", fmt.Sprintf("download SHA-256 = %s, want %s", current.download.finish.SHA256, payload.SHA256))
	}

	h.resetIdle(current.id)
	active := h.takeCurrent(current.id)
	return h.cleanupTransfer(active)
}

func (h *nodeTransferHandler) handleCancel(msg protocol.Envelope) error {
	active := h.takeCurrent(msg.RequestID)
	return h.cleanupTransfer(active)
}

func (h *nodeTransferHandler) handlePeerError(msg protocol.Envelope) error {
	active := h.takeCurrent(msg.RequestID)
	return h.cleanupTransfer(active)
}

func (h *nodeTransferHandler) streamDownload(active *activeTransfer) {
	defer close(active.download.done)
	defer active.download.cancel()
	defer active.download.file.Close()

	hasher := sha256.New()
	buf := make([]byte, protocol.FileChunkSize)
	var sent uint64

	for {
		if err := active.download.ctx.Err(); err != nil {
			h.clearCurrent(active.id)
			return
		}

		n, err := active.download.file.Read(buf)
		if n > 0 {
			if err := waitForTransferWindow(active.download.ctx, active.ch); err != nil {
				h.clearCurrent(active.id)
				return
			}

			data := append([]byte(nil), buf[:n]...)
			if _, hashErr := hasher.Write(data); hashErr != nil {
				h.failDownload(active.id, active.ch, "io_failed", fmt.Sprintf("hash download chunk: %v", hashErr))
				return
			}
			frame, frameErr := protocol.EncodeFileChunk(active.id, sent, data)
			if frameErr != nil {
				h.failDownload(active.id, active.ch, "invalid_frame", frameErr.Error())
				return
			}
			if err := active.download.ctx.Err(); err != nil {
				h.clearCurrent(active.id)
				return
			}
			if sendErr := active.ch.Send(frame); sendErr != nil {
				h.failDownload(active.id, active.ch, "io_failed", fmt.Sprintf("send download chunk: %v", sendErr))
				return
			}
			sent += uint64(n)
		}

		switch {
		case errors.Is(err, io.EOF):
			finish := protocol.FileFinishPayload{
				SizeBytes: int64(sent),
				SHA256:    hex.EncodeToString(hasher.Sum(nil)),
			}
			h.mu.Lock()
			if h.current == nil || h.current.id != active.id || h.current.download == nil {
				h.mu.Unlock()
				return
			}
			h.current.download.finish = finish
			h.current.download.finishSent = true
			h.mu.Unlock()

			if err := active.download.ctx.Err(); err != nil {
				h.clearCurrent(active.id)
				return
			}
			if sendErr := h.sendEnvelope(active.ch, protocol.NewEnvelope(protocol.FileFinishType, active.id, finish)); sendErr != nil {
				h.failDownload(active.id, active.ch, "io_failed", fmt.Sprintf("send download finish: %v", sendErr))
			}
			return
		case err != nil:
			h.failDownload(active.id, active.ch, "io_failed", fmt.Sprintf("read download file: %v", err))
			return
		}
	}
}

func (h *nodeTransferHandler) ensureStore() (*hometransfer.Store, error) {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return nil, errors.New("transfer handler is closed")
	}
	if h.store != nil {
		store := h.store
		h.mu.Unlock()
		return store, nil
	}
	mediaRoot := h.mediaRoot
	h.mu.Unlock()

	if mediaRoot == "" {
		return nil, errors.New("media root is not configured")
	}
	store, err := hometransfer.OpenStore(mediaRoot)
	if err != nil {
		return nil, err
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		_ = store.Close()
		return nil, errors.New("transfer handler is closed")
	}
	if h.store != nil {
		_ = store.Close()
		return h.store, nil
	}
	h.store = store
	return store, nil
}

func (h *nodeTransferHandler) storedPath(logicalPath string) (string, error) {
	if strings.TrimSpace(logicalPath) == "" {
		return "", errors.New("stored path is empty")
	}
	root, err := filepath.Abs(h.mediaRoot)
	if err != nil {
		return "", fmt.Errorf("resolve shared root: %w", err)
	}
	target := filepath.Join(root, filepath.FromSlash(logicalPath))
	relative, err := filepath.Rel(root, target)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return "", errors.New("stored path escapes shared root")
	}
	return target, nil
}

func (h *nodeTransferHandler) getCurrent() *activeTransfer {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.current
}

func (h *nodeTransferHandler) setCurrent(active *activeTransfer) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return errors.New("transfer handler is closed")
	}
	if h.current != nil {
		return fmt.Errorf("transfer %q is already active", h.current.id)
	}
	active.idleTimer = time.NewTimer(h.idleTimeout)
	h.current = active
	return nil
}

func (h *nodeTransferHandler) clearCurrent(id string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.current != nil && h.current.id == id {
		stopTransferTimer(h.current)
		h.current = nil
	}
}

func (h *nodeTransferHandler) takeCurrent(id string) *activeTransfer {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.current == nil {
		return nil
	}
	if id != "" && h.current.id != id {
		return nil
	}
	current := h.current
	stopTransferTimer(current)
	h.current = nil
	return current
}

func (h *nodeTransferHandler) resetIdle(id string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.current == nil || h.current.id != id || h.current.idleTimer == nil {
		return
	}
	if !h.current.idleTimer.Stop() {
		select {
		case <-h.current.idleTimer.C:
		default:
		}
	}
	h.current.idleTimer.Reset(h.idleTimeout)
}

func stopTransferTimer(active *activeTransfer) {
	if active == nil || active.idleTimer == nil {
		return
	}
	if !active.idleTimer.Stop() {
		select {
		case <-active.idleTimer.C:
		default:
		}
	}
	active.idleTimer = nil
}

func (h *nodeTransferHandler) abortTransfer(active *activeTransfer) error {
	if active == nil {
		return nil
	}
	h.clearCurrent(active.id)
	return h.cleanupTransfer(active)
}

func (h *nodeTransferHandler) cleanupTransfer(active *activeTransfer) error {
	if active == nil {
		return nil
	}
	if active.upload != nil {
		return active.upload.upload.Abort()
	}
	if active.download != nil {
		active.download.cancel()
		<-active.download.done
		return nil
	}
	return nil
}

func (h *nodeTransferHandler) failCurrent(ch transferDataChannel, requestID, code, message string) error {
	active := h.takeCurrent("")
	if requestID == "" && active != nil {
		requestID = active.id
	}
	return errors.Join(h.cleanupTransfer(active), h.sendError(ch, requestID, code, message))
}

func (h *nodeTransferHandler) failDownload(transferID string, ch transferDataChannel, code, message string) {
	if active := h.takeCurrent(transferID); active != nil {
		_ = h.sendError(ch, transferID, code, message)
	}
}

func (h *nodeTransferHandler) sendEnvelope(ch transferDataChannel, msg protocol.Envelope) error {
	raw, err := protocol.Encode(msg)
	if err != nil {
		return fmt.Errorf("encode transfer envelope: %w", err)
	}
	if err := ch.SendText(string(raw)); err != nil {
		return fmt.Errorf("send transfer envelope: %w", err)
	}
	return nil
}

func (h *nodeTransferHandler) sendError(ch transferDataChannel, requestID, code, message string) error {
	return h.sendEnvelope(ch, protocol.Envelope{
		Type:      protocol.FileErrorType,
		RequestID: requestID,
		Error: &protocol.ErrorBody{
			Code:    code,
			Message: message,
		},
	})
}

func waitForTransferWindow(ctx context.Context, ch transferDataChannel) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if ch.BufferedAmount() <= protocol.FileBufferHighWater {
		return ctx.Err()
	}

	ready := make(chan struct{}, 1)
	ch.SetBufferedAmountLowThreshold(protocol.FileBufferLowWater)
	ch.OnBufferedAmountLow(func() {
		select {
		case ready <- struct{}{}:
		default:
		}
	})

	if ch.BufferedAmount() <= protocol.FileBufferLowWater {
		return ctx.Err()
	}

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-ready:
		return ctx.Err()
	}
}

func classifyTransferError(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, fs.ErrExist):
		return "file_exists"
	case errors.Is(err, fs.ErrNotExist), strings.Contains(err.Error(), "no such file"):
		return "file_not_found"
	case strings.Contains(err.Error(), "invalid logical path"):
		return "invalid_path"
	case strings.Contains(err.Error(), "not a regular file"):
		return "file_not_regular"
	case strings.Contains(err.Error(), "SHA-256"):
		return "checksum_mismatch"
	case strings.Contains(err.Error(), "size ="):
		return "size_mismatch"
	default:
		return "io_failed"
	}
}

func isCanonicalSHA256(value string) bool {
	if len(value) != sha256.Size*2 || value != strings.ToLower(value) {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}
