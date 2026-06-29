# P2PeeR Bidirectional File Transfer Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Build and deploy verified desktop-to-home-node uploads and home-node-to-desktop downloads over the existing WebRTC session, with acknowledged progress and live speed reporting.

**Architecture:** Add a reliable ordered `transfer` DataChannel beside `control` and `catalog`. JSON text envelopes carry transfer control messages; binary frames carry 32 KiB file chunks. The home node confines all paths to its media root, both receivers use temporary files plus SHA-256 verification, and the Wails backend emits progress events while React only renders status.

**Tech Stack:** Go 1.24, Pion WebRTC v4, Wails v2.10.1, React 18, TypeScript, Vitest-free TypeScript build validation, SSH/systemd/tmux deployment.

---

## File Structure

- Create `apps/shared/protocol/file_transfer.go`: transfer constants, payloads, transfer IDs, binary frame encoding.
- Create `apps/shared/protocol/file_transfer_test.go`: protocol and malformed-frame tests.
- Modify `apps/homenode/internal/catalog/catalog.go`: expose root-relative logical paths.
- Modify `apps/homenode/internal/catalog/catalog_test.go`: assert logical paths.
- Create `apps/homenode/internal/transfer/store.go`: root-confined download handles and atomic upload transactions.
- Create `apps/homenode/internal/transfer/store_test.go`: traversal, symlink, overwrite, checksum and cleanup tests.
- Create `apps/homenode/internal/webrtc/transfer.go`: node-side transfer state machine and channel routing.
- Create `apps/homenode/internal/webrtc/transfer_test.go`: node-side protocol tests with a fake channel.
- Modify `apps/homenode/internal/webrtc/manager.go`: configure media root and bind `transfer`.
- Modify `apps/homenode/internal/webrtc/manager_test.go`: assert transfer channel lifecycle remains session-scoped.
- Create `apps/desktop/app/transfer.go`: desktop-side sender, receiver, ACK accounting and speed window.
- Create `apps/desktop/app/transfer_test.go`: desktop transfer and progress tests.
- Modify `apps/desktop/app/webrtc_client.go`: create/bind the third DataChannel and expose transfer methods.
- Modify `apps/desktop/app/webrtc_client_test.go`: assert the new channel and transfer readiness.
- Modify `apps/desktop/app/app.go`: Wails dialogs, transfer events, refresh and cancellation APIs.
- Modify `apps/desktop/app/app_test.go`: dialog cancellation, event emission and API delegation tests.
- Modify `apps/desktop/frontend/src/lib/api.ts`: transfer types, Wails methods and event subscription.
- Create `apps/desktop/frontend/src/components/TransferPane.tsx`: minimal transfer controls and progress display.
- Modify `apps/desktop/frontend/src/components/MediaList.tsx`: add download actions.
- Modify `apps/desktop/frontend/src/App.tsx`: subscribe to progress, invoke upload/download and refresh catalog.
- Modify `apps/desktop/frontend/src/styles.css`: transfer panel and progress styles.
- Modify `apps/homenode/testsupport/webrtc_manager.go`: expose transfer-enabled manager configuration.
- Modify `tests/integration/webrtc_catalog_test.go`: preserve reusable signaling harness.
- Create `tests/integration/webrtc_file_transfer_test.go`: real Pion upload/download and post-transfer catalog checks.
- Modify `docs/development/quickstart.md`: document desktop transfer test flow.

## Task 1: Shared Transfer Protocol

**Files:**

- Create: `apps/shared/protocol/file_transfer.go`
- Create: `apps/shared/protocol/file_transfer_test.go`

- [ ] **Step 1: Write failing protocol tests**

Add tests that define the public contract:

```go
package protocol

import (
	"bytes"
	"strings"
	"testing"
)

func TestFileChunkRoundTrip(t *testing.T) {
	id := "00112233445566778899aabbccddeeff"
	payload := bytes.Repeat([]byte{0x5a}, FileChunkSize)
	raw, err := EncodeFileChunk(id, 65536, payload)
	if err != nil {
		t.Fatalf("EncodeFileChunk() error = %v", err)
	}

	frame, err := DecodeFileChunk(raw)
	if err != nil {
		t.Fatalf("DecodeFileChunk() error = %v", err)
	}
	if frame.TransferID != id || frame.Offset != 65536 || !bytes.Equal(frame.Data, payload) {
		t.Fatalf("decoded frame = %#v", frame)
	}
}

func TestFileChunkRejectsMalformedFrames(t *testing.T) {
	valid, err := EncodeFileChunk("00112233445566778899aabbccddeeff", 0, []byte("ok"))
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string][]byte{
		"short":       valid[:FileChunkHeaderSize-1],
		"bad magic":   append([]byte("FAIL"), valid[4:]...),
		"bad version": append(append([]byte(nil), valid[:4]...), append([]byte{9}, valid[5:]...)...),
		"too large":   append(valid[:FileChunkHeaderSize], bytes.Repeat([]byte{1}, FileChunkSize+1)...),
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := DecodeFileChunk(raw); err == nil {
				t.Fatal("expected malformed frame error")
			}
		})
	}
}

func TestParseTransferIDRejectsNonCanonicalValues(t *testing.T) {
	for _, value := range []string{"", "abcd", strings.Repeat("G", 32), strings.Repeat("a", 33)} {
		if _, err := ParseTransferID(value); err == nil {
			t.Fatalf("ParseTransferID(%q) expected error", value)
		}
	}
}
```

- [ ] **Step 2: Verify the tests fail for the missing protocol**

Run:

```bash
go test ./apps/shared/protocol -run 'TestFileChunk|TestParseTransferID' -count=1
```

Expected: compilation fails because `FileChunkSize`, `EncodeFileChunk`, `DecodeFileChunk`, and `ParseTransferID` do not exist.

- [ ] **Step 3: Implement transfer payloads and binary frames**

Define the exact protocol surface:

```go
const (
	FileOpenRequestType  = "file.open.request"
	FileOpenAcceptedType = "file.open.accepted"
	FileAckType          = "file.ack"
	FileFinishType       = "file.finish"
	FileCompleteType     = "file.complete"
	FileCancelType       = "file.cancel"
	FileErrorType        = "file.error"

	FileOperationUpload   = "upload"
	FileOperationDownload = "download"
	FileChunkSize         = 32 * 1024
	FileChunkHeaderSize   = 4 + 1 + 16 + 8
	FileBufferHighWater   = 1024 * 1024
	FileBufferLowWater    = 256 * 1024
)

type FileOpenRequestPayload struct {
	Operation string `json:"operation"`
	Path string `json:"path"`
	SizeBytes int64 `json:"size_bytes"`
}

type FileOpenAcceptedPayload struct {
	Path string `json:"path"`
	SizeBytes int64 `json:"size_bytes"`
	ChunkSize int `json:"chunk_size"`
}

type FileAckPayload struct {
	ReceivedBytes int64 `json:"received_bytes"`
}

type FileFinishPayload struct {
	SizeBytes int64 `json:"size_bytes"`
	SHA256 string `json:"sha256"`
}

type FileCompletePayload = FileFinishPayload

type FileCancelPayload struct {
	Reason string `json:"reason"`
}

type FileChunk struct {
	TransferID string
	Offset uint64
	Data []byte
}
```

Implement `NewTransferID`, `ParseTransferID`, `EncodeFileChunk`, and `DecodeFileChunk` with `crypto/rand`, `encoding/hex`, `encoding/binary`, the `P2PF` magic, version `1`, canonical lowercase IDs, header validation and a defensive copy of payload bytes.

- [ ] **Step 4: Run protocol tests**

Run:

```bash
go test ./apps/shared/protocol -count=1
```

Expected: PASS.

- [ ] **Step 5: Commit the protocol**

```bash
git add apps/shared/protocol/file_transfer.go apps/shared/protocol/file_transfer_test.go
git commit -m "feat: define file transfer protocol"
```

## Task 2: Logical Catalog Paths and Root-Confined Storage

**Files:**

- Modify: `apps/homenode/internal/catalog/catalog.go`
- Modify: `apps/homenode/internal/catalog/catalog_test.go`
- Create: `apps/homenode/internal/transfer/store.go`
- Create: `apps/homenode/internal/transfer/store_test.go`

- [ ] **Step 1: Write failing catalog and path-security tests**

Add a catalog assertion:

```go
func TestScanReturnsLogicalRelativePath(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "movie.mp4"), []byte("movie"), 0o644); err != nil {
		t.Fatal(err)
	}
	items, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	if got := items[0].Path; got != "movie.mp4" {
		t.Fatalf("Path = %q, want logical relative path", got)
	}
}
```

Create storage tests:

```go
func TestStoreRejectsUnsafePaths(t *testing.T) {
	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })

	for _, path := range []string{"", ".", "..", "../secret", "/etc/passwd", `C:\secret`, `dir\file`, "a\x00b"} {
		if _, err := store.OpenDownload(path); err == nil {
			t.Fatalf("OpenDownload(%q) expected error", path)
		}
	}
}

func TestUploadCommitVerifiesHashAndRefusesOverwrite(t *testing.T) {
	root := t.TempDir()
	store, err := OpenStore(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })

	upload, err := store.BeginUpload("new.mp4", "00112233445566778899aabbccddeeff")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := upload.Write([]byte("payload")); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("payload"))
	if err := upload.Commit(7, hex.EncodeToString(sum[:])); err != nil {
		t.Fatal(err)
	}
	if _, err := store.BeginUpload("new.mp4", "ffeeddccbbaa99887766554433221100"); err == nil {
		t.Fatal("expected overwrite rejection")
	}
}

func TestUploadAbortRemovesPartFile(t *testing.T) {
	root := t.TempDir()
	store, _ := OpenStore(root)
	t.Cleanup(func() { store.Close() })
	upload, err := store.BeginUpload("new.mp4", "00112233445566778899aabbccddeeff")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = upload.Write([]byte("partial"))
	if err := upload.Abort(); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(root)
	if len(entries) != 0 {
		t.Fatalf("temporary entries remain: %#v", entries)
	}
}
```

- [ ] **Step 2: Verify storage tests fail**

Run:

```bash
go test ./apps/homenode/internal/catalog ./apps/homenode/internal/transfer -count=1
```

Expected: catalog path assertion fails with an absolute path and transfer package does not exist.

- [ ] **Step 3: Implement logical paths and secure storage**

In `catalog.Scan`, set:

```go
Path: filepath.ToSlash(entry.Name()),
```

Implement:

```go
type Store struct {
	base string
	root *os.Root
}

type Upload struct {
	store *Store
	target string
	part string
	file *os.File
	hash hash.Hash
	written int64
	closed bool
}

func OpenStore(base string) (*Store, error)
func (s *Store) Close() error
func (s *Store) OpenDownload(path string) (*os.File, os.FileInfo, error)
func (s *Store) BeginUpload(path, transferID string) (*Upload, error)
func (u *Upload) Write(data []byte) (int, error)
func (u *Upload) Commit(size int64, sha256Hex string) error
func (u *Upload) Abort() error
```

`validateLogicalPath` must require `path == filepath.Base(path)`, reject empty/dot/absolute/backslash/NUL/volume names, and only allow a single root-level filename. Use `os.OpenRoot` and `Root.OpenFile` for reads and part creation. Use `O_CREATE|O_EXCL|O_WRONLY`, mode `0600`, `File.Sync`, and `os.Rename` between two validated direct children of the fixed `base`. `Commit` compares byte count and a canonical 64-character lowercase SHA-256 before rename.

- [ ] **Step 4: Run catalog and storage tests**

Run:

```bash
go test ./apps/homenode/internal/catalog ./apps/homenode/internal/transfer -count=1
```

Expected: PASS, including traversal, overwrite and cleanup cases.

- [ ] **Step 5: Commit storage**

```bash
git add apps/homenode/internal/catalog apps/homenode/internal/transfer
git commit -m "feat: secure home node file storage"
```

## Task 3: Home Node Transfer DataChannel

**Files:**

- Create: `apps/homenode/internal/webrtc/transfer.go`
- Create: `apps/homenode/internal/webrtc/transfer_test.go`
- Modify: `apps/homenode/internal/webrtc/manager.go`
- Modify: `apps/homenode/internal/webrtc/manager_test.go`

- [ ] **Step 1: Write failing node transfer state tests**

Define a test channel implementing:

```go
type transferDataChannel interface {
	Send([]byte) error
	SendText(string) error
	BufferedAmount() uint64
	SetBufferedAmountLowThreshold(uint64)
	OnBufferedAmountLow(func())
}
```

Add tests that feed `file.open.request`, binary chunks and `file.finish` directly to a node transfer handler:

```go
func TestNodeTransferReceivesUploadAndCompletes(t *testing.T) {
	root := t.TempDir()
	channel := &fakeTransferChannel{}
	handler, err := newNodeTransferHandler(root, channel)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = handler.close() })
	id := "00112233445566778899aabbccddeeff"
	data := bytes.Repeat([]byte("u"), protocol.FileChunkSize+17)

	handler.handleText(mustEnvelope(t, protocol.FileOpenRequestType, id, protocol.FileOpenRequestPayload{
		Operation: protocol.FileOperationUpload,
		Path: "upload.mp4",
		SizeBytes: int64(len(data)),
	}))
	handler.handleBinary(mustChunk(t, id, 0, data[:protocol.FileChunkSize]))
	handler.handleBinary(mustChunk(t, id, protocol.FileChunkSize, data[protocol.FileChunkSize:]))
	sum := sha256.Sum256(data)
	handler.handleText(mustEnvelope(t, protocol.FileFinishType, id, protocol.FileFinishPayload{
		SizeBytes: int64(len(data)),
		SHA256: hex.EncodeToString(sum[:]),
	}))

	got, err := os.ReadFile(filepath.Join(root, "upload.mp4"))
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("uploaded data mismatch: err=%v", err)
	}
	if channel.lastEnvelopeType(t) != protocol.FileCompleteType {
		t.Fatalf("last message = %s", channel.lastEnvelopeType(t))
	}
}
```

Add separate tests for `offset_mismatch`, `transfer_busy`, checksum failure cleanup, download ACK handling and cancellation without PeerConnection shutdown.

- [ ] **Step 2: Verify node tests fail**

Run:

```bash
go test ./apps/homenode/internal/webrtc -run 'TestNodeTransfer' -count=1
```

Expected: compilation fails because the node transfer handler is missing.

- [ ] **Step 3: Implement node transfer handler**

Create a session-owned handler:

```go
type nodeTransferHandler struct {
	mu sync.Mutex
	store *transfer.Store
	dc transferDataChannel
	active *nodeTransfer
}

type nodeTransfer struct {
	id string
	operation string
	path string
	size int64
	offset int64
	upload *transfer.Upload
	download *os.File
	hash hash.Hash
	cancel context.CancelFunc
}

func newNodeTransferHandler(root string, dc transferDataChannel) (*nodeTransferHandler, error)
func (h *nodeTransferHandler) handleText(raw []byte) error
func (h *nodeTransferHandler) handleBinary(raw []byte) error
func (h *nodeTransferHandler) close() error
```

For upload, accept the request, receive ordered offsets, write chunks, ACK at 256 KiB boundaries and complete after hash verification. For download, safely open the file, send `file.open.accepted`, run one sending goroutine, wait at the configured high water mark, compute SHA-256, send `file.finish`, and remain active until `file.complete` or an error/cancel.

Implement one `sendEnvelope` helper using `protocol.Encode` plus `SendText`. `sendTransferError` must clear only the active transfer and keep the DataChannel/session alive.

- [ ] **Step 4: Bind the channel in Manager**

Update constants and manager configuration:

```go
const transferDataChannelLabel = "transfer"

type Manager struct {
	nodeID string
	mediaRoot string
	// existing fields remain
}
```

`WithCatalogRoot` sets both `mediaRoot` and the catalog lister. In `OnDataChannel`, bind `transfer`:

```go
case transferDataChannelLabel:
	handler, err := newNodeTransferHandler(m.mediaRoot, dc)
	if err != nil {
		_ = m.closeSession(sessionID)
		return
	}
	sess.transfer = handler
	dc.OnMessage(func(msg pion.DataChannelMessage) {
		if msg.IsString {
			_ = handler.handleText(msg.Data)
			return
		}
		_ = handler.handleBinary(msg.Data)
	})
```

`closeSession` must call `handler.close()` before closing the PeerConnection.

- [ ] **Step 5: Run home node tests**

Run:

```bash
go test ./apps/homenode/... -count=1
```

Expected: PASS.

- [ ] **Step 6: Commit node transfer support**

```bash
git add apps/homenode/internal/webrtc
git commit -m "feat: handle file transfers on home node"
```

## Task 4: Desktop WebRTC Transfer Engine

**Files:**

- Create: `apps/desktop/app/transfer.go`
- Create: `apps/desktop/app/transfer_test.go`
- Modify: `apps/desktop/app/webrtc_client.go`
- Modify: `apps/desktop/app/webrtc_client_test.go`

- [ ] **Step 1: Write failing desktop transfer tests**

Define the result and callback expected by the Wails layer:

```go
type TransferUpdate struct {
	ID string `json:"id"`
	Direction string `json:"direction"`
	Name string `json:"name"`
	State string `json:"state"`
	BytesTotal int64 `json:"bytes_total"`
	BytesDone int64 `json:"bytes_done"`
	Progress float64 `json:"progress"`
	SpeedBPS float64 `json:"speed_bps"`
	Error string `json:"error,omitempty"`
}

type TransferProgress func(TransferUpdate)
```

Add tests:

```go
func TestProgressTrackerAdvancesOnlyFromAcknowledgedBytes(t *testing.T) {
	now := time.Unix(100, 0)
	tracker := newProgressTracker(1024, func() time.Time { return now })
	first := tracker.update(256)
	now = now.Add(time.Second)
	second := tracker.update(768)
	if first.Progress != 25 || second.Progress != 75 {
		t.Fatalf("progress = %v then %v", first.Progress, second.Progress)
	}
	if second.SpeedBPS <= 0 {
		t.Fatalf("speed = %f", second.SpeedBPS)
	}
}

func TestDesktopDownloadWritesPartThenRenamesAfterComplete(t *testing.T) {
	destination := filepath.Join(t.TempDir(), "download.mp4")
	dc := newFakeTransferChannel()
	client := newTransferClient(dc)
	data := bytes.Repeat([]byte("d"), protocol.FileChunkSize+11)
	id := "00112233445566778899aabbccddeeff"
	client.newID = func() (string, error) { return id, nil }
	var updates []TransferUpdate
	done := make(chan error, 1)
	go func() {
		_, err := client.download(context.Background(), "movie.mp4", destination, func(update TransferUpdate) {
			updates = append(updates, update)
		})
		done <- err
	}()

	dc.waitForEnvelope(t, protocol.FileOpenRequestType)
	if err := client.handleText(mustEnvelope(t, protocol.FileOpenAcceptedType, id, protocol.FileOpenAcceptedPayload{
		Path: "movie.mp4", SizeBytes: int64(len(data)), ChunkSize: protocol.FileChunkSize,
	})); err != nil {
		t.Fatal(err)
	}
	if err := client.handleBinary(mustChunk(t, id, 0, data[:protocol.FileChunkSize])); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(destination); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("destination exists before verification: %v", err)
	}
	if err := client.handleBinary(mustChunk(t, id, protocol.FileChunkSize, data[protocol.FileChunkSize:])); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	if err := client.handleText(mustEnvelope(t, protocol.FileFinishType, id, protocol.FileFinishPayload{
		SizeBytes: int64(len(data)), SHA256: hex.EncodeToString(sum[:]),
	})); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(destination)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("download mismatch: err=%v", err)
	}
	assertMonotonicCompletedProgress(t, updates)
}

func TestDesktopUploadUsesRemoteACKForProgress(t *testing.T) {
	source := filepath.Join(t.TempDir(), "upload.mp4")
	data := bytes.Repeat([]byte("u"), protocol.FileChunkSize*2)
	if err := os.WriteFile(source, data, 0o644); err != nil {
		t.Fatal(err)
	}
	dc := newFakeTransferChannel()
	client := newTransferClient(dc)
	id := "00112233445566778899aabbccddeeff"
	client.newID = func() (string, error) { return id, nil }
	var updates []TransferUpdate
	done := make(chan error, 1)
	go func() {
		_, err := client.upload(context.Background(), source, "upload.mp4", func(update TransferUpdate) {
			updates = append(updates, update)
		})
		done <- err
	}()

	dc.waitForEnvelope(t, protocol.FileOpenRequestType)
	if err := client.handleText(mustEnvelope(t, protocol.FileOpenAcceptedType, id, protocol.FileOpenAcceptedPayload{
		Path: "upload.mp4", SizeBytes: int64(len(data)), ChunkSize: protocol.FileChunkSize,
	})); err != nil {
		t.Fatal(err)
	}
	dc.waitForEnvelope(t, protocol.FileFinishType)
	if err := client.handleText(mustEnvelope(t, protocol.FileAckType, id, protocol.FileAckPayload{
		ReceivedBytes: int64(len(data)),
	})); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	if err := client.handleText(mustEnvelope(t, protocol.FileCompleteType, id, protocol.FileCompletePayload{
		SizeBytes: int64(len(data)), SHA256: hex.EncodeToString(sum[:]),
	})); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if last := updates[len(updates)-1]; last.BytesDone != int64(len(data)) || last.State != "completed" {
		t.Fatalf("last update = %#v", last)
	}
}
```

The test file must define a thread-safe `fakeTransferChannel` with `Send`, `SendText`, `BufferedAmount`, `SetBufferedAmountLowThreshold`, `OnBufferedAmountLow`, and `waitForEnvelope`. `waitForEnvelope` decodes sent text messages and waits on a notification channel with a two-second test timeout. File reads and writes use the real temporary filesystem.

- [ ] **Step 2: Verify desktop tests fail**

Run:

```bash
go test ./apps/desktop/app -run 'TestProgressTracker|TestDesktopDownload|TestDesktopUpload' -count=1
```

Expected: compilation fails because desktop transfer types and methods are missing.

- [ ] **Step 3: Implement desktop transfer engine**

Implement:

```go
type transferClient struct {
	mu sync.Mutex
	dc transferDataChannel
	active *desktopTransfer
	openDone chan struct{}
	newID func() (string, error)
}

func (c *transferClient) upload(ctx context.Context, localPath, remoteName string, progress TransferProgress) (*TransferUpdate, error)
func (c *transferClient) download(ctx context.Context, remotePath, destination string, progress TransferProgress) (*TransferUpdate, error)
func (c *transferClient) cancel(id, reason string) error
func (c *transferClient) handleText(raw []byte) error
func (c *transferClient) handleBinary(raw []byte) error
```

Use one active transfer, 32 KiB chunks, high/low-water backpressure, ordered offsets, SHA-256, destination `.p2peer-00112233445566778899aabbccddeeff.part`-style files and final `os.Rename`. The upload progress tracker advances from node ACK messages. The download tracker advances only after successful local writes and sends a corresponding ACK after each chunk; this is stricter than the specification's 256 KiB/250 ms maximum ACK interval.

Use a three-second sample queue:

```go
type progressSample struct {
	at time.Time
	bytes int64
}

type progressTracker struct {
	total int64
	now func() time.Time
	samples []progressSample
	last int64
}
```

Drop samples older than three seconds and compute `speed_bps = deltaBytes / deltaSeconds`. Clamp bytes to `[last,total]` and progress to `[0,100]`.

- [ ] **Step 4: Create and bind the desktop transfer DataChannel**

Extend `webrtcSession` with `transferDC`, `transferOpenDone` and `transfer *transferClient`. During `StartSession`, call:

```go
transferDC, err := pc.CreateDataChannel(transferDataChannelLabel, nil)
if err != nil {
	c.failSession(session)
	return nil, fmt.Errorf("create transfer data channel: %w", err)
}
session.transferDC = transferDC
session.transfer = newTransferClient(transferDC)
c.bindTransferDataChannel(session, transferDC)
```

Expose on `WebRTCClient`:

```go
func (c *WebRTCClient) UploadFile(ctx context.Context, localPath, remoteName string, progress TransferProgress) (*TransferUpdate, error)
func (c *WebRTCClient) DownloadFile(ctx context.Context, remotePath, destination string, progress TransferProgress) (*TransferUpdate, error)
func (c *WebRTCClient) CancelTransfer(transferID string) error
```

Both methods wait for control hello and transfer channel open. Session failure closes/cancels the active transfer.

- [ ] **Step 5: Run desktop Go tests**

Run:

```bash
go test ./apps/desktop/app -count=1
```

Expected: PASS.

- [ ] **Step 6: Commit desktop transfer engine**

```bash
git add apps/desktop/app/transfer.go apps/desktop/app/transfer_test.go apps/desktop/app/webrtc_client.go apps/desktop/app/webrtc_client_test.go
git commit -m "feat: add desktop webrtc file transfer engine"
```

## Task 5: Wails File Dialog and Transfer APIs

**Files:**

- Modify: `apps/desktop/app/app.go`
- Modify: `apps/desktop/app/app_test.go`

- [ ] **Step 1: Write failing App API tests**

Extend the fake WebRTC session with upload/download/cancel methods and inject desktop runtime functions. Add:

```go
func TestAppUploadFileUsesDialogAndEmitsProgress(t *testing.T) {
	local := filepath.Join(t.TempDir(), "upload.mp4")
	if err := os.WriteFile(local, []byte("payload"), 0o644); err != nil {
		t.Fatal(err)
	}
	session := &fakeWebRTCSession{
		uploadResult: &TransferUpdate{
			ID: "00112233445566778899aabbccddeeff",
			Direction: "upload",
			Name: "upload.mp4",
			State: "completed",
			BytesTotal: 7,
			BytesDone: 7,
			Progress: 100,
		},
	}
	var events []TransferUpdate
	a := New(&fakeControlPlane{})
	a.Startup(context.Background())
	a.webrtc = session
	a.openFileDialog = func(context.Context, runtime.OpenDialogOptions) (string, error) {
		return local, nil
	}
	a.emitEvent = func(_ context.Context, _ string, data ...interface{}) {
		events = append(events, data[0].(TransferUpdate))
	}
	result, err := a.UploadFile()
	if err != nil {
		t.Fatal(err)
	}
	if result.State != "completed" || len(events) == 0 {
		t.Fatalf("result=%#v events=%#v", result, events)
	}
}

func TestAppDownloadFileTreatsEmptyDialogPathAsCancellation(t *testing.T) {
	a := New(&fakeControlPlane{})
	a.Startup(context.Background())
	a.webrtc = &fakeWebRTCSession{}
	a.saveFileDialog = func(context.Context, runtime.SaveDialogOptions) (string, error) {
		return "", nil
	}
	if _, err := a.DownloadFile("movie.mp4", "movie.mp4"); !errors.Is(err, ErrDialogCancelled) {
		t.Fatalf("error = %v", err)
	}
}
```

Extend `fakeWebRTCSession` with `uploadResult`, `downloadResult`, `cancelID`, and concrete implementations of all new interface methods. Add separate table tests for missing WebRTC session, remote name derived with `filepath.Base`, cancel delegation and `RefreshCatalog("/")`.

- [ ] **Step 2: Verify App tests fail**

Run:

```bash
go test ./apps/desktop/app -run 'TestAppUploadFile|TestAppDownloadFile|TestAppCancelTransfer|TestAppRefreshCatalog' -count=1
```

Expected: compilation fails because the Wails methods and injected runtime hooks are missing.

- [ ] **Step 3: Implement Wails APIs and runtime adapters**

Expand the session interface:

```go
type WebRTCSessionStarter interface {
	StartSession(context.Context, string, string) (*ConnectResult, error)
	RequestCatalog(context.Context, string) ([]protocol.CatalogItem, error)
	UploadFile(context.Context, string, string, TransferProgress) (*TransferUpdate, error)
	DownloadFile(context.Context, string, string, TransferProgress) (*TransferUpdate, error)
	CancelTransfer(string) error
	State() string
}
```

Add runtime adapters to `App` with defaults:

```go
openFileDialog runtimeOpenFileDialog
saveFileDialog runtimeSaveFileDialog
emitEvent runtimeEventEmitter
```

Implement:

```go
func (a *App) UploadFile() (*TransferUpdate, error)
func (a *App) DownloadFile(remotePath, suggestedName string) (*TransferUpdate, error)
func (a *App) CancelTransfer(transferID string) error
func (a *App) RefreshCatalog() ([]protocol.CatalogItem, error)
```

Use `runtime.OpenFileDialog`, `runtime.SaveFileDialog`, and `runtime.EventsEmit(a.context(), "transfer:update", update)`. Treat empty dialog paths as `ErrDialogCancelled`. Set a 30-minute context timeout for each transfer and a 10-second timeout for catalog refresh.

- [ ] **Step 4: Run App tests**

Run:

```bash
go test ./apps/desktop/app -count=1
```

Expected: PASS.

- [ ] **Step 5: Commit Wails APIs**

```bash
git add apps/desktop/app/app.go apps/desktop/app/app_test.go
git commit -m "feat: expose file transfers to wails"
```

## Task 6: Desktop Transfer UI

**Files:**

- Modify: `apps/desktop/frontend/src/lib/api.ts`
- Create: `apps/desktop/frontend/src/components/TransferPane.tsx`
- Modify: `apps/desktop/frontend/src/components/MediaList.tsx`
- Modify: `apps/desktop/frontend/src/App.tsx`
- Modify: `apps/desktop/frontend/src/styles.css`

- [ ] **Step 1: Define frontend transfer types and runtime contract**

Add:

```ts
export type TransferUpdate = {
  id: string;
  direction: "upload" | "download";
  name: string;
  state: "opening" | "transferring" | "verifying" | "committing" | "completed" | "failed" | "cancelled";
  bytes_total: number;
  bytes_done: number;
  progress: number;
  speed_bps: number;
  error?: string;
};
```

Extend `WailsApp` with `UploadFile`, `DownloadFile`, `CancelTransfer`, and `RefreshCatalog`. Extend the global window declaration with:

```ts
runtime?: {
  EventsOn: (name: string, callback: (...data: unknown[]) => void) => void;
  EventsOff: (name: string) => void;
};
```

Export typed wrapper functions and:

```ts
export function onTransferUpdate(callback: (update: TransferUpdate) => void): () => void {
  window.runtime?.EventsOn("transfer:update", (value) => callback(value as TransferUpdate));
  return () => window.runtime?.EventsOff("transfer:update");
}
```

- [ ] **Step 2: Build the transfer panel**

Create `TransferPane` with props:

```ts
type TransferPaneProps = {
  connected: boolean;
  transfer: TransferUpdate | null;
  onUpload: () => void;
  onCancel: (id: string) => void;
};
```

Render an upload button, direction/state labels, a native `<progress max={100}>`, `bytes_done / bytes_total`, formatted MiB/s, the error string, and a cancel button only for non-terminal states. Formatting functions must use B/s below 1 MiB/s and MiB/s at or above it.

- [ ] **Step 3: Add download actions and wire App state**

Change `MediaListProps` to include:

```ts
onDownload: (item: CatalogItem) => void;
transferActive: boolean;
```

Add a separate “下载” button per item. Disable upload/download while a transfer is non-terminal.

In `App.tsx`, subscribe once:

```ts
useEffect(() => onTransferUpdate(setTransfer), []);
```

Implement handlers that call the Wails methods, ignore dialog-cancel errors without showing a failure, refresh the catalog after a completed upload, and keep existing connect/catalog behavior intact.

- [ ] **Step 4: Add focused styles**

Add `.transfer-pane`, `.transfer-progress`, `.transfer-stats`, `.media-actions`, and disabled button styles. Preserve the current dark visual system and responsive single-column layout.

- [ ] **Step 5: Run TypeScript and production build**

Run:

```bash
npm --prefix apps/desktop/frontend run build
```

Expected: TypeScript and Vite build pass.

- [ ] **Step 6: Commit transfer UI**

```bash
git add apps/desktop/frontend/src
git commit -m "feat: add desktop file transfer controls"
```

## Task 7: Real Pion Bidirectional Integration Tests

**Files:**

- Modify: `apps/homenode/testsupport/webrtc_manager.go`
- Modify: `tests/integration/webrtc_catalog_test.go`
- Create: `tests/integration/webrtc_file_transfer_test.go`

- [ ] **Step 1: Extend the test harness with real paths**

Store `mediaRoot` and a desktop temp directory on `WebRTCTestEnv`. Add:

```go
func (e *WebRTCTestEnv) Upload(localPath, remoteName string, progress desktopapp.TransferProgress) (*desktopapp.TransferUpdate, error)
func (e *WebRTCTestEnv) Download(remotePath, destination string, progress desktopapp.TransferProgress) (*desktopapp.TransferUpdate, error)
```

Each method uses a 30-second context and delegates to the real desktop `WebRTCClient`.

- [ ] **Step 2: Write failing bidirectional integration tests**

```go
func TestBidirectionalFileTransferOverRealPion(t *testing.T) {
	env := NewWebRTCTestEnv(t)
	if err := env.ConnectPeers(); err != nil {
		t.Fatal(err)
	}

	uploadData := bytes.Repeat([]byte("upload"), 400000)
	localUpload := filepath.Join(t.TempDir(), "upload.mp4")
	if err := os.WriteFile(localUpload, uploadData, 0o644); err != nil {
		t.Fatal(err)
	}
	var uploadUpdates []desktopapp.TransferUpdate
	if _, err := env.Upload(localUpload, "upload.mp4", func(u desktopapp.TransferUpdate) {
		uploadUpdates = append(uploadUpdates, u)
	}); err != nil {
		t.Fatal(err)
	}
	assertFileHashEqual(t, localUpload, filepath.Join(env.mediaRoot, "upload.mp4"))
	assertMonotonicCompletedProgress(t, uploadUpdates)

	downloadDestination := filepath.Join(t.TempDir(), "movie.mp4")
	var downloadUpdates []desktopapp.TransferUpdate
	if _, err := env.Download("movie.mp4", downloadDestination, func(u desktopapp.TransferUpdate) {
		downloadUpdates = append(downloadUpdates, u)
	}); err != nil {
		t.Fatal(err)
	}
	assertFileHashEqual(t, filepath.Join(env.mediaRoot, "movie.mp4"), downloadDestination)
	assertMonotonicCompletedProgress(t, downloadUpdates)

	items, err := env.RequestCatalog("/")
	if err != nil {
		t.Fatal(err)
	}
	assertCatalogContains(t, items, "upload.mp4")
}
```

Add a zero-byte transfer test and a test that rejects a second transfer while one is active.

- [ ] **Step 3: Verify integration tests fail, then complete harness wiring**

Run:

```bash
go test ./tests/integration -run 'TestBidirectionalFileTransfer|TestZeroByteTransfer|TestConcurrentTransfer' -count=1 -v
```

Expected before harness wiring: compilation or transfer readiness failure. Implement the harness fields/wrappers and home manager test support, then rerun until PASS.

- [ ] **Step 4: Run the integration suite repeatedly**

Run:

```bash
go test ./tests/integration -count=10 -v
```

Expected: all iterations PASS without hangs, leaked `.part` files or failed catalog requests.

- [ ] **Step 5: Commit integration coverage**

```bash
git add apps/homenode/testsupport tests/integration
git commit -m "test: cover bidirectional webrtc file transfer"
```

## Task 8: Full Verification, Documentation, Deployment and Real-Link Acceptance

**Files:**

- Modify: `docs/development/quickstart.md`

- [ ] **Step 1: Document the operator flow**

Add exact desktop steps:

```text
1. Start/connect the desktop app to the online home node.
2. Upload uses the native file picker and writes to the configured media root.
3. Download uses the media item Download button and native save dialog.
4. A transfer is accepted only when no other transfer is active.
5. Completion requires 100% acknowledged progress and SHA-256 verification.
6. Cross-NAT testing needs separately configured STUN/TURN; public signaling alone is not a relay.
```

- [ ] **Step 2: Run the local verification matrix**

Run:

```bash
GOCACHE=/tmp/p2peer-go-cache GOTMPDIR=/tmp go test -race -count=1 ./...
GOCACHE=/tmp/p2peer-go-cache GOTMPDIR=/tmp go vet ./...
npm --prefix apps/desktop/frontend run build
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o /tmp/p2peer-home ./apps/homenode/cmd/p2peer-node
PATH="$HOME/.local/bin:$PATH" wails build -dir apps/desktop -clean
```

Expected: all tests/builds pass. If Wails does not accept `-dir`, run it from `apps/desktop` as `wails build -clean`.

- [ ] **Step 3: Commit documentation**

```bash
git add docs/development/quickstart.md
git commit -m "docs: add file transfer test flow"
```

- [ ] **Step 4: Deploy the Linux home-node binary to WSL**

Run from macOS:

```bash
ssh z@192.168.1.2 'mkdir -p /home/z/services/p2peer/releases/file-transfer/bin'
scp /tmp/p2peer-home z@192.168.1.2:/home/z/services/p2peer/releases/file-transfer/bin/p2peer-home
ssh z@192.168.1.2 'chmod +x /home/z/services/p2peer/releases/file-transfer/bin/p2peer-home'
ssh z@192.168.1.2 'tmux kill-session -t p2peer-home 2>/dev/null || true'
ssh z@192.168.1.2 'tmux new-session -d -s p2peer-home "while true; do /home/z/services/p2peer/releases/file-transfer/bin/p2peer-home -config /home/z/services/p2peer/shared/home-node.yaml >> /home/z/services/p2peer/logs/home-node.log 2>&1; sleep 5; done"'
ssh z@192.168.1.2 'tail -n 30 /home/z/services/p2peer/logs/home-node.log'
```

Expected: node starts against `http://49.232.132.184:18080` and heartbeats successfully.

- [ ] **Step 5: Verify the public signaling control plane remains healthy**

Run:

```bash
curl -fsS http://49.232.132.184:18080/healthz
ssh zth@49.232.132.184 'systemctl --user is-active p2peer-control.service'
```

Expected: HTTP 200 health response and `active`.

- [ ] **Step 6: Perform real upload and download acceptance**

Create local fixtures:

```bash
dd if=/dev/zero of=/tmp/p2peer-zero.mp4 bs=1 count=0
dd if=/dev/urandom of=/tmp/p2peer-small.mp4 bs=1024 count=1
dd if=/dev/urandom of=/tmp/p2peer-10m.mp4 bs=1m count=10
dd if=/dev/urandom of=/tmp/p2peer-256m.mp4 bs=1m count=256
shasum -a 256 /tmp/p2peer-zero.mp4 /tmp/p2peer-small.mp4 /tmp/p2peer-10m.mp4 /tmp/p2peer-256m.mp4
```

Start the desktop client:

```bash
PATH="$HOME/.local/bin:$PATH" P2PEER_CONTROLPLANE_URL=http://49.232.132.184:18080 make desktop
```

Using the real UI, upload all four fixtures and download at least the small, 10 MiB and 256 MiB files to `/tmp/p2peer-downloaded-small.mp4`, `/tmp/p2peer-downloaded-10m.mp4`, and `/tmp/p2peer-downloaded-256m.mp4`. Record the visible final progress and speed, then compare:

```bash
ssh z@192.168.1.2 'sha256sum /mnt/d/Download/p2peer-zero.mp4 /mnt/d/Download/p2peer-small.mp4 /mnt/d/Download/p2peer-10m.mp4 /mnt/d/Download/p2peer-256m.mp4'
shasum -a 256 /tmp/p2peer-downloaded-small.mp4 /tmp/p2peer-downloaded-10m.mp4 /tmp/p2peer-downloaded-256m.mp4
```

Expected: all corresponding hashes match; each UI task reaches `completed`, 100%, and reports non-zero speed for non-empty files.

- [ ] **Step 7: Verify post-transfer session health**

Refresh the media catalog in the same desktop session and download one uploaded file again. Check WSL logs:

```bash
ssh z@192.168.1.2 'tail -n 100 /home/z/services/p2peer/logs/home-node.log'
```

Expected: the uploaded names appear in the catalog, no session-wide failure occurred, and no `.part` file remains in the media root.

- [ ] **Step 8: Record final evidence**

Capture in the completion report:

```text
- go test -race / go vet / frontend build / Wails build results
- deployed home-node binary path and start time
- public health and node heartbeat status
- upload and download file sizes
- source and destination SHA-256 values
- measured 10 MiB and 256 MiB transfer speed shown by the client
- explicit note that cross-NAT reliability still requires STUN/TURN
```
