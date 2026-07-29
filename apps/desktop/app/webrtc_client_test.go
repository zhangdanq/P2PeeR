package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	pion "github.com/pion/webrtc/v4"
	"github.com/zth/p2peer/apps/shared/protocol"
)

type fakeSignalOpener struct {
	conn  signalConn
	err   error
	token string
}

func (f *fakeSignalOpener) OpenSignalChannel(_ context.Context, token string) (signalConn, error) {
	f.token = token
	return f.conn, f.err
}

type fakeSignalConn struct {
	mu     sync.Mutex
	writes []signalMessage
	closed bool
	readCh chan struct{}
}

func (f *fakeSignalConn) ReadJSON(v any) error {
	_ = v
	f.mu.Lock()
	if f.closed {
		f.mu.Unlock()
		return io.EOF
	}
	if f.readCh == nil {
		f.readCh = make(chan struct{})
	}
	readCh := f.readCh
	f.mu.Unlock()

	<-readCh
	return io.EOF
}

func (f *fakeSignalConn) WriteJSON(v any) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}

	var msg signalMessage
	if err := json.Unmarshal(raw, &msg); err != nil {
		return err
	}
	f.writes = append(f.writes, msg)
	return nil
}

func (f *fakeSignalConn) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return nil
	}
	f.closed = true
	if f.readCh != nil {
		close(f.readCh)
	}
	return nil
}

func (f *fakeSignalConn) Writes() []signalMessage {
	f.mu.Lock()
	defer f.mu.Unlock()

	out := make([]signalMessage, len(f.writes))
	copy(out, f.writes)
	return out
}

func TestWebRTCClient_StartSessionCreatesOfferAndMovesToAwaitingAnswer(t *testing.T) {
	conn := &fakeSignalConn{}
	opener := &fakeSignalOpener{conn: conn}
	client := NewWebRTCClient(
		"desktop-1",
		opener,
		WithSessionIDGenerator(func(nodeID string) string {
			if nodeID != "node-dev-001" {
				t.Fatalf("nodeID = %s", nodeID)
			}
			return "sess-1"
		}),
	)

	result, err := client.StartSession(context.Background(), "token-1", "node-dev-001")
	if err != nil {
		t.Fatalf("StartSession() error = %v", err)
	}
	defer client.failSession(client.session)

	if result.Status != connectionStateAwaitingAnswer {
		t.Fatalf("status = %s", result.Status)
	}
	if client.State() != connectionStateAwaitingAnswer {
		t.Fatalf("client state = %s", client.State())
	}
	if opener.token != "token-1" {
		t.Fatalf("token = %s", opener.token)
	}
	if client.session == nil || client.session.pc == nil {
		t.Fatal("expected active peer connection session")
	}
	if client.session.controlDC == nil || client.session.controlDC.Label() != controlDataChannelLabel {
		t.Fatal("expected control data channel")
	}
	if client.session.catalogDC == nil || client.session.catalogDC.Label() != catalogDataChannelLabel {
		t.Fatal("expected catalog data channel")
	}
	if client.session.transferDC == nil || client.session.transferDC.Label() != transferDataChannelLabel {
		t.Fatal("expected transfer data channel")
	}
	if client.session.transfer == nil {
		t.Fatal("expected transfer client")
	}
	if client.session.sshDC == nil || client.session.sshDC.Label() != sshDataChannelLabel {
		t.Fatal("expected SSH data channel")
	}
	if client.session.ssh == nil {
		t.Fatal("expected SSH tunnel client")
	}

	writes := conn.Writes()
	if len(writes) == 0 {
		t.Fatal("expected at least one signaling message")
	}

	offer, ok := findSignalMessage(writes, "webrtc.offer")
	if !ok {
		t.Fatalf("expected offer in signaling writes, got %#v", writes)
	}
	if offer.Type != "webrtc.offer" {
		t.Fatalf("type = %s", offer.Type)
	}
	if offer.SessionID != "sess-1" {
		t.Fatalf("session_id = %s", offer.SessionID)
	}
	if offer.NodeID != "node-dev-001" {
		t.Fatalf("node_id = %s", offer.NodeID)
	}
	if offer.PeerID != "desktop-1" {
		t.Fatalf("peer_id = %s", offer.PeerID)
	}

	var body sessionDescriptionBody
	if err := decodeSignalBody(offer.Body, &body); err != nil {
		t.Fatalf("decodeSignalBody() error = %v", err)
	}
	if body.Type != "offer" {
		t.Fatalf("body type = %s", body.Type)
	}
	if body.SDP == "" {
		t.Fatal("expected non-empty sdp")
	}
}

func TestWebRTCClient_StartSessionRequiresNodeID(t *testing.T) {
	client := NewWebRTCClient("desktop-1", &fakeSignalOpener{conn: &fakeSignalConn{}})

	if _, err := client.StartSession(context.Background(), "token-1", ""); err == nil {
		t.Fatal("expected StartSession() to reject empty node id")
	}
}

func TestWebRTCSessionTerminationWakesControlAndTransferWaiters(t *testing.T) {
	tests := []struct {
		name   string
		wait   func(*WebRTCClient, *webrtcSession) error
		finish func(*WebRTCClient, *webrtcSession)
	}{
		{
			name: "fail wakes control hello",
			wait: func(_ *WebRTCClient, session *webrtcSession) error {
				return session.waitForControlHello(context.Background())
			},
			finish: func(client *WebRTCClient, session *webrtcSession) {
				client.failSession(session)
			},
		},
		{
			name: "fail wakes transfer open",
			wait: func(_ *WebRTCClient, session *webrtcSession) error {
				return session.waitForTransferOpen(context.Background())
			},
			finish: func(client *WebRTCClient, session *webrtcSession) {
				client.failSession(session)
			},
		},
		{
			name: "fail wakes SSH open",
			wait: func(_ *WebRTCClient, session *webrtcSession) error {
				return session.waitForSSHOpen(context.Background())
			},
			finish: func(client *WebRTCClient, session *webrtcSession) {
				client.failSession(session)
			},
		},
		{
			name: "clear wakes control hello",
			wait: func(_ *WebRTCClient, session *webrtcSession) error {
				return session.waitForControlHello(context.Background())
			},
			finish: func(client *WebRTCClient, session *webrtcSession) {
				client.clearSession(session)
			},
		},
		{
			name: "clear wakes transfer open",
			wait: func(_ *WebRTCClient, session *webrtcSession) error {
				return session.waitForTransferOpen(context.Background())
			},
			finish: func(client *WebRTCClient, session *webrtcSession) {
				client.clearSession(session)
			},
		},
		{
			name: "clear wakes SSH open",
			wait: func(_ *WebRTCClient, session *webrtcSession) error {
				return session.waitForSSHOpen(context.Background())
			},
			finish: func(client *WebRTCClient, session *webrtcSession) {
				client.clearSession(session)
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			client, session, _ := newTransferTestSession()
			result := make(chan error, 1)
			go func() {
				result <- tc.wait(client, session)
			}()

			tc.finish(client, session)
			select {
			case err := <-result:
				if err == nil {
					t.Fatal("wait returned nil after session termination")
				}
			case <-time.After(250 * time.Millisecond):
				t.Fatal("session termination did not wake waiter")
			}
		})
	}
}

func TestWebRTCClientUploadWaitsForTransferChannelOpen(t *testing.T) {
	source := filepath.Join(t.TempDir(), "empty.bin")
	if err := os.WriteFile(source, nil, 0o644); err != nil {
		t.Fatal(err)
	}

	client, session, dc := newTransferTestSession()
	session.markControlHelloSent()
	session.markControlHelloReceived()
	done := make(chan transferCallResult, 1)
	go func() {
		update, err := client.UploadFile(context.Background(), source, "empty.bin", nil)
		done <- transferCallResult{update: update, err: err}
	}()

	time.Sleep(50 * time.Millisecond)
	if envelopes := dc.envelopesOfType(t, protocol.FileOpenRequestType); len(envelopes) != 0 {
		t.Fatalf("upload started before transfer channel opened: %#v", envelopes)
	}

	session.markTransferOpen()
	dc.waitForEnvelopeType(t, protocol.FileOpenRequestType)
	if err := session.transfer.handleText(mustEnvelope(t, protocol.FileOpenAcceptedType, testTransferID, protocol.FileOpenAcceptedPayload{
		Path:      "empty.bin",
		SizeBytes: 0,
		ChunkSize: protocol.FileChunkSize,
	})); err != nil {
		t.Fatal(err)
	}
	dc.waitForEnvelopeType(t, protocol.FileFinishType)
	sum := sha256.Sum256(nil)
	if err := session.transfer.handleText(mustEnvelope(t, protocol.FileCompleteType, testTransferID, protocol.FileCompletePayload{
		SizeBytes: 0,
		SHA256:    fmtSHA256(sum),
	})); err != nil {
		t.Fatal(err)
	}

	result := <-done
	if result.err != nil || result.update == nil || result.update.State != transferStateCompleted {
		t.Fatalf("UploadFile() result = %#v, error = %v", result.update, result.err)
	}
}

func TestWebRTCClientDownloadAndCancelUseActiveSession(t *testing.T) {
	client, session, dc := newTransferTestSession()
	session.markControlHelloSent()
	session.markControlHelloReceived()
	session.markTransferOpen()
	destination := filepath.Join(t.TempDir(), "cancel.bin")
	updates := newTransferUpdateCollector()
	done := make(chan transferCallResult, 1)

	go func() {
		update, err := client.DownloadFile(context.Background(), "cancel.bin", destination, updates.add)
		done <- transferCallResult{update: update, err: err}
	}()

	dc.waitForEnvelopeType(t, protocol.FileOpenRequestType)
	if err := session.transfer.handleText(mustEnvelope(t, protocol.FileOpenAcceptedType, testTransferID, protocol.FileOpenAcceptedPayload{
		Path:      "cancel.bin",
		SizeBytes: 7,
		ChunkSize: protocol.FileChunkSize,
	})); err != nil {
		t.Fatal(err)
	}
	if err := client.CancelTransfer(testTransferID); err != nil {
		t.Fatalf("CancelTransfer() error = %v", err)
	}

	result := <-done
	if result.err == nil || result.update == nil || result.update.State != transferStateCancelled {
		t.Fatalf("DownloadFile() result = %#v, error = %v", result.update, result.err)
	}
	partPath := filepath.Join(filepath.Dir(destination), ".p2peer-"+testTransferID+".part")
	if _, err := os.Stat(partPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("part file still exists: %v", err)
	}
	dc.waitForEnvelopeType(t, protocol.FileCancelType)
}

func TestWebRTCSessionFailureCancelsActiveUploadAndDownload(t *testing.T) {
	tests := []struct {
		name  string
		start func(*testing.T, *WebRTCClient, *webrtcSession, *fakeTransferChannel, *transferUpdateCollector) <-chan transferCallResult
	}{
		{
			name: "upload",
			start: func(t *testing.T, client *WebRTCClient, _ *webrtcSession, _ *fakeTransferChannel, updates *transferUpdateCollector) <-chan transferCallResult {
				source := filepath.Join(t.TempDir(), "upload.bin")
				if err := os.WriteFile(source, []byte("payload"), 0o644); err != nil {
					t.Fatal(err)
				}
				done := make(chan transferCallResult, 1)
				go func() {
					update, err := client.UploadFile(context.Background(), source, "upload.bin", updates.add)
					done <- transferCallResult{update: update, err: err}
				}()
				return done
			},
		},
		{
			name: "download",
			start: func(t *testing.T, client *WebRTCClient, session *webrtcSession, dc *fakeTransferChannel, updates *transferUpdateCollector) <-chan transferCallResult {
				destination := filepath.Join(t.TempDir(), "download.bin")
				done := make(chan transferCallResult, 1)
				go func() {
					update, err := client.DownloadFile(context.Background(), "download.bin", destination, updates.add)
					done <- transferCallResult{update: update, err: err}
				}()
				dc.waitForEnvelopeType(t, protocol.FileOpenRequestType)
				if err := session.transfer.handleText(mustEnvelope(t, protocol.FileOpenAcceptedType, testTransferID, protocol.FileOpenAcceptedPayload{
					Path:      "download.bin",
					SizeBytes: 7,
					ChunkSize: protocol.FileChunkSize,
				})); err != nil {
					t.Fatal(err)
				}
				return done
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			client, session, dc := newTransferTestSession()
			session.markControlHelloSent()
			session.markControlHelloReceived()
			session.markTransferOpen()
			updates := newTransferUpdateCollector()
			done := tc.start(t, client, session, dc, updates)
			dc.waitForEnvelopeType(t, protocol.FileOpenRequestType)
			tr, err := session.transfer.activeTransfer(testTransferID)
			if err != nil {
				t.Fatal(err)
			}

			client.failSession(session)
			select {
			case result := <-done:
				if result.err == nil || result.update == nil || result.update.State != transferStateCancelled {
					t.Fatalf("terminal result = %#v, error = %v", result.update, result.err)
				}
			case <-time.After(time.Second):
				t.Fatal("session failure did not wake active transfer")
			}
			<-tr.notifierDone
			all := updates.all()
			if got := all[len(all)-1].State; got != transferStateCancelled {
				t.Fatalf("last progress state = %q", got)
			}
		})
	}
}

func TestWebRTCClientRoutesTransferTextAndBinaryMessages(t *testing.T) {
	client, session, dc := newTransferTestSession()
	destination := filepath.Join(t.TempDir(), "routed.bin")
	data := []byte("payload")
	done := make(chan transferCallResult, 1)
	go func() {
		update, err := session.transfer.download(context.Background(), "routed.bin", destination, nil)
		done <- transferCallResult{update: update, err: err}
	}()

	dc.waitForEnvelopeType(t, protocol.FileOpenRequestType)
	if err := client.handleTransferDataChannelMessage(session, pion.DataChannelMessage{
		Data: mustEnvelope(t, protocol.FileOpenAcceptedType, testTransferID, protocol.FileOpenAcceptedPayload{
			Path:      "routed.bin",
			SizeBytes: int64(len(data)),
			ChunkSize: protocol.FileChunkSize,
		}),
		IsString: true,
	}); err != nil {
		t.Fatal(err)
	}
	if err := client.handleTransferDataChannelMessage(session, pion.DataChannelMessage{
		Data: mustChunk(t, testTransferID, 0, data),
	}); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	if err := client.handleTransferDataChannelMessage(session, pion.DataChannelMessage{
		Data: mustEnvelope(t, protocol.FileFinishType, testTransferID, protocol.FileFinishPayload{
			SizeBytes: int64(len(data)),
			SHA256:    fmtSHA256(sum),
		}),
		IsString: true,
	}); err != nil {
		t.Fatal(err)
	}

	result := <-done
	if result.err != nil || result.update == nil || result.update.State != transferStateCompleted {
		t.Fatalf("routed download result = %#v, error = %v", result.update, result.err)
	}
}

func TestWebRTCTransferMessageEntryDoesNotBlockOnWorkerIO(t *testing.T) {
	client, session, dc := newTransferTestSession()
	destination := filepath.Join(t.TempDir(), "queued.bin")
	data := []byte("payload")
	ackEntered := make(chan struct{}, 1)
	releaseAck := make(chan struct{})
	dc.blockTextType(protocol.FileAckType, ackEntered, releaseAck)
	done := make(chan transferCallResult, 1)
	go func() {
		update, err := session.transfer.download(context.Background(), "queued.bin", destination, nil)
		done <- transferCallResult{update: update, err: err}
	}()

	dc.waitForEnvelopeType(t, protocol.FileOpenRequestType)
	if err := session.transfer.handleText(mustEnvelope(t, protocol.FileOpenAcceptedType, testTransferID, protocol.FileOpenAcceptedPayload{
		Path:      "queued.bin",
		SizeBytes: int64(len(data)),
		ChunkSize: protocol.FileChunkSize,
	})); err != nil {
		t.Fatal(err)
	}

	returned := make(chan error, 1)
	go func() {
		returned <- client.handleTransferDataChannelMessage(session, pion.DataChannelMessage{
			Data: mustChunk(t, testTransferID, 0, data),
		})
	}()
	returnedBeforeRelease := false
	select {
	case err := <-returned:
		if err != nil {
			t.Fatalf("handleTransferDataChannelMessage() error = %v", err)
		}
		returnedBeforeRelease = true
	case <-time.After(100 * time.Millisecond):
	}

	select {
	case <-ackEntered:
	case <-time.After(time.Second):
		t.Fatal("worker did not reach blocked ACK send")
	}
	close(releaseAck)
	if !returnedBeforeRelease {
		select {
		case err := <-returned:
			if err != nil {
				t.Fatalf("handleTransferDataChannelMessage() error = %v", err)
			}
		case <-time.After(time.Second):
			t.Fatal("message entry did not return after worker release")
		}
		t.Fatal("message entry blocked on worker I/O")
	}

	session.transfer.closeWithError(errors.New("test close"))
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("download did not stop")
	}
}

func TestWebRTCConnectionStateCallbackQueuesTeardownWithoutBlocking(t *testing.T) {
	client, session, dc := newTransferTestSession()
	destination := filepath.Join(t.TempDir(), "teardown.bin")
	data := []byte("payload")
	ackEntered := make(chan struct{}, 1)
	releaseAck := make(chan struct{})
	dc.blockTextType(protocol.FileAckType, ackEntered, releaseAck)
	done := make(chan transferCallResult, 1)
	go func() {
		update, err := session.transfer.download(context.Background(), "teardown.bin", destination, nil)
		done <- transferCallResult{update: update, err: err}
	}()
	dc.waitForEnvelopeType(t, protocol.FileOpenRequestType)
	if err := session.transfer.handleText(mustEnvelope(t, protocol.FileOpenAcceptedType, testTransferID, protocol.FileOpenAcceptedPayload{
		Path:      "teardown.bin",
		SizeBytes: int64(len(data)),
		ChunkSize: protocol.FileChunkSize,
	})); err != nil {
		t.Fatal(err)
	}
	if !session.transfer.enqueueInbound(mustChunk(t, testTransferID, 0, data), false) {
		t.Fatal("failed to enqueue binary frame")
	}
	select {
	case <-ackEntered:
	case <-time.After(time.Second):
		t.Fatal("worker did not block in ACK send")
	}

	callbackDone := make(chan struct{})
	go func() {
		client.handlePeerConnectionState(session, pion.PeerConnectionStateFailed)
		close(callbackDone)
	}()
	select {
	case <-callbackDone:
	case <-time.After(100 * time.Millisecond):
		close(releaseAck)
		t.Fatal("connection state callback blocked on teardown")
	}

	close(releaseAck)
	select {
	case result := <-done:
		if result.err == nil || result.update == nil || result.update.State != transferStateCancelled {
			t.Fatalf("teardown result = %#v, error = %v", result.update, result.err)
		}
	case <-time.After(time.Second):
		t.Fatal("queued teardown did not cancel transfer")
	}
}

func newTransferTestSession() (*WebRTCClient, *webrtcSession, *fakeTransferChannel) {
	dc := newFakeTransferChannel()
	transfer := newTransferClient(dc)
	transfer.newID = func() (string, error) { return testTransferID, nil }
	session := &webrtcSession{
		controlHelloDone: make(chan struct{}),
		catalogOpenDone:  make(chan struct{}),
		transferOpenDone: make(chan struct{}),
		sshOpenDone:      make(chan struct{}),
		doneCh:           make(chan struct{}),
		teardownCh:       make(chan sessionTeardownRequest, 1),
		teardownDone:     make(chan struct{}),
		transfer:         transfer,
	}
	client := NewWebRTCClient("desktop-test", nil)
	client.session = session
	client.startSessionTeardownWorker(session)
	return client, session, dc
}

func fmtSHA256(sum [sha256.Size]byte) string {
	const hexDigits = "0123456789abcdef"
	out := make([]byte, sha256.Size*2)
	for index, value := range sum {
		out[index*2] = hexDigits[value>>4]
		out[index*2+1] = hexDigits[value&0x0f]
	}
	return string(out)
}

func findSignalMessage(messages []signalMessage, messageType string) (signalMessage, bool) {
	for _, msg := range messages {
		if msg.Type == messageType {
			return msg, true
		}
	}
	return signalMessage{}, false
}
