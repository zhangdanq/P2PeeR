package webrtc

import (
	"bytes"
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	pion "github.com/pion/webrtc/v4"
	"github.com/zth/p2peer/apps/shared/protocol"
)

func TestManager_HandleOfferReturnsAnswer(t *testing.T) {
	mgr, err := NewManager("node-dev-001")
	if err != nil {
		t.Fatalf("NewManager() error = %v", err)
	}

	offerer, offer := newOfferPeer(t)
	defer offerer.Close()

	answer, err := mgr.HandleOffer("sess-1", offer.SDP)
	if err != nil {
		t.Fatalf("HandleOffer() error = %v", err)
	}
	if strings.TrimSpace(answer) == "" {
		t.Fatal("expected non-empty answer")
	}

	if err := offerer.SetRemoteDescription(pion.SessionDescription{
		Type: pion.SDPTypeAnswer,
		SDP:  answer,
	}); err != nil {
		t.Fatalf("SetRemoteDescription() error = %v", err)
	}
}

func TestManager_AddICECandidateBuffersBeforeOffer(t *testing.T) {
	mgr, err := NewManager("node-dev-001")
	if err != nil {
		t.Fatalf("NewManager() error = %v", err)
	}

	err = mgr.AddICECandidate("missing-session", `{"candidate":"candidate:1 1 udp 1 127.0.0.1 3478 typ host"}`)
	if err != nil {
		t.Fatalf("AddICECandidate() error = %v", err)
	}
}

func TestManager_WithCatalogRootConfiguresMediaRoot(t *testing.T) {
	root := t.TempDir()

	mgr, err := NewManager("node-dev-001", WithCatalogRoot(root))
	if err != nil {
		t.Fatalf("NewManager() error = %v", err)
	}

	if got := mgr.mediaRoot; got != root {
		t.Fatalf("mediaRoot = %q, want %q", got, root)
	}
}

func TestManager_CloseSessionCleansActiveUploadAndRejectsLateOpen(t *testing.T) {
	root := t.TempDir()
	mgr, err := NewManager("node-dev-001", WithCatalogRoot(root))
	if err != nil {
		t.Fatalf("NewManager() error = %v", err)
	}

	sess, err := mgr.ensureSession("sess-close")
	if err != nil {
		t.Fatalf("ensureSession() error = %v", err)
	}

	ch := newFakeTransferDataChannel()
	transferID := "00112233445566778899aabbccddeeff"
	payload := bytes.Repeat([]byte("a"), protocol.FileChunkSize)

	openUpload := mustEncodeEnvelope(t, protocol.NewEnvelope(protocol.FileOpenRequestType, transferID, protocol.FileOpenRequestPayload{
		Operation: protocol.FileOperationUpload,
		Path:      "cleanup.bin",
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

	partFiles, err := filepath.Glob(filepath.Join(root, ".p2peer-*.part"))
	if err != nil {
		t.Fatalf("Glob() error = %v", err)
	}
	if len(partFiles) != 1 {
		t.Fatalf("part files before close = %v, want exactly one active part", partFiles)
	}

	if err := mgr.closeSession("sess-close"); err != nil {
		t.Fatalf("closeSession() error = %v", err)
	}

	partFiles, err = filepath.Glob(filepath.Join(root, ".p2peer-*.part"))
	if err != nil {
		t.Fatalf("Glob() after close error = %v", err)
	}
	if len(partFiles) != 0 {
		t.Fatalf("part files after close = %v, want cleanup", partFiles)
	}
	if _, err := os.Stat(filepath.Join(root, "cleanup.bin")); !os.IsNotExist(err) {
		t.Fatalf("cleanup.bin stat err = %v, want not exists", err)
	}

	lateCh := newFakeTransferDataChannel()
	lateID := "ffeeddccbbaa99887766554433221100"
	lateOpen := mustEncodeEnvelope(t, protocol.NewEnvelope(protocol.FileOpenRequestType, lateID, protocol.FileOpenRequestPayload{
		Operation: protocol.FileOperationUpload,
		Path:      "late.bin",
		SizeBytes: 4,
	}))
	if err := mgr.handleTransferDataChannelMessage(sess, lateCh, pion.DataChannelMessage{
		IsString: true,
		Data:     lateOpen,
	}); err == nil {
		t.Fatal("handleTransferDataChannelMessage(late open) error = nil, want closed rejection")
	}
	if got := lateCh.textCount(); got != 0 {
		t.Fatalf("late open outbound messages = %d, want 0", got)
	}
	assertNoPartFiles(t, root)
}

func TestSessionCloseTransferPermanentlyRejectsLateOpen(t *testing.T) {
	root := t.TempDir()
	mgr, err := NewManager("node-dev-001", WithCatalogRoot(root))
	if err != nil {
		t.Fatalf("NewManager() error = %v", err)
	}
	sess := &session{
		transferHandler: newNodeTransferHandler(root),
	}
	if err := sess.closeTransfer(); err != nil {
		t.Fatalf("closeTransfer() error = %v", err)
	}

	ch := newFakeTransferDataChannel()
	lateOpen := mustEncodeEnvelope(t, protocol.NewEnvelope(protocol.FileOpenRequestType, "12341234123412341234123412341234", protocol.FileOpenRequestPayload{
		Operation: protocol.FileOperationUpload,
		Path:      "late-direct.bin",
		SizeBytes: 4,
	}))
	if err := mgr.handleTransferDataChannelMessage(sess, ch, pion.DataChannelMessage{
		IsString: true,
		Data:     lateOpen,
	}); err == nil {
		t.Fatal("handleTransferDataChannelMessage(late open) error = nil, want closed rejection")
	}
	if got := ch.textCount(); got != 0 {
		t.Fatalf("late open outbound messages = %d, want 0", got)
	}
	assertNoPartFiles(t, root)
}

func TestManager_BindTransferDataChannelRejectsUnreliableConfiguration(t *testing.T) {
	mgr, err := NewManager("node-dev-001", WithCatalogRoot(t.TempDir()))
	if err != nil {
		t.Fatalf("NewManager() error = %v", err)
	}
	zero := uint16(0)

	tests := []struct {
		name              string
		ordered           bool
		maxRetransmits    *uint16
		maxPacketLifeTime *uint16
	}{
		{
			name:    "unordered",
			ordered: false,
		},
		{
			name:           "limited retransmits",
			ordered:        true,
			maxRetransmits: &zero,
		},
		{
			name:              "limited packet lifetime",
			ordered:           true,
			maxPacketLifeTime: &zero,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ch := newFakeIncomingTransferDataChannel(tc.ordered, tc.maxRetransmits, tc.maxPacketLifeTime)
			err := mgr.bindTransferDataChannel(&session{}, ch)
			if err == nil {
				t.Fatal("bindTransferDataChannel() error = nil, want rejection")
			}
			if !ch.isClosed() {
				t.Fatal("unreliable transfer channel was not closed")
			}
			if ch.messageHandler != nil {
				t.Fatal("unreliable transfer channel installed a message handler")
			}
		})
	}
}

func TestManagerRejectsUnsafeSSHTarget(t *testing.T) {
	tests := []struct {
		name    string
		target  string
		wantErr string
	}{
		{name: "non-loopback", target: "192.168.1.10:22", wantErr: "loopback"},
		{name: "service name", target: "127.0.0.1:ssh", wantErr: "numeric"},
		{name: "zero port", target: "127.0.0.1:0", wantErr: "between 1 and 65535"},
		{name: "port too large", target: "127.0.0.1:65536", wantErr: "between 1 and 65535"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NewManager("node-dev-001", WithSSHTarget(tc.target))
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("NewManager() error = %v, want error containing %q", err, tc.wantErr)
			}
		})
	}
}

func TestManagerCreatesSSHHandlerLazily(t *testing.T) {
	mgr, err := NewManager("node-dev-001")
	if err != nil {
		t.Fatal(err)
	}
	sess, err := mgr.ensureSession("ssh-lazy")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mgr.closeSession("ssh-lazy") })
	if sess.sshHandler != nil {
		t.Fatal("SSH handler was created before an SSH data channel was bound")
	}
}

func TestManagerSSHDataChannelCloseReleasesTCPAndAllowsRebind(t *testing.T) {
	firstClient, firstServer := net.Pipe()
	secondClient, secondServer := net.Pipe()
	t.Cleanup(func() {
		_ = firstServer.Close()
		_ = secondServer.Close()
	})
	connections := make(chan net.Conn, 2)
	connections <- firstClient
	connections <- secondClient
	handler := newNodeSSHHandler("127.0.0.1:22", func(context.Context, string, string) (net.Conn, error) {
		return <-connections, nil
	})
	t.Cleanup(func() { _ = handler.Close() })
	mgr, err := NewManager("node-dev-001")
	if err != nil {
		t.Fatal(err)
	}
	sess := &session{sshHandler: handler}

	firstChannel := newFakeIncomingSSHDataChannel(true, nil, nil)
	if err := mgr.bindSSHDataChannel(sess, firstChannel); err != nil {
		t.Fatal(err)
	}
	firstID := "11111111111111111111111111111111"
	firstChannel.messageHandler(pion.DataChannelMessage{IsString: true, Data: mustEncodeSSHEnvelope(t, protocol.NewEnvelope(protocol.SSHOpenRequestType, firstID, nil))})
	firstChannel.waitEnvelope(t, protocol.SSHOpenAcceptedType)
	firstChannel.triggerClose()
	assertSSHConnectionClosed(t, firstServer, "data channel close")

	secondChannel := newFakeIncomingSSHDataChannel(true, nil, nil)
	if err := mgr.bindSSHDataChannel(sess, secondChannel); err != nil {
		t.Fatal(err)
	}
	secondID := "22222222222222222222222222222222"
	secondChannel.messageHandler(pion.DataChannelMessage{IsString: true, Data: mustEncodeSSHEnvelope(t, protocol.NewEnvelope(protocol.SSHOpenRequestType, secondID, nil))})
	accepted := secondChannel.waitEnvelope(t, protocol.SSHOpenAcceptedType)
	if accepted.RequestID != secondID {
		t.Fatalf("accepted request ID = %q, want %q", accepted.RequestID, secondID)
	}
}

func TestManagerSSHQueueOverflowFailsClosed(t *testing.T) {
	client, server := net.Pipe()
	t.Cleanup(func() { _ = server.Close() })
	handler := newNodeSSHHandler("127.0.0.1:22", func(context.Context, string, string) (net.Conn, error) {
		return client, nil
	})
	t.Cleanup(func() { _ = handler.Close() })
	mgr, err := NewManager("node-dev-001")
	if err != nil {
		t.Fatal(err)
	}
	sess := &session{sshHandler: handler}
	channel := newFakeIncomingSSHDataChannel(true, nil, nil)
	sendStarted, releaseSend := channel.blockTextSends()
	defer close(releaseSend)
	if err := mgr.bindSSHDataChannel(sess, channel); err != nil {
		t.Fatal(err)
	}
	id := "33333333333333333333333333333333"
	channel.messageHandler(pion.DataChannelMessage{IsString: true, Data: mustEncodeSSHEnvelope(t, protocol.NewEnvelope(protocol.SSHOpenRequestType, id, nil))})
	waitForEvent(t, sendStarted, "blocked SSH open response")

	for range defaultSSHInboundQueueSize + 1 {
		channel.messageHandler(pion.DataChannelMessage{IsString: true, Data: []byte("malformed")})
	}
	if !channel.isClosed() {
		t.Fatal("overflowing SSH data channel was not closed")
	}
	assertSSHConnectionClosed(t, server, "queue overflow")
}

func assertSSHConnectionClosed(t *testing.T, conn net.Conn, action string) {
	t.Helper()
	readDone := make(chan error, 1)
	go func() {
		_, err := conn.Read(make([]byte, 1))
		readDone <- err
	}()
	select {
	case err := <-readDone:
		if err == nil {
			t.Fatalf("%s did not close the TCP connection", action)
		}
	case <-time.After(time.Second):
		t.Fatalf("%s did not close the TCP connection within one second", action)
	}
}

func TestManager_BindTransferDataChannelAcceptsReliableOrderedConfiguration(t *testing.T) {
	mgr, err := NewManager("node-dev-001", WithCatalogRoot(t.TempDir()))
	if err != nil {
		t.Fatalf("NewManager() error = %v", err)
	}
	ch := newFakeIncomingTransferDataChannel(true, nil, nil)

	if err := mgr.bindTransferDataChannel(&session{}, ch); err != nil {
		t.Fatalf("bindTransferDataChannel() error = %v", err)
	}
	if ch.isClosed() {
		t.Fatal("reliable ordered transfer channel was closed")
	}
	if ch.messageHandler == nil {
		t.Fatal("reliable ordered transfer channel did not install a message handler")
	}
}

func TestManager_TransferOnMessageReturnsBeforeWorkerSend(t *testing.T) {
	root := t.TempDir()
	mgr, err := NewManager("node-dev-001", WithCatalogRoot(root))
	if err != nil {
		t.Fatalf("NewManager() error = %v", err)
	}
	handler := newNodeTransferHandler(root)
	t.Cleanup(func() {
		if err := handler.Close(); err != nil {
			t.Errorf("Close() error = %v", err)
		}
	})
	sess := &session{transferHandler: handler}
	ch := newFakeIncomingTransferDataChannel(true, nil, nil)
	sendStarted, releaseSend := ch.blockTextSends()

	if err := mgr.bindTransferDataChannel(sess, ch); err != nil {
		t.Fatalf("bindTransferDataChannel() error = %v", err)
	}
	openUpload := mustEncodeEnvelope(t, protocol.NewEnvelope(protocol.FileOpenRequestType, "01010101010101010101010101010101", protocol.FileOpenRequestPayload{
		Operation: protocol.FileOperationUpload,
		Path:      "worker.bin",
		SizeBytes: 0,
	}))

	returned := make(chan struct{})
	go func() {
		ch.messageHandler(pion.DataChannelMessage{IsString: true, Data: openUpload})
		close(returned)
	}()
	select {
	case <-returned:
	case <-time.After(time.Second):
		close(releaseSend)
		t.Fatal("OnMessage blocked on worker SendText")
	}

	waitForEvent(t, sendStarted, "worker SendText")
	close(releaseSend)
	accepted := waitForTextEnvelopeType(t, ch.fakeTransferDataChannel, protocol.FileOpenAcceptedType)
	if accepted.RequestID != "01010101010101010101010101010101" {
		t.Fatalf("accepted request ID = %q", accepted.RequestID)
	}
}

func TestManager_TransferOnMessageCopiesDataForWorker(t *testing.T) {
	root := t.TempDir()
	mgr, err := NewManager("node-dev-001", WithCatalogRoot(root))
	if err != nil {
		t.Fatalf("NewManager() error = %v", err)
	}
	handler := newNodeTransferHandler(root)
	t.Cleanup(func() {
		if err := handler.Close(); err != nil {
			t.Errorf("Close() error = %v", err)
		}
	})
	sess := &session{transferHandler: handler}
	ch := newFakeIncomingTransferDataChannel(true, nil, nil)
	sendStarted, releaseSend := ch.blockTextSends()
	if err := mgr.bindTransferDataChannel(sess, ch); err != nil {
		t.Fatalf("bindTransferDataChannel() error = %v", err)
	}

	transferID := "02020202020202020202020202020202"
	openUpload := mustEncodeEnvelope(t, protocol.NewEnvelope(protocol.FileOpenRequestType, transferID, protocol.FileOpenRequestPayload{
		Operation: protocol.FileOperationUpload,
		Path:      "copy.bin",
		SizeBytes: 0,
	}))
	ch.messageHandler(pion.DataChannelMessage{IsString: true, Data: openUpload})
	waitForEvent(t, sendStarted, "worker SendText")

	peerError := mustEncodeEnvelope(t, protocol.Envelope{
		Type:      protocol.FileErrorType,
		RequestID: transferID,
		Error: &protocol.ErrorBody{
			Code:    "cancelled",
			Message: "stop",
		},
	})
	ch.messageHandler(pion.DataChannelMessage{IsString: true, Data: peerError})
	for i := range peerError {
		peerError[i] = 'x'
	}
	close(releaseSend)
	_ = waitForTextEnvelopeType(t, ch.fakeTransferDataChannel, protocol.FileOpenAcceptedType)

	retryID := "03030303030303030303030303030303"
	retry := mustEncodeEnvelope(t, protocol.NewEnvelope(protocol.FileOpenRequestType, retryID, protocol.FileOpenRequestPayload{
		Operation: protocol.FileOperationUpload,
		Path:      "copy.bin",
		SizeBytes: 0,
	}))
	ch.messageHandler(pion.DataChannelMessage{IsString: true, Data: retry})
	accepted := waitForTextEnvelopeType(t, ch.fakeTransferDataChannel, protocol.FileOpenAcceptedType)
	if accepted.RequestID != retryID {
		t.Fatalf("accepted request ID = %q, want %q", accepted.RequestID, retryID)
	}
	if raw, ok := ch.takeTextMatching(protocol.FileErrorType); ok {
		t.Fatalf("worker processed mutated message data: %s", raw)
	}
}

type fakeIncomingTransferDataChannel struct {
	*fakeTransferDataChannel
	ordered           bool
	maxRetransmits    *uint16
	maxPacketLifeTime *uint16
	messageHandler    func(pion.DataChannelMessage)
	closed            bool
}

type fakeIncomingSSHDataChannel struct {
	*fakeSSHDataChannel
	ordered           bool
	maxRetransmits    *uint16
	maxPacketLifeTime *uint16
	messageHandler    func(pion.DataChannelMessage)
	closeHandler      func()
	errorHandler      func(error)
	closed            bool
	mu                sync.Mutex
}

func newFakeIncomingSSHDataChannel(ordered bool, maxRetransmits, maxPacketLifeTime *uint16) *fakeIncomingSSHDataChannel {
	return &fakeIncomingSSHDataChannel{
		fakeSSHDataChannel: newFakeSSHDataChannel(),
		ordered:            ordered,
		maxRetransmits:     maxRetransmits,
		maxPacketLifeTime:  maxPacketLifeTime,
	}
}

func (f *fakeIncomingSSHDataChannel) Ordered() bool { return f.ordered }

func (f *fakeIncomingSSHDataChannel) MaxRetransmits() *uint16 { return f.maxRetransmits }

func (f *fakeIncomingSSHDataChannel) MaxPacketLifeTime() *uint16 { return f.maxPacketLifeTime }

func (f *fakeIncomingSSHDataChannel) OnMessage(handler func(pion.DataChannelMessage)) {
	f.messageHandler = handler
}

func (f *fakeIncomingSSHDataChannel) OnClose(handler func()) { f.closeHandler = handler }

func (f *fakeIncomingSSHDataChannel) OnError(handler func(error)) { f.errorHandler = handler }

func (f *fakeIncomingSSHDataChannel) Close() error {
	f.mu.Lock()
	f.closed = true
	f.mu.Unlock()
	return nil
}

func (f *fakeIncomingSSHDataChannel) isClosed() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.closed
}

func (f *fakeIncomingSSHDataChannel) triggerClose() {
	if f.closeHandler != nil {
		f.closeHandler()
	}
}

func newFakeIncomingTransferDataChannel(ordered bool, maxRetransmits, maxPacketLifeTime *uint16) *fakeIncomingTransferDataChannel {
	return &fakeIncomingTransferDataChannel{
		fakeTransferDataChannel: newFakeTransferDataChannel(),
		ordered:                 ordered,
		maxRetransmits:          maxRetransmits,
		maxPacketLifeTime:       maxPacketLifeTime,
	}
}

func (f *fakeIncomingTransferDataChannel) Ordered() bool {
	return f.ordered
}

func (f *fakeIncomingTransferDataChannel) MaxRetransmits() *uint16 {
	return f.maxRetransmits
}

func (f *fakeIncomingTransferDataChannel) MaxPacketLifeTime() *uint16 {
	return f.maxPacketLifeTime
}

func (f *fakeIncomingTransferDataChannel) OnMessage(handler func(pion.DataChannelMessage)) {
	f.messageHandler = handler
}

func (f *fakeIncomingTransferDataChannel) Close() error {
	f.closed = true
	return nil
}

func (f *fakeIncomingTransferDataChannel) isClosed() bool {
	return f.closed
}

func newOfferPeer(t *testing.T) (*pion.PeerConnection, pion.SessionDescription) {
	t.Helper()

	pc, err := pion.NewPeerConnection(pion.Configuration{})
	if err != nil {
		t.Fatalf("NewPeerConnection() error = %v", err)
	}

	if _, err := pc.CreateDataChannel("control", nil); err != nil {
		pc.Close()
		t.Fatalf("CreateDataChannel() error = %v", err)
	}

	offer, err := pc.CreateOffer(nil)
	if err != nil {
		pc.Close()
		t.Fatalf("CreateOffer() error = %v", err)
	}
	if err := pc.SetLocalDescription(offer); err != nil {
		pc.Close()
		t.Fatalf("SetLocalDescription() error = %v", err)
	}

	<-pion.GatheringCompletePromise(pc)

	local := pc.LocalDescription()
	if local == nil {
		pc.Close()
		t.Fatal("expected local description")
	}

	return pc, *local
}
