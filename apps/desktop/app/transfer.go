package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/zth/p2peer/apps/shared/protocol"
)

const (
	transferStateOpening      = "opening"
	transferStateTransferring = "transferring"
	transferStateVerifying    = "verifying"
	transferStateCommitting   = "committing"
	transferStateCompleted    = "completed"
	transferStateFailed       = "failed"
	transferStateCancelled    = "cancelled"

	transferInboundQueueSize = 1024
)

var (
	errTransferBusy            = errors.New("transfer busy")
	errTransferInboundOverflow = errors.New("transfer inbound queue overflow")
	errTransferStopped         = errors.New("transfer stopped")
)

type TransferUpdate struct {
	ID         string  `json:"id"`
	Direction  string  `json:"direction"`
	Name       string  `json:"name"`
	State      string  `json:"state"`
	BytesTotal int64   `json:"bytes_total"`
	BytesDone  int64   `json:"bytes_done"`
	Progress   float64 `json:"progress"`
	SpeedBPS   float64 `json:"speed_bps"`
	SavedPath  string  `json:"saved_path,omitempty"`
	Error      string  `json:"error,omitempty"`
}

type TransferProgress func(TransferUpdate)

type transferDataChannel interface {
	Send([]byte) error
	SendText(string) error
	BufferedAmount() uint64
	SetBufferedAmountLowThreshold(uint64)
	OnBufferedAmountLow(func())
}

type progressSample struct {
	at    time.Time
	bytes int64
}

type progressSnapshot struct {
	BytesDone int64
	Progress  float64
	SpeedBPS  float64
}

type progressTracker struct {
	total   int64
	now     func() time.Time
	samples []progressSample
	last    int64
}

type transferResult struct {
	update *TransferUpdate
	err    error
}

type transferInboundMessage struct {
	data     []byte
	isString bool
}

type desktopTransfer struct {
	id        string
	direction string
	name      string
	total     int64

	progress TransferProgress
	tracker  *progressTracker

	acceptedCh chan protocol.FileOpenAcceptedPayload
	doneCh     chan struct{}
	doneOnce   sync.Once

	eventMu          sync.Mutex
	eventQueue       []TransferUpdate
	eventTerminal    bool
	eventWake        chan struct{}
	notifierDone     chan struct{}
	mu               sync.Mutex
	result           transferResult
	accepted         bool
	state            string
	terminal         bool
	stopRequested    bool
	bytesDone        int64
	speedBPS         float64
	sourceFile       *os.File
	destination      string
	partPath         string
	partFile         *os.File
	hasher           hash.Hash
	expectedHash     string
	expectedSize     int64
	expectedOff      int64
	storedPath       string
	beforePublish    func()
	beforePartAttach func(string, *os.File)
	removePart       func(string) error
	syncParent       func(string) error
}

type transferClient struct {
	mu                 sync.Mutex
	outboundMu         sync.Mutex
	dc                 transferDataChannel
	active             *desktopTransfer
	closedErr          error
	newID              func() (string, error)
	now                func() time.Time
	beforePublish      func()
	beforeOpenSend     func()
	beforeSourceAttach func(*os.File)
	beforePartAttach   func(string, *os.File)
	removePart         func(string) error
	syncParent         func(string) error

	inbound     chan transferInboundMessage
	inboundFull chan struct{}
	inboundStop chan struct{}
	inboundDone chan struct{}
	inboundOnce sync.Once
}

func newProgressTracker(total int64, now func() time.Time) *progressTracker {
	if now == nil {
		now = time.Now
	}
	return &progressTracker{
		total: total,
		now:   now,
	}
}

func (t *progressTracker) update(bytes int64) progressSnapshot {
	if bytes < t.last {
		bytes = t.last
	}
	if t.total > 0 && bytes > t.total {
		bytes = t.total
	}
	t.last = bytes

	now := t.now()
	t.samples = append(t.samples, progressSample{at: now, bytes: bytes})
	cutoff := now.Add(-3 * time.Second)
	keep := t.samples[:0]
	for _, sample := range t.samples {
		if !sample.at.Before(cutoff) {
			keep = append(keep, sample)
		}
	}
	t.samples = keep

	var progress float64
	if t.total > 0 {
		progress = (float64(bytes) / float64(t.total)) * 100
		if progress > 100 {
			progress = 100
		}
	}

	var speed float64
	if len(t.samples) >= 2 {
		first := t.samples[0]
		last := t.samples[len(t.samples)-1]
		seconds := last.at.Sub(first.at).Seconds()
		if seconds > 0 {
			speed = float64(last.bytes-first.bytes) / seconds
		}
	}

	return progressSnapshot{
		BytesDone: bytes,
		Progress:  progress,
		SpeedBPS:  speed,
	}
}

func newTransferClient(dc transferDataChannel) *transferClient {
	return newTransferClientWithInboundCapacity(dc, transferInboundQueueSize)
}

func newTransferClientWithInboundCapacity(dc transferDataChannel, capacity int) *transferClient {
	if capacity < 1 {
		capacity = 1
	}
	client := &transferClient{
		dc:          dc,
		newID:       protocol.NewTransferID,
		now:         time.Now,
		removePart:  os.Remove,
		syncParent:  syncDirectory,
		inbound:     make(chan transferInboundMessage, capacity),
		inboundFull: make(chan struct{}, 1),
		inboundStop: make(chan struct{}),
		inboundDone: make(chan struct{}),
	}
	go client.runInbound()
	return client
}

func (c *transferClient) upload(ctx context.Context, localPath, remoteName string, progress TransferProgress) (*TransferUpdate, error) {
	if ctx == nil {
		ctx = context.Background()
	}

	file, err := os.Open(localPath)
	if err != nil {
		return nil, fmt.Errorf("open upload source: %w", err)
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("stat upload source: %w", err)
	}
	if !info.Mode().IsRegular() {
		_ = file.Close()
		return nil, errors.New("upload source must be a regular file")
	}
	if strings.TrimSpace(remoteName) == "" {
		remoteName = filepath.Base(localPath)
	}

	tr, err := c.startTransfer(protocol.FileOperationUpload, remoteName, info.Size(), progress)
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	if c.beforeSourceAttach != nil {
		c.beforeSourceAttach(file)
	}
	if err := tr.attachSource(file, info.Size()); err != nil {
		<-tr.doneCh
		result := tr.currentResult()
		return result.update, result.err
	}

	tr.emit(transferStateOpening, 0, "", false)
	if c.beforeOpenSend != nil {
		c.beforeOpenSend()
	}
	if err := c.sendEnvelopeForTransfer(tr, protocol.NewEnvelope(protocol.FileOpenRequestType, tr.id, protocol.FileOpenRequestPayload{
		Operation: protocol.FileOperationUpload,
		Path:      remoteName,
		SizeBytes: info.Size(),
	})); err != nil {
		if errors.Is(err, errTransferStopped) {
			<-tr.doneCh
			result := tr.currentResult()
			return result.update, result.err
		}
		c.abortTransfer(tr, fmt.Errorf("send upload open request: %w", err), false)
		return nil, err
	}

	accepted, err := c.waitAccepted(ctx, tr)
	if err != nil {
		return tr.currentResult().update, err
	}
	if accepted.ChunkSize != protocol.FileChunkSize {
		err = fmt.Errorf("unexpected chunk size %d", accepted.ChunkSize)
		c.abortTransfer(tr, err, false)
		return nil, err
	}
	if accepted.SizeBytes != info.Size() {
		err = fmt.Errorf("unexpected accepted size %d", accepted.SizeBytes)
		c.abortTransfer(tr, err, false)
		return nil, err
	}

	if err := c.sendUploadChunks(ctx, tr, file); err != nil {
		if result, resolved := tr.resolvedResult(); resolved {
			return result.update, result.err
		}
		if errors.Is(err, errTransferStopped) {
			<-tr.doneCh
			result := tr.currentResult()
			return result.update, result.err
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			_ = c.cancelWithError(tr.id, err, err.Error(), true)
		} else {
			c.abortTransfer(tr, err, false)
		}
		return nil, err
	}

	return c.waitResult(ctx, tr)
}

func (c *transferClient) download(ctx context.Context, remotePath, destination string, progress TransferProgress) (*TransferUpdate, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, err := os.Stat(destination); err == nil {
		return nil, fmt.Errorf("destination already exists: %s", destination)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("stat destination: %w", err)
	}

	tr, err := c.startTransfer(protocol.FileOperationDownload, filepath.Base(destination), 0, progress)
	if err != nil {
		return nil, err
	}
	tr.destination = destination
	tr.emit(transferStateOpening, 0, "", false)
	if c.beforeOpenSend != nil {
		c.beforeOpenSend()
	}

	if err := c.sendEnvelopeForTransfer(tr, protocol.NewEnvelope(protocol.FileOpenRequestType, tr.id, protocol.FileOpenRequestPayload{
		Operation: protocol.FileOperationDownload,
		Path:      remotePath,
		SizeBytes: 0,
	})); err != nil {
		if errors.Is(err, errTransferStopped) {
			<-tr.doneCh
			result := tr.currentResult()
			return result.update, result.err
		}
		c.abortTransfer(tr, fmt.Errorf("send download open request: %w", err), false)
		return nil, err
	}

	if _, err := c.waitAccepted(ctx, tr); err != nil {
		return tr.currentResult().update, err
	}

	return c.waitResult(ctx, tr)
}

func (c *transferClient) cancel(id, reason string) error {
	if strings.TrimSpace(reason) == "" {
		reason = "transfer cancelled"
	}
	return c.cancelWithError(id, errors.New(reason), reason, true)
}

func (c *transferClient) cancelWithError(id string, resultErr error, reason string, sendRemote bool) error {
	tr, err := c.activeTransfer(id)
	if err != nil {
		return err
	}
	tr.requestStop()
	_, _ = c.finishTransfer(
		tr,
		resultErr,
		transferStateCancelled,
		reason,
		true,
		false,
		func() (string, error) {
			if sendRemote {
				_ = c.sendEnvelopeLocked(protocol.NewEnvelope(protocol.FileCancelType, tr.id, protocol.FileCancelPayload{
					Reason: reason,
				}))
			}
			return "", nil
		},
	)
	return nil
}

func (c *transferClient) closeWithError(err error) {
	if err == nil {
		err = errors.New("transfer client closed")
	}

	c.mu.Lock()
	if c.closedErr == nil {
		c.closedErr = err
	}
	tr := c.active
	c.mu.Unlock()

	if tr != nil {
		tr.requestStop()
		_, _ = c.finishTransfer(tr, err, transferStateCancelled, err.Error(), true, false, nil)
	}
	c.inboundOnce.Do(func() {
		close(c.inboundStop)
	})
	<-c.inboundDone
}

func (c *transferClient) enqueueInbound(data []byte, isString bool) bool {
	message := transferInboundMessage{
		data:     append([]byte(nil), data...),
		isString: isString,
	}
	select {
	case <-c.inboundStop:
		return false
	default:
	}
	select {
	case c.inbound <- message:
		return true
	default:
		select {
		case c.inboundFull <- struct{}{}:
		default:
		}
		return false
	}
}

func (c *transferClient) runInbound() {
	defer close(c.inboundDone)
	for {
		select {
		case <-c.inboundStop:
			return
		default:
		}
		select {
		case <-c.inboundFull:
			c.failProtocol(errTransferInboundOverflow)
			continue
		default:
		}
		select {
		case <-c.inboundStop:
			return
		case <-c.inboundFull:
			c.failProtocol(errTransferInboundOverflow)
		case message := <-c.inbound:
			if message.isString {
				_ = c.handleText(message.data)
			} else {
				_ = c.handleBinary(message.data)
			}
		}
	}
}

func (c *transferClient) handleText(raw []byte) error {
	msg, err := protocol.Decode(raw)
	if err != nil {
		return c.failProtocol(err)
	}
	if err := protocol.ValidateFileEnvelope(*msg); err != nil {
		return c.failProtocol(err)
	}

	tr, err := c.activeTransfer(msg.RequestID)
	if err != nil {
		return c.failProtocol(err)
	}
	if !tr.allowsTextMessage(msg.Type) {
		return c.failProtocol(fmt.Errorf("file message %q is invalid in the current transfer state", msg.Type))
	}

	switch msg.Type {
	case protocol.FileOpenAcceptedType:
		return c.handleOpenAccepted(tr, msg)
	case protocol.FileAckType:
		return c.handleAck(tr, msg)
	case protocol.FileFinishType:
		return c.handleFinish(tr, msg)
	case protocol.FileCompleteType:
		return c.handleComplete(tr, msg)
	case protocol.FileCancelType:
		var payload protocol.FileCancelPayload
		if err := msg.DecodePayload(&payload); err != nil {
			c.abortTransfer(tr, err, false)
			return err
		}
		cancelErr := errors.New(strings.TrimSpace(payload.Reason))
		if strings.TrimSpace(payload.Reason) == "" {
			cancelErr = errors.New("remote cancelled transfer")
		}
		c.abortTransfer(tr, cancelErr, true)
		return cancelErr
	case protocol.FileErrorType:
		message := "remote file transfer error"
		if msg.Error != nil && strings.TrimSpace(msg.Error.Message) != "" {
			message = msg.Error.Message
		}
		err := errors.New(message)
		c.abortTransfer(tr, err, false)
		return err
	default:
		return nil
	}
}

func (c *transferClient) handleBinary(raw []byte) error {
	frame, err := protocol.DecodeFileChunk(raw)
	if err != nil {
		return c.failProtocol(err)
	}

	tr, err := c.activeTransfer(frame.TransferID)
	if err != nil {
		return c.failProtocol(err)
	}
	if tr.direction != protocol.FileOperationDownload {
		err = errors.New("binary chunks are only valid for downloads")
		return c.failProtocol(err)
	}

	tr.mu.Lock()
	if !tr.accepted || tr.partFile == nil {
		tr.mu.Unlock()
		err = errors.New("download is not ready for binary chunks")
		c.abortTransfer(tr, err, false)
		return err
	}
	if int64(frame.Offset) != tr.expectedOff {
		tr.mu.Unlock()
		err = fmt.Errorf("unexpected download offset %d", frame.Offset)
		return c.failProtocol(err)
	}
	remaining := tr.total - tr.expectedOff
	if remaining <= 0 {
		tr.mu.Unlock()
		return c.failProtocol(errors.New("download has no remaining bytes"))
	}
	expectedChunkSize := int64(protocol.FileChunkSize)
	if remaining < expectedChunkSize {
		expectedChunkSize = remaining
	}
	if int64(len(frame.Data)) != expectedChunkSize {
		tr.mu.Unlock()
		return c.failProtocol(fmt.Errorf("unexpected download chunk size %d, want %d", len(frame.Data), expectedChunkSize))
	}
	written, writeErr := tr.partFile.Write(frame.Data)
	if writeErr == nil && written != len(frame.Data) {
		writeErr = io.ErrShortWrite
	}
	if writeErr != nil {
		tr.mu.Unlock()
		c.abortTransfer(tr, writeErr, false)
		return writeErr
	}
	if _, err := tr.hasher.Write(frame.Data); err != nil {
		tr.mu.Unlock()
		c.abortTransfer(tr, err, false)
		return err
	}
	tr.expectedOff += int64(len(frame.Data))
	bytesDone := tr.expectedOff
	tr.mu.Unlock()

	if bytesDone == tr.total || bytesDone%protocol.FileAckInterval == 0 {
		if err := c.sendEnvelopeForTransfer(tr, protocol.NewEnvelope(protocol.FileAckType, tr.id, protocol.FileAckPayload{
			ReceivedBytes: bytesDone,
		})); err != nil {
			c.abortTransfer(tr, err, false)
			return err
		}
	}

	tr.emit(transferStateTransferring, bytesDone, "", false)
	return nil
}

func (c *transferClient) startTransfer(direction, name string, total int64, progress TransferProgress) (*desktopTransfer, error) {
	id, err := c.newID()
	if err != nil {
		return nil, fmt.Errorf("generate transfer id: %w", err)
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if c.closedErr != nil {
		return nil, c.closedErr
	}
	if c.active != nil {
		return nil, errTransferBusy
	}

	tr := &desktopTransfer{
		id:               id,
		direction:        direction,
		name:             name,
		total:            total,
		progress:         progress,
		tracker:          newProgressTracker(total, c.now),
		acceptedCh:       make(chan protocol.FileOpenAcceptedPayload, 1),
		doneCh:           make(chan struct{}),
		eventWake:        make(chan struct{}, 1),
		notifierDone:     make(chan struct{}),
		beforePublish:    c.beforePublish,
		beforePartAttach: c.beforePartAttach,
		removePart:       c.removePart,
		syncParent:       c.syncParent,
	}
	c.active = tr
	go tr.runNotifier()
	return tr, nil
}

func (c *transferClient) activeTransfer(id string) (*desktopTransfer, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.active == nil {
		if c.closedErr != nil {
			return nil, c.closedErr
		}
		return nil, errors.New("no active transfer")
	}
	if id != "" && c.active.id != id {
		return nil, fmt.Errorf("unexpected transfer id %s", id)
	}
	return c.active, nil
}

func (c *transferClient) clearActive(tr *desktopTransfer) {
	c.mu.Lock()
	if c.active == tr {
		c.active = nil
	}
	c.mu.Unlock()
}

func (c *transferClient) waitAccepted(ctx context.Context, tr *desktopTransfer) (protocol.FileOpenAcceptedPayload, error) {
	select {
	case payload := <-tr.acceptedCh:
		return payload, nil
	case <-tr.doneCh:
		return protocol.FileOpenAcceptedPayload{}, tr.currentResult().err
	case <-ctx.Done():
		_ = c.cancelWithError(tr.id, ctx.Err(), ctx.Err().Error(), true)
		<-tr.doneCh
		return protocol.FileOpenAcceptedPayload{}, tr.currentResult().err
	}
}

func (c *transferClient) waitResult(ctx context.Context, tr *desktopTransfer) (*TransferUpdate, error) {
	select {
	case <-tr.doneCh:
		result := tr.currentResult()
		return result.update, result.err
	case <-ctx.Done():
		_ = c.cancelWithError(tr.id, ctx.Err(), ctx.Err().Error(), true)
		<-tr.doneCh
		result := tr.currentResult()
		return result.update, result.err
	}
}

func (c *transferClient) sendUploadChunks(ctx context.Context, tr *desktopTransfer, file *os.File) error {
	lowCh := make(chan struct{}, 1)
	c.dc.SetBufferedAmountLowThreshold(protocol.FileBufferLowWater)
	c.dc.OnBufferedAmountLow(func() {
		select {
		case lowCh <- struct{}{}:
		default:
		}
	})

	buf := make([]byte, protocol.FileChunkSize)
	var offset int64
	for {
		if err := waitForBufferedAmount(ctx, tr.doneCh, c.dc, lowCh); err != nil {
			return err
		}
		if err := transferDoneError(tr.doneCh, tr.currentResult()); err != nil {
			return err
		}

		n, err := file.Read(buf)
		if n > 0 {
			chunk := append([]byte(nil), buf[:n]...)
			if doneErr := transferDoneError(tr.doneCh, tr.currentResult()); doneErr != nil {
				return doneErr
			}
			if _, err := tr.hasher.Write(chunk); err != nil {
				return err
			}
			raw, err := protocol.EncodeFileChunk(tr.id, uint64(offset), chunk)
			if err != nil {
				return err
			}
			if err := c.sendBinaryForTransfer(tr, raw); err != nil {
				return err
			}
			offset += int64(n)
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
	}

	tr.mu.Lock()
	tr.expectedHash = hex.EncodeToString(tr.hasher.Sum(nil))
	tr.expectedSize = offset
	tr.mu.Unlock()

	tr.emit(transferStateVerifying, tr.snapshotBytes(), "", false)
	return c.sendEnvelopeForTransfer(tr, protocol.NewEnvelope(protocol.FileFinishType, tr.id, protocol.FileFinishPayload{
		SizeBytes: offset,
		SHA256:    tr.expectedHash,
	}))
}

func waitForBufferedAmount(ctx context.Context, done <-chan struct{}, dc transferDataChannel, lowCh <-chan struct{}) error {
	if dc.BufferedAmount() < protocol.FileBufferHighWater {
		return nil
	}
	for dc.BufferedAmount() > protocol.FileBufferLowWater {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-done:
			return errors.New("transfer stopped")
		case <-lowCh:
		}
	}
	return nil
}

func transferDoneError(done <-chan struct{}, result transferResult) error {
	select {
	case <-done:
		if result.err != nil {
			return result.err
		}
		return errors.New("transfer stopped")
	default:
		return nil
	}
}

func (c *transferClient) handleOpenAccepted(tr *desktopTransfer, msg *protocol.Envelope) error {
	var payload protocol.FileOpenAcceptedPayload
	if err := msg.DecodePayload(&payload); err != nil {
		c.abortTransfer(tr, err, false)
		return err
	}
	if payload.ChunkSize != protocol.FileChunkSize {
		err := fmt.Errorf("unexpected chunk size %d", payload.ChunkSize)
		c.abortTransfer(tr, err, false)
		return err
	}
	if payload.SizeBytes < 0 {
		err := errors.New("negative accepted size")
		c.abortTransfer(tr, err, false)
		return err
	}

	tr.mu.Lock()
	if tr.accepted {
		tr.mu.Unlock()
		err := errors.New("duplicate open accepted")
		c.abortTransfer(tr, err, false)
		return err
	}
	tr.accepted = true
	tr.total = payload.SizeBytes
	if tr.tracker != nil {
		tr.tracker.total = payload.SizeBytes
	}
	tr.mu.Unlock()

	if tr.direction == protocol.FileOperationDownload {
		if err := tr.prepareDownload(payload.SizeBytes); err != nil {
			c.abortTransfer(tr, err, false)
			return err
		}
	}

	select {
	case tr.acceptedCh <- payload:
	default:
	}

	tr.emit(transferStateTransferring, tr.snapshotBytes(), "", false)
	return nil
}

func (c *transferClient) handleAck(tr *desktopTransfer, msg *protocol.Envelope) error {
	if tr.direction != protocol.FileOperationUpload {
		err := errors.New("ack is only valid for uploads")
		c.abortTransfer(tr, err, false)
		return err
	}

	var payload protocol.FileAckPayload
	if err := msg.DecodePayload(&payload); err != nil {
		c.abortTransfer(tr, err, false)
		return err
	}
	if payload.ReceivedBytes < tr.snapshotBytes() {
		err := errors.New("ack bytes regressed")
		c.abortTransfer(tr, err, false)
		return err
	}
	if tr.total > 0 && payload.ReceivedBytes > tr.total {
		err := errors.New("ack exceeds expected size")
		c.abortTransfer(tr, err, false)
		return err
	}

	tr.emitAck(payload.ReceivedBytes)
	return nil
}

func (c *transferClient) handleFinish(tr *desktopTransfer, msg *protocol.Envelope) error {
	if tr.direction != protocol.FileOperationDownload {
		err := errors.New("finish is only valid for downloads")
		c.abortTransfer(tr, err, false)
		return err
	}

	var payload protocol.FileFinishPayload
	if err := msg.DecodePayload(&payload); err != nil {
		c.abortTransfer(tr, err, false)
		return err
	}

	tr.emit(transferStateVerifying, tr.snapshotBytes(), "", false)
	if err := tr.validateDownload(payload); err != nil {
		c.abortTransfer(tr, err, false)
		return err
	}
	tr.emit(transferStateCommitting, tr.snapshotBytes(), "", false)

	won, actionErr := c.finishTransfer(
		tr,
		nil,
		transferStateCompleted,
		"",
		true,
		true,
		func() (string, error) {
			warning, err := tr.commitDownload(payload)
			if err != nil {
				return "", err
			}
			if err := c.sendEnvelopeLocked(protocol.NewEnvelope(protocol.FileCompleteType, tr.id, protocol.FileCompletePayload{
				SizeBytes: payload.SizeBytes,
				SHA256:    payload.SHA256,
			})); err != nil {
				warning = appendWarning(warning, fmt.Sprintf("file.complete acknowledgement failed: %v", err))
			}
			return warning, nil
		},
	)
	if won {
		return actionErr
	}

	return tr.currentResult().err
}

func (c *transferClient) handleComplete(tr *desktopTransfer, msg *protocol.Envelope) error {
	if tr.direction != protocol.FileOperationUpload {
		err := errors.New("complete is only valid for uploads")
		c.abortTransfer(tr, err, false)
		return err
	}

	var payload protocol.FileCompletePayload
	if err := msg.DecodePayload(&payload); err != nil {
		c.abortTransfer(tr, err, false)
		return err
	}

	tr.mu.Lock()
	expectedHash := tr.expectedHash
	expectedSize := tr.expectedSize
	tr.mu.Unlock()
	if payload.SizeBytes != expectedSize {
		err := errors.New("upload completion size mismatch")
		c.abortTransfer(tr, err, false)
		return err
	}
	if payload.SHA256 != expectedHash {
		err := errors.New("upload completion checksum mismatch")
		c.abortTransfer(tr, err, false)
		return err
	}
	tr.mu.Lock()
	tr.storedPath = payload.StoredPath
	tr.mu.Unlock()

	c.completeTransfer(tr)
	return nil
}

func (c *transferClient) completeTransfer(tr *desktopTransfer) {
	_, _ = c.finishTransfer(tr, nil, transferStateCompleted, "", false, true, nil)
}

func (c *transferClient) abortTransfer(tr *desktopTransfer, err error, cancelled bool) {
	if err == nil {
		err = errors.New("transfer failed")
	}
	state := transferStateFailed
	message := err.Error()
	if cancelled {
		state = transferStateCancelled
	}
	_, _ = c.finishTransfer(tr, err, state, message, true, false, nil)
}

func (c *transferClient) finishTransfer(
	tr *desktopTransfer,
	err error,
	state string,
	message string,
	removePart bool,
	forceComplete bool,
	winnerAction func() (string, error),
) (bool, error) {
	c.outboundMu.Lock()
	defer c.outboundMu.Unlock()

	won := false
	var actionMessage string
	var actionErr error
	tr.doneOnce.Do(func() {
		won = true
		tr.mu.Lock()
		tr.terminal = true
		tr.mu.Unlock()

		if winnerAction != nil {
			actionMessage, actionErr = winnerAction()
		}

		finalErr := err
		finalState := state
		finalMessage := message
		finalRemovePart := removePart
		finalForceComplete := forceComplete
		if actionErr != nil {
			finalErr = actionErr
			finalState = transferStateFailed
			finalMessage = actionErr.Error()
			finalRemovePart = true
			finalForceComplete = false
		} else if actionMessage != "" {
			finalMessage = actionMessage
		}

		_ = tr.closeFiles(finalRemovePart)
		c.clearActive(tr)

		bytes := tr.snapshotBytes()
		if finalForceComplete {
			bytes = tr.total
		}
		tr.eventMu.Lock()
		tr.mu.Lock()
		update := tr.makeUpdateLocked(finalState, bytes, finalMessage, finalForceComplete)
		tr.result = transferResult{
			update: &update,
			err:    finalErr,
		}
		tr.mu.Unlock()
		tr.eventTerminal = true
		tr.eventQueue = append(tr.eventQueue, update)
		tr.eventMu.Unlock()
		tr.wakeNotifier()
		close(tr.doneCh)
	})
	return won, actionErr
}

func (c *transferClient) sendEnvelopeForTransfer(tr *desktopTransfer, msg protocol.Envelope) error {
	c.outboundMu.Lock()
	defer c.outboundMu.Unlock()
	if !c.canSendLocked(tr) {
		return errTransferStopped
	}
	return c.sendEnvelopeLocked(msg)
}

func (c *transferClient) sendBinaryForTransfer(tr *desktopTransfer, raw []byte) error {
	c.outboundMu.Lock()
	defer c.outboundMu.Unlock()
	if !c.canSendLocked(tr) {
		return errTransferStopped
	}
	return c.dc.Send(raw)
}

func (c *transferClient) canSendLocked(tr *desktopTransfer) bool {
	c.mu.Lock()
	active := c.active == tr && c.closedErr == nil
	c.mu.Unlock()
	if !active {
		return false
	}
	tr.mu.Lock()
	terminal := tr.terminal
	stopRequested := tr.stopRequested
	tr.mu.Unlock()
	return !terminal && !stopRequested
}

func (tr *desktopTransfer) requestStop() {
	tr.mu.Lock()
	tr.stopRequested = true
	tr.mu.Unlock()
}

func (c *transferClient) sendEnvelopeLocked(msg protocol.Envelope) error {
	if err := protocol.ValidateFileEnvelope(msg); err != nil {
		return err
	}
	raw, err := protocol.Encode(msg)
	if err != nil {
		return err
	}
	return c.dc.SendText(string(raw))
}

func (c *transferClient) failProtocol(err error) error {
	if err == nil {
		err = errors.New("invalid transfer message")
	}

	c.mu.Lock()
	tr := c.active
	c.mu.Unlock()
	if tr == nil {
		return err
	}

	msg := protocol.NewEnvelope(protocol.FileErrorType, tr.id, nil)
	msg.Error = &protocol.ErrorBody{
		Code:    "invalid_frame",
		Message: err.Error(),
	}
	_, _ = c.finishTransfer(
		tr,
		err,
		transferStateFailed,
		err.Error(),
		true,
		false,
		func() (string, error) {
			_ = c.sendEnvelopeLocked(msg)
			return "", nil
		},
	)
	return err
}

func (tr *desktopTransfer) resolvedResult() (transferResult, bool) {
	select {
	case <-tr.doneCh:
		return tr.currentResult(), true
	default:
		return transferResult{}, false
	}
}

func (tr *desktopTransfer) currentResult() transferResult {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	return tr.result
}

func (tr *desktopTransfer) snapshotBytes() int64 {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	return tr.bytesDone
}

func (tr *desktopTransfer) emit(state string, bytes int64, errorText string, forceComplete bool) TransferUpdate {
	tr.eventMu.Lock()
	if tr.eventTerminal {
		tr.eventMu.Unlock()
		return TransferUpdate{}
	}
	tr.mu.Lock()
	if tr.terminal {
		tr.mu.Unlock()
		tr.eventMu.Unlock()
		return TransferUpdate{}
	}
	update := tr.makeUpdateLocked(state, bytes, errorText, forceComplete)
	tr.mu.Unlock()
	tr.enqueueLatestLocked(update)
	tr.eventMu.Unlock()
	tr.wakeNotifier()
	return update
}

func (tr *desktopTransfer) emitAck(bytes int64) {
	tr.eventMu.Lock()
	if tr.eventTerminal {
		tr.eventMu.Unlock()
		return
	}
	tr.mu.Lock()
	if tr.terminal {
		tr.mu.Unlock()
		tr.eventMu.Unlock()
		return
	}
	state := transferStateTransferring
	if tr.state == transferStateVerifying {
		state = transferStateVerifying
	}
	update := tr.makeUpdateLocked(state, bytes, "", false)
	tr.mu.Unlock()
	tr.enqueueLatestLocked(update)
	tr.eventMu.Unlock()
	tr.wakeNotifier()
}

func (tr *desktopTransfer) makeUpdateLocked(state string, bytes int64, errorText string, forceComplete bool) TransferUpdate {
	snapshot := tr.tracker.update(bytes)
	if forceComplete {
		snapshot.BytesDone = tr.total
		snapshot.Progress = 100
		snapshot.SpeedBPS = 0
	}
	tr.state = state
	tr.bytesDone = snapshot.BytesDone
	tr.speedBPS = snapshot.SpeedBPS
	update := TransferUpdate{
		ID:         tr.id,
		Direction:  tr.direction,
		Name:       tr.name,
		State:      state,
		BytesTotal: tr.total,
		BytesDone:  snapshot.BytesDone,
		Progress:   snapshot.Progress,
		SpeedBPS:   snapshot.SpeedBPS,
		SavedPath:  tr.storedPath,
	}
	if errorText != "" {
		update.Error = errorText
	}
	return update
}

func (tr *desktopTransfer) wakeNotifier() {
	select {
	case tr.eventWake <- struct{}{}:
	default:
	}
}

func (tr *desktopTransfer) enqueueLatestLocked(update TransferUpdate) {
	if len(tr.eventQueue) == 0 {
		tr.eventQueue = append(tr.eventQueue, update)
		return
	}
	// Preserve semantic state transitions while coalescing progress within a state.
	last := len(tr.eventQueue) - 1
	if tr.eventQueue[last].State == update.State {
		tr.eventQueue[last] = update
		return
	}
	tr.eventQueue = append(tr.eventQueue, update)
}

func (tr *desktopTransfer) runNotifier() {
	defer close(tr.notifierDone)
	for {
		<-tr.eventWake
		for {
			tr.eventMu.Lock()
			if len(tr.eventQueue) == 0 {
				terminal := tr.eventTerminal
				tr.eventMu.Unlock()
				if terminal {
					return
				}
				break
			}
			update := tr.eventQueue[0]
			tr.eventQueue[0] = TransferUpdate{}
			tr.eventQueue = tr.eventQueue[1:]
			progress := tr.progress
			tr.eventMu.Unlock()

			if progress != nil {
				progress(update)
			}
		}
	}
}

func (tr *desktopTransfer) allowsTextMessage(messageType string) bool {
	tr.mu.Lock()
	defer tr.mu.Unlock()

	switch messageType {
	case protocol.FileOpenAcceptedType:
		return tr.state == transferStateOpening && !tr.accepted
	case protocol.FileAckType:
		return tr.direction == protocol.FileOperationUpload &&
			tr.accepted &&
			(tr.state == transferStateTransferring || tr.state == transferStateVerifying)
	case protocol.FileFinishType:
		return tr.direction == protocol.FileOperationDownload &&
			tr.accepted &&
			tr.state == transferStateTransferring
	case protocol.FileCompleteType:
		return tr.direction == protocol.FileOperationUpload &&
			tr.accepted &&
			tr.state == transferStateVerifying
	case protocol.FileCancelType, protocol.FileErrorType:
		return true
	default:
		return false
	}
}

func (tr *desktopTransfer) prepareDownload(size int64) error {
	if _, err := os.Stat(tr.destination); err == nil {
		return fmt.Errorf("destination already exists: %s", tr.destination)
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("stat destination: %w", err)
	}

	partPath := filepath.Join(filepath.Dir(tr.destination), ".p2peer-"+tr.id+".part")
	file, err := os.OpenFile(partPath, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err != nil {
		return fmt.Errorf("create part file: %w", err)
	}
	if tr.beforePartAttach != nil {
		tr.beforePartAttach(partPath, file)
	}

	tr.mu.Lock()
	if tr.terminal {
		tr.mu.Unlock()
		closeErr := file.Close()
		removeErr := tr.removePart(partPath)
		return errors.Join(errTransferStopped, closeErr, ignoreNotExist(removeErr))
	}
	tr.partPath = partPath
	tr.partFile = file
	tr.hasher = sha256.New()
	tr.expectedSize = size
	tr.expectedOff = 0
	tr.mu.Unlock()
	return nil
}

func (tr *desktopTransfer) attachSource(file *os.File, size int64) error {
	tr.mu.Lock()
	if tr.terminal {
		tr.mu.Unlock()
		return errors.Join(errTransferStopped, file.Close())
	}
	tr.sourceFile = file
	tr.hasher = sha256.New()
	tr.expectedSize = size
	tr.mu.Unlock()
	return nil
}

func (tr *desktopTransfer) validateDownload(payload protocol.FileFinishPayload) error {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	return tr.validateDownloadLocked(payload)
}

func (tr *desktopTransfer) validateDownloadLocked(payload protocol.FileFinishPayload) error {
	if tr.partFile == nil {
		return errors.New("download part file is not open")
	}
	if tr.expectedOff != payload.SizeBytes {
		return errors.New("download size mismatch")
	}
	if tr.total != payload.SizeBytes {
		return errors.New("download accepted size mismatch")
	}

	gotHash := hex.EncodeToString(tr.hasher.Sum(nil))
	if gotHash != payload.SHA256 {
		return errors.New("download checksum mismatch")
	}
	return nil
}

func (tr *desktopTransfer) commitDownload(payload protocol.FileFinishPayload) (string, error) {
	tr.mu.Lock()
	if err := tr.validateDownloadLocked(payload); err != nil {
		tr.mu.Unlock()
		return "", err
	}
	file := tr.partFile
	partPath := tr.partPath
	destination := tr.destination
	tr.partFile = nil
	tr.mu.Unlock()

	syncErr := file.Sync()
	closeErr := file.Close()
	if syncErr != nil {
		return "", syncErr
	}
	if closeErr != nil {
		return "", closeErr
	}
	if tr.beforePublish != nil {
		tr.beforePublish()
	}
	if err := os.Link(partPath, destination); err != nil {
		return "", fmt.Errorf("publish download without overwrite: %w", err)
	}
	warning := ""
	if err := tr.removePart(partPath); err != nil {
		warning = appendWarning(warning, fmt.Sprintf("remove published part file: %v", err))
	} else {
		tr.mu.Lock()
		if tr.partPath == partPath {
			tr.partPath = ""
		}
		tr.mu.Unlock()
	}
	if err := tr.syncParent(filepath.Dir(destination)); err != nil {
		warning = appendWarning(warning, fmt.Sprintf("sync download directory: %v", err))
	}
	return warning, nil
}

func appendWarning(current, next string) string {
	if current == "" {
		return next
	}
	return current + "; " + next
}

func syncDirectory(path string) error {
	directory, err := os.Open(path)
	if err != nil {
		return err
	}
	defer directory.Close()
	return directory.Sync()
}

func (tr *desktopTransfer) closeFiles(removePart bool) error {
	tr.mu.Lock()
	sourceFile := tr.sourceFile
	partFile := tr.partFile
	partPath := ""
	tr.sourceFile = nil
	tr.partFile = nil
	if removePart {
		partPath = tr.partPath
		tr.partPath = ""
	}
	tr.mu.Unlock()

	var firstErr error
	if sourceFile != nil {
		if err := sourceFile.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if partFile != nil {
		if err := partFile.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if partPath != "" {
		if err := os.Remove(partPath); err != nil && !errors.Is(err, os.ErrNotExist) && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func ignoreNotExist(err error) error {
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
