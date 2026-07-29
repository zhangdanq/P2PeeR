package webrtc

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	pion "github.com/pion/webrtc/v4"
	"github.com/zth/p2peer/apps/shared/protocol"
)

func TestNodeTransferHandlerUploadMultiChunkCompletes(t *testing.T) {
	root := t.TempDir()
	mgr, err := NewManager("node-dev-001", WithCatalogRoot(root))
	if err != nil {
		t.Fatalf("NewManager() error = %v", err)
	}

	sess := &session{}
	ch := newFakeTransferDataChannel()
	transferID := "00112233445566778899aabbccddeeff"
	payload := bytes.Repeat([]byte("a"), protocol.FileAckInterval+protocol.FileChunkSize)

	openUpload := mustEncodeEnvelope(t, protocol.NewEnvelope(protocol.FileOpenRequestType, transferID, protocol.FileOpenRequestPayload{
		Operation: protocol.FileOperationUpload,
		Path:      "upload.bin",
		SizeBytes: int64(len(payload)),
	}))
	if err := mgr.handleTransferDataChannelMessage(sess, ch, pion.DataChannelMessage{
		IsString: true,
		Data:     openUpload,
	}); err != nil {
		t.Fatalf("handleTransferDataChannelMessage(open) error = %v", err)
	}

	accepted := waitForTextEnvelopeType(t, ch, protocol.FileOpenAcceptedType)
	var acceptedPayload protocol.FileOpenAcceptedPayload
	decodePayload(t, accepted, &acceptedPayload)
	if acceptedPayload.Path != "upload.bin" || acceptedPayload.SizeBytes != int64(len(payload)) || acceptedPayload.ChunkSize != protocol.FileChunkSize {
		t.Fatalf("accepted payload = %#v", acceptedPayload)
	}

	for offset := 0; offset < len(payload); offset += protocol.FileChunkSize {
		end := offset + protocol.FileChunkSize
		if end > len(payload) {
			end = len(payload)
		}
		chunk, err := protocol.EncodeFileChunk(transferID, uint64(offset), payload[offset:end])
		if err != nil {
			t.Fatalf("EncodeFileChunk(offset=%d) error = %v", offset, err)
		}
		if err := mgr.handleTransferDataChannelMessage(sess, ch, pion.DataChannelMessage{
			IsString: false,
			Data:     chunk,
		}); err != nil {
			t.Fatalf("handleTransferDataChannelMessage(chunk offset=%d) error = %v", offset, err)
		}
	}

	ack1 := waitForTextEnvelopeType(t, ch, protocol.FileAckType)
	var ackPayload1 protocol.FileAckPayload
	decodePayload(t, ack1, &ackPayload1)
	if ackPayload1.ReceivedBytes != protocol.FileAckInterval {
		t.Fatalf("first ack bytes = %d, want %d", ackPayload1.ReceivedBytes, protocol.FileAckInterval)
	}

	ack2 := waitForTextEnvelopeType(t, ch, protocol.FileAckType)
	var ackPayload2 protocol.FileAckPayload
	decodePayload(t, ack2, &ackPayload2)
	if ackPayload2.ReceivedBytes != int64(len(payload)) {
		t.Fatalf("second ack bytes = %d, want %d", ackPayload2.ReceivedBytes, len(payload))
	}

	sum := sha256.Sum256(payload)
	finish := mustEncodeEnvelope(t, protocol.NewEnvelope(protocol.FileFinishType, transferID, protocol.FileFinishPayload{
		SizeBytes: int64(len(payload)),
		SHA256:    hex.EncodeToString(sum[:]),
	}))
	if err := mgr.handleTransferDataChannelMessage(sess, ch, pion.DataChannelMessage{
		IsString: true,
		Data:     finish,
	}); err != nil {
		t.Fatalf("handleTransferDataChannelMessage(finish) error = %v", err)
	}

	complete := waitForTextEnvelopeType(t, ch, protocol.FileCompleteType)
	var completePayload protocol.FileCompletePayload
	decodePayload(t, complete, &completePayload)
	if completePayload.SizeBytes != int64(len(payload)) || completePayload.SHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("complete payload = %#v", completePayload)
	}
	if completePayload.StoredPath != filepath.Join(root, "upload.bin") {
		t.Fatalf("stored path = %q, want %q", completePayload.StoredPath, filepath.Join(root, "upload.bin"))
	}

	got, err := os.ReadFile(filepath.Join(root, "upload.bin"))
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("stored payload mismatch: got %d bytes", len(got))
	}
	assertNoPartFiles(t, root)
}

func TestNodeTransferHandlerUploadOffsetMismatchCleansUp(t *testing.T) {
	root := t.TempDir()
	mgr, err := NewManager("node-dev-001", WithCatalogRoot(root))
	if err != nil {
		t.Fatalf("NewManager() error = %v", err)
	}

	sess := &session{}
	ch := newFakeTransferDataChannel()
	transferID := "11223344556677889900aabbccddeeff"

	openUpload := mustEncodeEnvelope(t, protocol.NewEnvelope(protocol.FileOpenRequestType, transferID, protocol.FileOpenRequestPayload{
		Operation: protocol.FileOperationUpload,
		Path:      "offset.bin",
		SizeBytes: 4,
	}))
	if err := mgr.handleTransferDataChannelMessage(sess, ch, pion.DataChannelMessage{
		IsString: true,
		Data:     openUpload,
	}); err != nil {
		t.Fatalf("handleTransferDataChannelMessage(open) error = %v", err)
	}
	_ = waitForTextEnvelopeType(t, ch, protocol.FileOpenAcceptedType)

	chunk, err := protocol.EncodeFileChunk(transferID, 1, []byte("data"))
	if err != nil {
		t.Fatalf("EncodeFileChunk() error = %v", err)
	}
	if err := mgr.handleTransferDataChannelMessage(sess, ch, pion.DataChannelMessage{
		IsString: false,
		Data:     chunk,
	}); err != nil {
		t.Fatalf("handleTransferDataChannelMessage(chunk) error = %v", err)
	}

	msg := waitForTextEnvelopeType(t, ch, protocol.FileErrorType)
	if msg.Error == nil || msg.Error.Code != "offset_mismatch" {
		t.Fatalf("error = %#v, want offset_mismatch", msg.Error)
	}
	assertNoPartFiles(t, root)

	retryID := "ffeeddccbbaa00998877665544332211"
	retry := mustEncodeEnvelope(t, protocol.NewEnvelope(protocol.FileOpenRequestType, retryID, protocol.FileOpenRequestPayload{
		Operation: protocol.FileOperationUpload,
		Path:      "offset.bin",
		SizeBytes: 0,
	}))
	if err := mgr.handleTransferDataChannelMessage(sess, ch, pion.DataChannelMessage{
		IsString: true,
		Data:     retry,
	}); err != nil {
		t.Fatalf("handleTransferDataChannelMessage(retry) error = %v", err)
	}

	accepted := waitForTextEnvelopeType(t, ch, protocol.FileOpenAcceptedType)
	if accepted.RequestID != retryID {
		t.Fatalf("accepted request ID = %q, want %q", accepted.RequestID, retryID)
	}
}

func TestNodeTransferHandlerUploadChecksumMismatchCleansUp(t *testing.T) {
	root := t.TempDir()
	mgr, err := NewManager("node-dev-001", WithCatalogRoot(root))
	if err != nil {
		t.Fatalf("NewManager() error = %v", err)
	}

	sess := &session{}
	ch := newFakeTransferDataChannel()
	transferID := "abcdef0123456789abcdef0123456789"
	payload := []byte("checksum-payload")

	openUpload := mustEncodeEnvelope(t, protocol.NewEnvelope(protocol.FileOpenRequestType, transferID, protocol.FileOpenRequestPayload{
		Operation: protocol.FileOperationUpload,
		Path:      "checksum.bin",
		SizeBytes: int64(len(payload)),
	}))
	if err := mgr.handleTransferDataChannelMessage(sess, ch, pion.DataChannelMessage{
		IsString: true,
		Data:     openUpload,
	}); err != nil {
		t.Fatalf("handleTransferDataChannelMessage(open) error = %v", err)
	}
	_ = waitForTextEnvelopeType(t, ch, protocol.FileOpenAcceptedType)

	chunk, err := protocol.EncodeFileChunk(transferID, 0, payload)
	if err != nil {
		t.Fatalf("EncodeFileChunk() error = %v", err)
	}
	if err := mgr.handleTransferDataChannelMessage(sess, ch, pion.DataChannelMessage{
		IsString: false,
		Data:     chunk,
	}); err != nil {
		t.Fatalf("handleTransferDataChannelMessage(chunk) error = %v", err)
	}
	_ = waitForTextEnvelopeType(t, ch, protocol.FileAckType)

	finish := mustEncodeEnvelope(t, protocol.NewEnvelope(protocol.FileFinishType, transferID, protocol.FileFinishPayload{
		SizeBytes: int64(len(payload)),
		SHA256:    hex.EncodeToString(bytes.Repeat([]byte{0xaa}, sha256.Size)),
	}))
	if err := mgr.handleTransferDataChannelMessage(sess, ch, pion.DataChannelMessage{
		IsString: true,
		Data:     finish,
	}); err != nil {
		t.Fatalf("handleTransferDataChannelMessage(finish) error = %v", err)
	}

	msg := waitForTextEnvelopeType(t, ch, protocol.FileErrorType)
	if msg.Error == nil || msg.Error.Code != "checksum_mismatch" {
		t.Fatalf("error = %#v, want checksum_mismatch", msg.Error)
	}
	assertNoPartFiles(t, root)
	if _, err := os.Stat(filepath.Join(root, "checksum.bin")); !os.IsNotExist(err) {
		t.Fatalf("checksum.bin stat err = %v, want not exists", err)
	}
}

func TestNodeTransferHandlerDownloadAckBusyAndComplete(t *testing.T) {
	root := t.TempDir()
	payload := bytes.Repeat([]byte("down"), protocol.FileChunkSize/4+9000)
	payload = append(payload, bytes.Repeat([]byte("load"), protocol.FileChunkSize/4+321)...)
	if err := os.WriteFile(filepath.Join(root, "movie.bin"), payload, 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	mgr, err := NewManager("node-dev-001", WithCatalogRoot(root))
	if err != nil {
		t.Fatalf("NewManager() error = %v", err)
	}

	sess := &session{}
	ch := newFakeTransferDataChannel()
	transferID := "102132435465768798a9babcbddceeff"

	openDownload := mustEncodeEnvelope(t, protocol.NewEnvelope(protocol.FileOpenRequestType, transferID, protocol.FileOpenRequestPayload{
		Operation: protocol.FileOperationDownload,
		Path:      "movie.bin",
	}))
	if err := mgr.handleTransferDataChannelMessage(sess, ch, pion.DataChannelMessage{
		IsString: true,
		Data:     openDownload,
	}); err != nil {
		t.Fatalf("handleTransferDataChannelMessage(open) error = %v", err)
	}

	accepted := waitForTextEnvelopeType(t, ch, protocol.FileOpenAcceptedType)
	var acceptedPayload protocol.FileOpenAcceptedPayload
	decodePayload(t, accepted, &acceptedPayload)
	if acceptedPayload.SizeBytes != int64(len(payload)) || acceptedPayload.ChunkSize != protocol.FileChunkSize {
		t.Fatalf("accepted payload = %#v", acceptedPayload)
	}

	firstChunk := waitForBinaryChunk(t, ch, transferID)
	if firstChunk.Offset != 0 {
		t.Fatalf("first chunk offset = %d, want 0", firstChunk.Offset)
	}

	ack := mustEncodeEnvelope(t, protocol.NewEnvelope(protocol.FileAckType, transferID, protocol.FileAckPayload{
		ReceivedBytes: int64(len(firstChunk.Data)),
	}))
	if err := mgr.handleTransferDataChannelMessage(sess, ch, pion.DataChannelMessage{
		IsString: true,
		Data:     ack,
	}); err != nil {
		t.Fatalf("handleTransferDataChannelMessage(ack) error = %v", err)
	}

	busyID := "ffeeddccbbaa99887766554433221100"
	busyOpen := mustEncodeEnvelope(t, protocol.NewEnvelope(protocol.FileOpenRequestType, busyID, protocol.FileOpenRequestPayload{
		Operation: protocol.FileOperationDownload,
		Path:      "movie.bin",
	}))
	if err := mgr.handleTransferDataChannelMessage(sess, ch, pion.DataChannelMessage{
		IsString: true,
		Data:     busyOpen,
	}); err != nil {
		t.Fatalf("handleTransferDataChannelMessage(busy) error = %v", err)
	}

	busy := waitForTextEnvelopeType(t, ch, protocol.FileErrorType)
	if busy.RequestID != busyID || busy.Error == nil || busy.Error.Code != "transfer_busy" {
		t.Fatalf("busy response = request=%q error=%#v", busy.RequestID, busy.Error)
	}

	finish := waitForTextEnvelopeType(t, ch, protocol.FileFinishType)
	var finishPayload protocol.FileFinishPayload
	decodePayload(t, finish, &finishPayload)
	sum := sha256.Sum256(payload)
	if finishPayload.SizeBytes != int64(len(payload)) || finishPayload.SHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("finish payload = %#v", finishPayload)
	}

	complete := mustEncodeEnvelope(t, protocol.NewEnvelope(protocol.FileCompleteType, transferID, protocol.FileCompletePayload{
		SizeBytes: finishPayload.SizeBytes,
		SHA256:    finishPayload.SHA256,
	}))
	if err := mgr.handleTransferDataChannelMessage(sess, ch, pion.DataChannelMessage{
		IsString: true,
		Data:     complete,
	}); err != nil {
		t.Fatalf("handleTransferDataChannelMessage(complete) error = %v", err)
	}

	nextID := "11002200330044005500660077008800"
	nextOpen := mustEncodeEnvelope(t, protocol.NewEnvelope(protocol.FileOpenRequestType, nextID, protocol.FileOpenRequestPayload{
		Operation: protocol.FileOperationDownload,
		Path:      "movie.bin",
	}))
	if err := mgr.handleTransferDataChannelMessage(sess, ch, pion.DataChannelMessage{
		IsString: true,
		Data:     nextOpen,
	}); err != nil {
		t.Fatalf("handleTransferDataChannelMessage(next open) error = %v", err)
	}

	nextAccepted := waitForTextEnvelopeType(t, ch, protocol.FileOpenAcceptedType)
	if nextAccepted.RequestID != nextID {
		t.Fatalf("next accepted request ID = %q, want %q", nextAccepted.RequestID, nextID)
	}
}

func TestNodeTransferHandlerDownloadCancelClearsCurrentTransfer(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "cancel.bin"), bytes.Repeat([]byte("x"), protocol.FileChunkSize), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	mgr, err := NewManager("node-dev-001", WithCatalogRoot(root))
	if err != nil {
		t.Fatalf("NewManager() error = %v", err)
	}

	sess := &session{}
	ch := newFakeTransferDataChannel()
	ch.setBufferedAmount(protocol.FileBufferHighWater + 1)

	transferID := "1234567890abcdef1234567890abcdef"
	openDownload := mustEncodeEnvelope(t, protocol.NewEnvelope(protocol.FileOpenRequestType, transferID, protocol.FileOpenRequestPayload{
		Operation: protocol.FileOperationDownload,
		Path:      "cancel.bin",
	}))
	if err := mgr.handleTransferDataChannelMessage(sess, ch, pion.DataChannelMessage{
		IsString: true,
		Data:     openDownload,
	}); err != nil {
		t.Fatalf("handleTransferDataChannelMessage(open) error = %v", err)
	}

	_ = waitForTextEnvelopeType(t, ch, protocol.FileOpenAcceptedType)
	waitForEvent(t, ch.lowHandlerRegistered, "download low-water registration")
	if got := ch.binaryCount(); got != 0 {
		t.Fatalf("binary sends before low-water = %d, want 0", got)
	}

	cancel := mustEncodeEnvelope(t, protocol.NewEnvelope(protocol.FileCancelType, transferID, protocol.FileCancelPayload{
		Reason: "user_cancelled",
	}))
	if err := mgr.handleTransferDataChannelMessage(sess, ch, pion.DataChannelMessage{
		IsString: true,
		Data:     cancel,
	}); err != nil {
		t.Fatalf("handleTransferDataChannelMessage(cancel) error = %v", err)
	}

	ch.setBufferedAmount(0)

	nextID := "fedcba0987654321fedcba0987654321"
	nextOpen := mustEncodeEnvelope(t, protocol.NewEnvelope(protocol.FileOpenRequestType, nextID, protocol.FileOpenRequestPayload{
		Operation: protocol.FileOperationDownload,
		Path:      "cancel.bin",
	}))
	if err := mgr.handleTransferDataChannelMessage(sess, ch, pion.DataChannelMessage{
		IsString: true,
		Data:     nextOpen,
	}); err != nil {
		t.Fatalf("handleTransferDataChannelMessage(next open) error = %v", err)
	}

	nextAccepted := waitForTextEnvelopeType(t, ch, protocol.FileOpenAcceptedType)
	if nextAccepted.RequestID != nextID {
		t.Fatalf("next accepted request ID = %q, want %q", nextAccepted.RequestID, nextID)
	}
}

func TestNodeTransferHandlerPeerErrorCleansUploadAndAllowsRetry(t *testing.T) {
	root := t.TempDir()
	handler := newNodeTransferHandler(root)
	ch := newFakeTransferDataChannel()
	transferID := "aaaabbbbccccddddeeeeffff00001111"

	openUpload := mustEncodeEnvelope(t, protocol.NewEnvelope(protocol.FileOpenRequestType, transferID, protocol.FileOpenRequestPayload{
		Operation: protocol.FileOperationUpload,
		Path:      "peer-error.bin",
		SizeBytes: 4,
	}))
	if err := handler.HandleText(ch, openUpload); err != nil {
		t.Fatalf("HandleText(open) error = %v", err)
	}
	_ = waitForTextEnvelopeType(t, ch, protocol.FileOpenAcceptedType)

	chunk, err := protocol.EncodeFileChunk(transferID, 0, []byte("data"))
	if err != nil {
		t.Fatalf("EncodeFileChunk() error = %v", err)
	}
	if err := handler.HandleBinary(ch, chunk); err != nil {
		t.Fatalf("HandleBinary() error = %v", err)
	}
	_ = waitForTextEnvelopeType(t, ch, protocol.FileAckType)

	partFiles, err := filepath.Glob(filepath.Join(root, ".p2peer-*.part"))
	if err != nil {
		t.Fatalf("Glob() error = %v", err)
	}
	if len(partFiles) != 1 {
		t.Fatalf("part files before peer error = %v, want one", partFiles)
	}

	peerError := mustEncodeEnvelope(t, protocol.Envelope{
		Type:      protocol.FileErrorType,
		RequestID: transferID,
		Error: &protocol.ErrorBody{
			Code:    "io_failed",
			Message: "peer stopped receiving",
		},
	})
	if err := handler.HandleText(ch, peerError); err != nil {
		t.Fatalf("HandleText(peer error) error = %v", err)
	}
	if got := ch.textCount(); got != 0 {
		t.Fatalf("outbound messages after peer error = %d, want 0", got)
	}
	assertNoPartFiles(t, root)

	retryID := "11110000ffffeeeeddddccccbbbbaaaa"
	retry := mustEncodeEnvelope(t, protocol.NewEnvelope(protocol.FileOpenRequestType, retryID, protocol.FileOpenRequestPayload{
		Operation: protocol.FileOperationUpload,
		Path:      "peer-error.bin",
		SizeBytes: 0,
	}))
	if err := handler.HandleText(ch, retry); err != nil {
		t.Fatalf("HandleText(retry) error = %v", err)
	}
	accepted := waitForTextEnvelopeType(t, ch, protocol.FileOpenAcceptedType)
	if accepted.RequestID != retryID {
		t.Fatalf("accepted request ID = %q, want %q", accepted.RequestID, retryID)
	}
}

func TestWaitForTransferWindowUsesLowWaterHysteresis(t *testing.T) {
	ch := newFakeTransferDataChannel()
	ch.setBufferedAmountReads(
		protocol.FileBufferHighWater+1,
		800*1024,
	)

	done := make(chan error, 1)
	go func() {
		done <- waitForTransferWindow(context.Background(), ch)
	}()

	select {
	case <-ch.lowHandlerRegistered:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for low-water handler registration")
	}

	select {
	case err := <-done:
		t.Fatalf("waitForTransferWindow() returned at 800 KiB: %v", err)
	case <-time.After(50 * time.Millisecond):
	}

	ch.setBufferedAmount(protocol.FileBufferLowWater)
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("waitForTransferWindow() error = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("waitForTransferWindow() did not resume at low water")
	}
}

func TestNodeTransferHandlerInvalidFrameCleansUpload(t *testing.T) {
	root := t.TempDir()
	handler := newNodeTransferHandler(root)
	ch := newFakeTransferDataChannel()
	transferID := "00110011001100110011001100110011"

	openUpload := mustEncodeEnvelope(t, protocol.NewEnvelope(protocol.FileOpenRequestType, transferID, protocol.FileOpenRequestPayload{
		Operation: protocol.FileOperationUpload,
		Path:      "invalid.bin",
		SizeBytes: 1,
	}))
	if err := handler.HandleText(ch, openUpload); err != nil {
		t.Fatalf("HandleText(open) error = %v", err)
	}
	_ = waitForTextEnvelopeType(t, ch, protocol.FileOpenAcceptedType)

	if err := handler.HandleText(ch, []byte("{")); err != nil {
		t.Fatalf("HandleText(invalid) error = %v", err)
	}
	msg := waitForTextEnvelopeType(t, ch, protocol.FileErrorType)
	if msg.RequestID != transferID || msg.Error == nil || msg.Error.Code != "invalid_frame" {
		t.Fatalf("error response = request=%q error=%#v", msg.RequestID, msg.Error)
	}
	assertNoPartFiles(t, root)
}

func TestNodeTransferHandlerSizeMismatchCleansUpload(t *testing.T) {
	root := t.TempDir()
	handler := newNodeTransferHandler(root)
	ch := newFakeTransferDataChannel()
	transferID := "00220022002200220022002200220022"
	payload := []byte("size")

	openUpload := mustEncodeEnvelope(t, protocol.NewEnvelope(protocol.FileOpenRequestType, transferID, protocol.FileOpenRequestPayload{
		Operation: protocol.FileOperationUpload,
		Path:      "size.bin",
		SizeBytes: int64(len(payload)),
	}))
	if err := handler.HandleText(ch, openUpload); err != nil {
		t.Fatalf("HandleText(open) error = %v", err)
	}
	_ = waitForTextEnvelopeType(t, ch, protocol.FileOpenAcceptedType)

	chunk, err := protocol.EncodeFileChunk(transferID, 0, payload)
	if err != nil {
		t.Fatalf("EncodeFileChunk() error = %v", err)
	}
	if err := handler.HandleBinary(ch, chunk); err != nil {
		t.Fatalf("HandleBinary() error = %v", err)
	}
	sum := sha256.Sum256(payload)
	finish := mustEncodeEnvelope(t, protocol.NewEnvelope(protocol.FileFinishType, transferID, protocol.FileFinishPayload{
		SizeBytes: int64(len(payload) + 1),
		SHA256:    hex.EncodeToString(sum[:]),
	}))
	if err := handler.HandleText(ch, finish); err != nil {
		t.Fatalf("HandleText(finish) error = %v", err)
	}
	msg := waitForTextEnvelopeType(t, ch, protocol.FileErrorType)
	if msg.Error == nil || msg.Error.Code != "size_mismatch" {
		t.Fatalf("error = %#v, want size_mismatch", msg.Error)
	}
	assertNoPartFiles(t, root)
}

func TestNodeTransferHandlerUploadRejectsChunkBeyondDeclaredSize(t *testing.T) {
	root := t.TempDir()
	handler := newNodeTransferHandler(root)
	ch := newFakeTransferDataChannel()
	transferID := "00440044004400440044004400440044"

	openUpload := mustEncodeEnvelope(t, protocol.NewEnvelope(protocol.FileOpenRequestType, transferID, protocol.FileOpenRequestPayload{
		Operation: protocol.FileOperationUpload,
		Path:      "oversize.bin",
		SizeBytes: 1,
	}))
	if err := handler.HandleText(ch, openUpload); err != nil {
		t.Fatalf("HandleText(open) error = %v", err)
	}
	_ = waitForTextEnvelopeType(t, ch, protocol.FileOpenAcceptedType)

	chunk, err := protocol.EncodeFileChunk(transferID, 0, []byte("data"))
	if err != nil {
		t.Fatalf("EncodeFileChunk() error = %v", err)
	}
	if err := handler.HandleBinary(ch, chunk); err != nil {
		t.Fatalf("HandleBinary() error = %v", err)
	}

	msg := waitForTextEnvelopeType(t, ch, protocol.FileErrorType)
	if msg.RequestID != transferID || msg.Error == nil || msg.Error.Code != "size_mismatch" {
		t.Fatalf("error response = request=%q error=%#v", msg.RequestID, msg.Error)
	}
	assertNoPartFiles(t, root)
	if _, err := os.Stat(filepath.Join(root, "oversize.bin")); !os.IsNotExist(err) {
		t.Fatalf("oversize.bin stat err = %v, want not exists", err)
	}
}

func TestNodeTransferHandlerUploadFinishMustMatchDeclaredSize(t *testing.T) {
	root := t.TempDir()
	handler := newNodeTransferHandler(root)
	ch := newFakeTransferDataChannel()
	transferID := "00550055005500550055005500550055"
	payload := []byte("x")

	openUpload := mustEncodeEnvelope(t, protocol.NewEnvelope(protocol.FileOpenRequestType, transferID, protocol.FileOpenRequestPayload{
		Operation: protocol.FileOperationUpload,
		Path:      "short.bin",
		SizeBytes: 4,
	}))
	if err := handler.HandleText(ch, openUpload); err != nil {
		t.Fatalf("HandleText(open) error = %v", err)
	}
	_ = waitForTextEnvelopeType(t, ch, protocol.FileOpenAcceptedType)

	chunk, err := protocol.EncodeFileChunk(transferID, 0, payload)
	if err != nil {
		t.Fatalf("EncodeFileChunk() error = %v", err)
	}
	if err := handler.HandleBinary(ch, chunk); err != nil {
		t.Fatalf("HandleBinary() error = %v", err)
	}
	sum := sha256.Sum256(payload)
	finish := mustEncodeEnvelope(t, protocol.NewEnvelope(protocol.FileFinishType, transferID, protocol.FileFinishPayload{
		SizeBytes: int64(len(payload)),
		SHA256:    hex.EncodeToString(sum[:]),
	}))
	if err := handler.HandleText(ch, finish); err != nil {
		t.Fatalf("HandleText(finish) error = %v", err)
	}

	msg := waitForTextEnvelopeType(t, ch, protocol.FileErrorType)
	if msg.Error == nil || msg.Error.Code != "size_mismatch" {
		t.Fatalf("error = %#v, want size_mismatch", msg.Error)
	}
	assertNoPartFiles(t, root)
	if _, err := os.Stat(filepath.Join(root, "short.bin")); !os.IsNotExist(err) {
		t.Fatalf("short.bin stat err = %v, want not exists", err)
	}
}

func TestNodeTransferHandlerUploadRejectsNegativeDeclaredSize(t *testing.T) {
	root := t.TempDir()
	handler := newNodeTransferHandler(root)
	ch := newFakeTransferDataChannel()
	transferID := "00660066006600660066006600660066"

	openUpload := mustEncodeEnvelope(t, protocol.NewEnvelope(protocol.FileOpenRequestType, transferID, protocol.FileOpenRequestPayload{
		Operation: protocol.FileOperationUpload,
		Path:      "negative.bin",
		SizeBytes: -1,
	}))
	if err := handler.HandleText(ch, openUpload); err != nil {
		t.Fatalf("HandleText(open) error = %v", err)
	}

	msg := waitForTextEnvelopeType(t, ch, protocol.FileErrorType)
	if msg.Error == nil || msg.Error.Code != "invalid_frame" {
		t.Fatalf("error = %#v, want invalid_frame", msg.Error)
	}
	assertNoPartFiles(t, root)
}

func TestNodeTransferHandlerZeroByteUploadCompletes(t *testing.T) {
	root := t.TempDir()
	handler := newNodeTransferHandler(root)
	ch := newFakeTransferDataChannel()
	transferID := "00770077007700770077007700770077"

	openUpload := mustEncodeEnvelope(t, protocol.NewEnvelope(protocol.FileOpenRequestType, transferID, protocol.FileOpenRequestPayload{
		Operation: protocol.FileOperationUpload,
		Path:      "empty.bin",
		SizeBytes: 0,
	}))
	if err := handler.HandleText(ch, openUpload); err != nil {
		t.Fatalf("HandleText(open) error = %v", err)
	}
	_ = waitForTextEnvelopeType(t, ch, protocol.FileOpenAcceptedType)

	sum := sha256.Sum256(nil)
	finish := mustEncodeEnvelope(t, protocol.NewEnvelope(protocol.FileFinishType, transferID, protocol.FileFinishPayload{
		SizeBytes: 0,
		SHA256:    hex.EncodeToString(sum[:]),
	}))
	if err := handler.HandleText(ch, finish); err != nil {
		t.Fatalf("HandleText(finish) error = %v", err)
	}

	complete := waitForTextEnvelopeType(t, ch, protocol.FileCompleteType)
	var payload protocol.FileCompletePayload
	decodePayload(t, complete, &payload)
	if payload.SizeBytes != 0 || payload.SHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("complete payload = %#v", payload)
	}
	info, err := os.Stat(filepath.Join(root, "empty.bin"))
	if err != nil {
		t.Fatalf("Stat(empty.bin) error = %v", err)
	}
	if info.Size() != 0 {
		t.Fatalf("empty.bin size = %d, want 0", info.Size())
	}
	assertNoPartFiles(t, root)
}

func TestNodeTransferHandlerDownloadSendFailureReportsIOFailed(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "send-failure.bin"), []byte("payload"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	handler := newNodeTransferHandler(root)
	ch := newFakeTransferDataChannel()
	ch.sendBinaryErr = errors.New("send failed")
	transferID := "00330033003300330033003300330033"

	openDownload := mustEncodeEnvelope(t, protocol.NewEnvelope(protocol.FileOpenRequestType, transferID, protocol.FileOpenRequestPayload{
		Operation: protocol.FileOperationDownload,
		Path:      "send-failure.bin",
	}))
	if err := handler.HandleText(ch, openDownload); err != nil {
		t.Fatalf("HandleText(open) error = %v", err)
	}
	_ = waitForTextEnvelopeType(t, ch, protocol.FileOpenAcceptedType)

	msg := waitForTextEnvelopeType(t, ch, protocol.FileErrorType)
	if msg.RequestID != transferID || msg.Error == nil || msg.Error.Code != "io_failed" {
		t.Fatalf("error response = request=%q error=%#v", msg.RequestID, msg.Error)
	}
	if current := handler.getCurrent(); current != nil {
		t.Fatalf("current transfer = %#v, want nil", current)
	}
}

func TestNodeTransferHandlerInboundQueueOverflowCleansActiveTransfer(t *testing.T) {
	root := t.TempDir()
	handler := newNodeTransferHandler(root, withTransferInboundQueueSize(1))
	t.Cleanup(func() {
		if err := handler.Close(); err != nil {
			t.Errorf("Close() error = %v", err)
		}
	})
	ch := newFakeTransferDataChannel()
	sendStarted, releaseSend := ch.blockTextSends()

	transferID := "00880088008800880088008800880088"
	openUpload := mustEncodeEnvelope(t, protocol.NewEnvelope(protocol.FileOpenRequestType, transferID, protocol.FileOpenRequestPayload{
		Operation: protocol.FileOperationUpload,
		Path:      "overflow.bin",
		SizeBytes: 4,
	}))
	if err := handler.Enqueue(ch, true, openUpload); err != nil {
		t.Fatalf("Enqueue(open) error = %v", err)
	}
	waitForEvent(t, sendStarted, "worker SendText")

	cancel := mustEncodeEnvelope(t, protocol.NewEnvelope(protocol.FileCancelType, transferID, protocol.FileCancelPayload{
		Reason: "queued",
	}))
	if err := handler.Enqueue(ch, true, cancel); err != nil {
		t.Fatalf("Enqueue(cancel) error = %v", err)
	}
	if err := handler.Enqueue(ch, true, cancel); err == nil {
		t.Fatal("Enqueue(overflow) error = nil, want queue overflow")
	}

	close(releaseSend)
	msg := waitForTextEnvelopeType(t, ch, protocol.FileErrorType)
	if msg.RequestID != transferID || msg.Error == nil || msg.Error.Code != "transfer_busy" {
		t.Fatalf("overflow error = request=%q error=%#v", msg.RequestID, msg.Error)
	}
	assertNoPartFiles(t, root)
}

func TestNodeTransferHandlerCloseWaitsForWorkerAndRejectsEnqueue(t *testing.T) {
	root := t.TempDir()
	handler := newNodeTransferHandler(root)
	ch := newFakeTransferDataChannel()
	sendStarted, releaseSend := ch.blockTextSends()

	transferID := "00990099009900990099009900990099"
	openUpload := mustEncodeEnvelope(t, protocol.NewEnvelope(protocol.FileOpenRequestType, transferID, protocol.FileOpenRequestPayload{
		Operation: protocol.FileOperationUpload,
		Path:      "close-worker.bin",
		SizeBytes: 0,
	}))
	if err := handler.Enqueue(ch, true, openUpload); err != nil {
		t.Fatalf("Enqueue(open) error = %v", err)
	}
	waitForEvent(t, sendStarted, "worker SendText")

	closed := make(chan error, 1)
	go func() {
		closed <- handler.Close()
	}()
	select {
	case err := <-closed:
		t.Fatalf("Close() returned before worker stopped: %v", err)
	default:
	}

	close(releaseSend)
	select {
	case err := <-closed:
		if err != nil {
			t.Fatalf("Close() error = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Close() did not wait for worker completion")
	}

	if err := handler.Enqueue(ch, true, openUpload); err == nil {
		t.Fatal("Enqueue() after Close error = nil, want closed rejection")
	}
	assertNoPartFiles(t, root)
}

func TestNodeTransferHandlerUploadIdleTimeoutCleansAndReleasesBusy(t *testing.T) {
	root := t.TempDir()
	handler := newNodeTransferHandler(root, withTransferIdleTimeout(25*time.Millisecond))
	t.Cleanup(func() {
		if err := handler.Close(); err != nil {
			t.Errorf("Close() error = %v", err)
		}
	})
	ch := newFakeTransferDataChannel()
	transferID := "10101010101010101010101010101010"

	openUpload := mustEncodeEnvelope(t, protocol.NewEnvelope(protocol.FileOpenRequestType, transferID, protocol.FileOpenRequestPayload{
		Operation: protocol.FileOperationUpload,
		Path:      "idle-upload.bin",
		SizeBytes: 4,
	}))
	if err := handler.Enqueue(ch, true, openUpload); err != nil {
		t.Fatalf("Enqueue(open) error = %v", err)
	}
	_ = waitForTextEnvelopeType(t, ch, protocol.FileOpenAcceptedType)

	timeout := waitForTextEnvelopeType(t, ch, protocol.FileErrorType)
	if timeout.RequestID != transferID || timeout.Error == nil || timeout.Error.Code != "transfer_timeout" {
		t.Fatalf("timeout response = request=%q error=%#v", timeout.RequestID, timeout.Error)
	}
	assertNoPartFiles(t, root)

	retryID := "20202020202020202020202020202020"
	retry := mustEncodeEnvelope(t, protocol.NewEnvelope(protocol.FileOpenRequestType, retryID, protocol.FileOpenRequestPayload{
		Operation: protocol.FileOperationUpload,
		Path:      "idle-upload.bin",
		SizeBytes: 0,
	}))
	if err := handler.Enqueue(ch, true, retry); err != nil {
		t.Fatalf("Enqueue(retry) error = %v", err)
	}
	accepted := waitForTextEnvelopeType(t, ch, protocol.FileOpenAcceptedType)
	if accepted.RequestID != retryID {
		t.Fatalf("accepted request ID = %q, want %q", accepted.RequestID, retryID)
	}
}

func TestNodeTransferHandlerDownloadBackpressureIdleTimeout(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "idle-download.bin"), []byte("payload"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	handler := newNodeTransferHandler(root, withTransferIdleTimeout(25*time.Millisecond))
	t.Cleanup(func() {
		if err := handler.Close(); err != nil {
			t.Errorf("Close() error = %v", err)
		}
	})
	ch := newFakeTransferDataChannel()
	ch.setBufferedAmount(protocol.FileBufferHighWater + 1)
	transferID := "30303030303030303030303030303030"

	openDownload := mustEncodeEnvelope(t, protocol.NewEnvelope(protocol.FileOpenRequestType, transferID, protocol.FileOpenRequestPayload{
		Operation: protocol.FileOperationDownload,
		Path:      "idle-download.bin",
	}))
	if err := handler.Enqueue(ch, true, openDownload); err != nil {
		t.Fatalf("Enqueue(open) error = %v", err)
	}
	_ = waitForTextEnvelopeType(t, ch, protocol.FileOpenAcceptedType)
	waitForEvent(t, ch.lowHandlerRegistered, "download low-water registration")

	timeout := waitForTextEnvelopeType(t, ch, protocol.FileErrorType)
	if timeout.RequestID != transferID || timeout.Error == nil || timeout.Error.Code != "transfer_timeout" {
		t.Fatalf("timeout response = request=%q error=%#v", timeout.RequestID, timeout.Error)
	}
	if got := ch.binaryCount(); got != 0 {
		t.Fatalf("binary sends while backpressured = %d, want 0", got)
	}
	if current := handler.getCurrent(); current != nil {
		t.Fatalf("current transfer = %#v, want nil", current)
	}
}

func TestNodeTransferHandlerDownloadLowWaterCompletesWithoutTimeout(t *testing.T) {
	root := t.TempDir()
	payload := []byte("payload")
	if err := os.WriteFile(filepath.Join(root, "low-water.bin"), payload, 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	handler := newNodeTransferHandler(root, withTransferIdleTimeout(time.Second))
	t.Cleanup(func() {
		if err := handler.Close(); err != nil {
			t.Errorf("Close() error = %v", err)
		}
	})
	ch := newFakeTransferDataChannel()
	ch.setBufferedAmount(protocol.FileBufferHighWater + 1)
	transferID := "40404040404040404040404040404040"

	openDownload := mustEncodeEnvelope(t, protocol.NewEnvelope(protocol.FileOpenRequestType, transferID, protocol.FileOpenRequestPayload{
		Operation: protocol.FileOperationDownload,
		Path:      "low-water.bin",
	}))
	if err := handler.Enqueue(ch, true, openDownload); err != nil {
		t.Fatalf("Enqueue(open) error = %v", err)
	}
	_ = waitForTextEnvelopeType(t, ch, protocol.FileOpenAcceptedType)
	waitForEvent(t, ch.lowHandlerRegistered, "download low-water registration")

	ch.setBufferedAmount(protocol.FileBufferLowWater)
	chunk := waitForBinaryChunk(t, ch, transferID)
	if !bytes.Equal(chunk.Data, payload) {
		t.Fatalf("download chunk = %q, want %q", chunk.Data, payload)
	}
	finish := waitForTextEnvelopeType(t, ch, protocol.FileFinishType)
	var finishPayload protocol.FileFinishPayload
	decodePayload(t, finish, &finishPayload)

	complete := mustEncodeEnvelope(t, protocol.NewEnvelope(protocol.FileCompleteType, transferID, protocol.FileCompletePayload{
		SizeBytes: finishPayload.SizeBytes,
		SHA256:    finishPayload.SHA256,
	}))
	if err := handler.Enqueue(ch, true, complete); err != nil {
		t.Fatalf("Enqueue(complete) error = %v", err)
	}

	nextID := "50505050505050505050505050505050"
	nextOpen := mustEncodeEnvelope(t, protocol.NewEnvelope(protocol.FileOpenRequestType, nextID, protocol.FileOpenRequestPayload{
		Operation: protocol.FileOperationDownload,
		Path:      "low-water.bin",
	}))
	if err := handler.Enqueue(ch, true, nextOpen); err != nil {
		t.Fatalf("Enqueue(next open) error = %v", err)
	}
	accepted := waitForTextEnvelopeType(t, ch, protocol.FileOpenAcceptedType)
	if accepted.RequestID != nextID {
		t.Fatalf("next accepted request ID = %q, want %q", accepted.RequestID, nextID)
	}
	if raw, ok := ch.takeTextMatching(protocol.FileErrorType); ok {
		t.Fatalf("unexpected timeout error = %s", raw)
	}
}

func TestNodeTransferHandlerDownloadCancelAfterBlockedFirstSendStopsFurtherChunks(t *testing.T) {
	root := t.TempDir()
	payload := bytes.Repeat([]byte("x"), 3*protocol.FileChunkSize)
	if err := os.WriteFile(filepath.Join(root, "cancel-after-send.bin"), payload, 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	handler := newNodeTransferHandler(root)
	ch := newFakeTransferDataChannel()
	sendStarted, releaseSend := ch.blockFirstBinarySend()
	released := false
	t.Cleanup(func() {
		if !released {
			close(releaseSend)
		}
		if err := handler.Close(); err != nil {
			t.Errorf("Close() error = %v", err)
		}
	})

	transferID := "60606060606060606060606060606060"
	openDownload := mustEncodeEnvelope(t, protocol.NewEnvelope(protocol.FileOpenRequestType, transferID, protocol.FileOpenRequestPayload{
		Operation: protocol.FileOperationDownload,
		Path:      "cancel-after-send.bin",
	}))
	if err := handler.Enqueue(ch, true, openDownload); err != nil {
		t.Fatalf("Enqueue(open) error = %v", err)
	}
	_ = waitForTextEnvelopeType(t, ch, protocol.FileOpenAcceptedType)
	waitForEvent(t, sendStarted, "first download Send")

	current := handler.getCurrent()
	if current == nil || current.download == nil {
		t.Fatal("active download missing while first Send is blocked")
	}
	cancelled := current.download.ctx.Done()

	cancel := mustEncodeEnvelope(t, protocol.NewEnvelope(protocol.FileCancelType, transferID, protocol.FileCancelPayload{
		Reason: "test_cancel",
	}))
	if err := handler.Enqueue(ch, true, cancel); err != nil {
		t.Fatalf("Enqueue(cancel) error = %v", err)
	}
	waitForEvent(t, cancelled, "download cancellation")

	close(releaseSend)
	released = true
	first := waitForBinaryChunk(t, ch, transferID)
	if first.Offset != 0 {
		t.Fatalf("first chunk offset = %d, want 0", first.Offset)
	}

	closed := make(chan error, 1)
	go func() {
		closed <- handler.Close()
	}()
	select {
	case err := <-closed:
		if err != nil {
			t.Fatalf("Close() error = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Close() did not complete within 2 seconds")
	}
	if got := ch.binaryCount(); got != 0 {
		t.Fatalf("chunks sent after cancellation = %d, want 0", got)
	}
}

type fakeTransferDataChannel struct {
	mu                   sync.Mutex
	texts                []string
	binaries             [][]byte
	textReady            chan struct{}
	binaryReady          chan struct{}
	bufferedAmount       uint64
	bufferedAmountReads  []uint64
	bufferedAmountRead   chan struct{}
	lowThreshold         uint64
	onLow                func()
	lowHandlerRegistered chan struct{}
	lowHandlerOnce       sync.Once
	sendBinaryErr        error
	sendBinaryStarted    chan struct{}
	sendBinaryStartOnce  sync.Once
	sendBinaryRelease    <-chan struct{}
	sendBinaryBlocked    bool
	sendTextStarted      chan struct{}
	sendTextStartOnce    sync.Once
	sendTextRelease      <-chan struct{}
}

func newFakeTransferDataChannel() *fakeTransferDataChannel {
	return &fakeTransferDataChannel{
		lowHandlerRegistered: make(chan struct{}),
		textReady:            make(chan struct{}, 1),
		binaryReady:          make(chan struct{}, 1),
		bufferedAmountRead:   make(chan struct{}, 16),
		sendTextStarted:      make(chan struct{}),
	}
}

func (f *fakeTransferDataChannel) Send(data []byte) error {
	f.mu.Lock()
	if f.sendBinaryErr != nil {
		f.mu.Unlock()
		return f.sendBinaryErr
	}
	release := f.sendBinaryRelease
	shouldBlock := release != nil && !f.sendBinaryBlocked
	if shouldBlock {
		f.sendBinaryBlocked = true
	}
	f.mu.Unlock()
	if shouldBlock {
		f.sendBinaryStartOnce.Do(func() {
			close(f.sendBinaryStarted)
		})
		<-release
	}

	f.mu.Lock()
	f.binaries = append(f.binaries, append([]byte(nil), data...))
	f.mu.Unlock()
	signalEvent(f.binaryReady)
	return nil
}

func (f *fakeTransferDataChannel) SendText(text string) error {
	f.mu.Lock()
	release := f.sendTextRelease
	f.mu.Unlock()
	if release != nil {
		f.sendTextStartOnce.Do(func() {
			close(f.sendTextStarted)
		})
		<-release
	}

	f.mu.Lock()
	f.texts = append(f.texts, text)
	f.mu.Unlock()
	signalEvent(f.textReady)
	return nil
}

func (f *fakeTransferDataChannel) BufferedAmount() uint64 {
	f.mu.Lock()
	var amount uint64
	if len(f.bufferedAmountReads) > 0 {
		amount = f.bufferedAmountReads[0]
		f.bufferedAmountReads = f.bufferedAmountReads[1:]
	} else {
		amount = f.bufferedAmount
	}
	f.mu.Unlock()
	signalEvent(f.bufferedAmountRead)
	return amount
}

func (f *fakeTransferDataChannel) SetBufferedAmountLowThreshold(threshold uint64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lowThreshold = threshold
}

func (f *fakeTransferDataChannel) OnBufferedAmountLow(fn func()) {
	f.mu.Lock()
	f.onLow = fn
	f.mu.Unlock()
	f.lowHandlerOnce.Do(func() {
		close(f.lowHandlerRegistered)
	})
}

func (f *fakeTransferDataChannel) setBufferedAmount(amount uint64) {
	f.mu.Lock()
	f.bufferedAmount = amount
	onLow := f.onLow
	threshold := f.lowThreshold
	f.mu.Unlock()
	if amount <= threshold && onLow != nil {
		onLow()
	}
}

func (f *fakeTransferDataChannel) setBufferedAmountReads(amounts ...uint64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.bufferedAmountReads = append([]uint64(nil), amounts...)
	if len(amounts) > 0 {
		f.bufferedAmount = amounts[len(amounts)-1]
	}
}

func (f *fakeTransferDataChannel) textCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.texts)
}

func (f *fakeTransferDataChannel) blockTextSends() (<-chan struct{}, chan struct{}) {
	f.mu.Lock()
	defer f.mu.Unlock()
	release := make(chan struct{})
	f.sendTextRelease = release
	return f.sendTextStarted, release
}

func (f *fakeTransferDataChannel) blockFirstBinarySend() (<-chan struct{}, chan struct{}) {
	f.mu.Lock()
	defer f.mu.Unlock()
	release := make(chan struct{})
	f.sendBinaryStarted = make(chan struct{})
	f.sendBinaryRelease = release
	return f.sendBinaryStarted, release
}

func (f *fakeTransferDataChannel) takeTextMatching(messageType string) (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, text := range f.texts {
		var msg protocol.Envelope
		if err := json.Unmarshal([]byte(text), &msg); err != nil {
			continue
		}
		if msg.Type != messageType {
			continue
		}
		f.texts = append(f.texts[:i], f.texts[i+1:]...)
		return text, true
	}
	return "", false
}

func (f *fakeTransferDataChannel) takeBinaryMatching(transferID string) ([]byte, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, raw := range f.binaries {
		chunk, err := protocol.DecodeFileChunk(raw)
		if err != nil || chunk.TransferID != transferID {
			continue
		}
		data := append([]byte(nil), raw...)
		f.binaries = append(f.binaries[:i], f.binaries[i+1:]...)
		return data, true
	}
	return nil, false
}

func (f *fakeTransferDataChannel) binaryCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.binaries)
}

func waitForTextEnvelopeType(t *testing.T, ch *fakeTransferDataChannel, messageType string) protocol.Envelope {
	t.Helper()

	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	for {
		if raw, ok := ch.takeTextMatching(messageType); ok {
			var msg protocol.Envelope
			if err := json.Unmarshal([]byte(raw), &msg); err != nil {
				t.Fatalf("json.Unmarshal(%q) error = %v", raw, err)
			}
			return msg
		}
		select {
		case <-ch.textReady:
		case <-timer.C:
			t.Fatalf("timed out waiting for %s message", messageType)
		}
	}
}

func waitForBinaryChunk(t *testing.T, ch *fakeTransferDataChannel, transferID string) protocol.FileChunk {
	t.Helper()

	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	for {
		if raw, ok := ch.takeBinaryMatching(transferID); ok {
			chunk, err := protocol.DecodeFileChunk(raw)
			if err != nil {
				t.Fatalf("DecodeFileChunk() error = %v", err)
			}
			return chunk
		}
		select {
		case <-ch.binaryReady:
		case <-timer.C:
			t.Fatalf("timed out waiting for binary chunk for %s", transferID)
		}
	}
}

func waitForEvent(t *testing.T, event <-chan struct{}, description string) {
	t.Helper()
	select {
	case <-event:
	case <-time.After(time.Second):
		t.Fatalf("timed out waiting for %s", description)
	}
}

func signalEvent(event chan struct{}) {
	select {
	case event <- struct{}{}:
	default:
	}
}

func mustEncodeEnvelope(t *testing.T, msg protocol.Envelope) []byte {
	t.Helper()

	raw, err := protocol.Encode(msg)
	if err != nil {
		t.Fatalf("Encode() error = %v", err)
	}
	return raw
}

func decodePayload(t *testing.T, msg protocol.Envelope, target any) {
	t.Helper()

	if err := msg.DecodePayload(target); err != nil {
		t.Fatalf("DecodePayload() error = %v", err)
	}
}

func assertNoPartFiles(t *testing.T, root string) {
	t.Helper()

	partFiles, err := filepath.Glob(filepath.Join(root, ".p2peer-*.part"))
	if err != nil {
		t.Fatalf("Glob() error = %v", err)
	}
	if len(partFiles) != 0 {
		t.Fatalf("part files = %v, want none", partFiles)
	}
}
