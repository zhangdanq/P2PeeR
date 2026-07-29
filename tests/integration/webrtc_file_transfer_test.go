package integration

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	desktopapp "github.com/zth/p2peer/apps/desktop/app"
	"github.com/zth/p2peer/apps/shared/protocol"
)

func TestRealPionUploadFileToHomeNode(t *testing.T) {
	env := NewWebRTCTestEnv(t)
	if err := env.ConnectPeers(); err != nil {
		t.Fatalf("ConnectPeers() error = %v", err)
	}

	source := filepath.Join(t.TempDir(), "upload-source.mp4")
	content := bytes.Repeat([]byte("upload over real pion\n"), 4096)
	if err := os.WriteFile(source, content, 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	var updates transferUpdates
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	result, err := env.Client().UploadFile(ctx, source, "uploaded-real-pion.mp4", updates.add)
	if err != nil {
		t.Fatalf("UploadFile() error = %v", err)
	}
	updates.waitTerminal(t)
	assertTransferCompleted(t, result, updates.all())
	assertNonEmptyProgressSignals(t, updates.all())

	remotePath := filepath.Join(env.MediaRoot(), "uploaded-real-pion.mp4")
	remoteContent, err := os.ReadFile(remotePath)
	if err != nil {
		t.Fatalf("ReadFile(uploaded) error = %v", err)
	}
	assertSHA256Equal(t, remoteContent, content)

	items, err := env.RequestCatalog("/")
	if err != nil {
		t.Fatalf("RequestCatalog() error = %v", err)
	}
	assertCatalogContains(t, items, "uploaded-real-pion.mp4", int64(len(content)))
}

func TestRealPionDownloadFileFromHomeNode(t *testing.T) {
	env := NewWebRTCTestEnv(t)
	if err := env.ConnectPeers(); err != nil {
		t.Fatalf("ConnectPeers() error = %v", err)
	}

	sourcePath := filepath.Join(env.MediaRoot(), "download-real-pion.mp4")
	sourceContent := bytes.Repeat([]byte("download over real pion\n"), 4096)
	if err := os.WriteFile(sourcePath, sourceContent, 0o644); err != nil {
		t.Fatalf("WriteFile(source) error = %v", err)
	}

	destination := filepath.Join(t.TempDir(), "downloaded.mp4")
	var updates transferUpdates
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	result, err := env.Client().DownloadFile(ctx, "download-real-pion.mp4", destination, updates.add)
	if err != nil {
		t.Fatalf("DownloadFile() error = %v", err)
	}
	updates.waitTerminal(t)
	assertTransferCompleted(t, result, updates.all())
	assertNonEmptyProgressSignals(t, updates.all())

	downloadedContent, err := os.ReadFile(destination)
	if err != nil {
		t.Fatalf("ReadFile(destination) error = %v", err)
	}
	assertSHA256Equal(t, downloadedContent, sourceContent)

	stillSourceContent, err := os.ReadFile(sourcePath)
	if err != nil {
		t.Fatalf("ReadFile(source) error = %v", err)
	}
	assertSHA256Equal(t, stillSourceContent, sourceContent)
}

func TestRealPionZeroByteFileTransfers(t *testing.T) {
	env := NewWebRTCTestEnv(t)
	if err := env.ConnectPeers(); err != nil {
		t.Fatalf("ConnectPeers() error = %v", err)
	}

	emptyUpload := filepath.Join(t.TempDir(), "empty-upload.mp4")
	if err := os.WriteFile(emptyUpload, nil, 0o644); err != nil {
		t.Fatalf("WriteFile(empty upload) error = %v", err)
	}

	var uploadUpdates transferUpdates
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	uploadResult, err := env.Client().UploadFile(ctx, emptyUpload, "empty-uploaded.mp4", uploadUpdates.add)
	cancel()
	if err != nil {
		t.Fatalf("UploadFile(empty) error = %v", err)
	}
	uploadUpdates.waitTerminal(t)
	assertTransferCompleted(t, uploadResult, uploadUpdates.all())
	assertZeroByteTransfer(t, uploadResult, uploadUpdates.all())

	remoteEmpty := filepath.Join(env.MediaRoot(), "empty-download.mp4")
	if err := os.WriteFile(remoteEmpty, nil, 0o644); err != nil {
		t.Fatalf("WriteFile(empty download) error = %v", err)
	}

	destination := filepath.Join(t.TempDir(), "empty-downloaded.mp4")
	var downloadUpdates transferUpdates
	ctx, cancel = context.WithTimeout(context.Background(), 20*time.Second)
	downloadResult, err := env.Client().DownloadFile(ctx, "empty-download.mp4", destination, downloadUpdates.add)
	cancel()
	if err != nil {
		t.Fatalf("DownloadFile(empty) error = %v", err)
	}
	downloadUpdates.waitTerminal(t)
	assertTransferCompleted(t, downloadResult, downloadUpdates.all())
	assertZeroByteTransfer(t, downloadResult, downloadUpdates.all())

	info, err := os.Stat(destination)
	if err != nil {
		t.Fatalf("Stat(empty destination) error = %v", err)
	}
	if info.Size() != 0 {
		t.Fatalf("empty destination size = %d, want 0", info.Size())
	}
}

func TestRealPionRejectsConcurrentTransfer(t *testing.T) {
	env := NewWebRTCTestEnv(t)
	if err := env.ConnectPeers(); err != nil {
		t.Fatalf("ConnectPeers() error = %v", err)
	}

	source := filepath.Join(t.TempDir(), "busy-source.mp4")
	content := bytes.Repeat([]byte("busy transfer\n"), 512*1024)
	if err := os.WriteFile(source, content, 0o644); err != nil {
		t.Fatalf("WriteFile(busy source) error = %v", err)
	}

	busyErr := make(chan error, 1)
	var busyOnce sync.Once
	var updates transferUpdates
	progress := func(update desktopapp.TransferUpdate) {
		updates.add(update)
		if update.State != "opening" {
			return
		}
		busyOnce.Do(func() {
			destination := filepath.Join(t.TempDir(), "busy-download.mp4")
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_, err := env.Client().DownloadFile(ctx, "movie.mp4", destination, nil)
			busyErr <- err
		})
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	result, err := env.Client().UploadFile(ctx, source, "busy-uploaded.mp4", progress)
	cancel()
	if err != nil {
		t.Fatalf("UploadFile(busy primary) error = %v", err)
	}
	updates.waitTerminal(t)
	assertTransferCompleted(t, result, updates.all())

	select {
	case err := <-busyErr:
		if err == nil || !strings.Contains(err.Error(), "transfer busy") {
			t.Fatalf("concurrent transfer error = %v, want transfer busy", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for concurrent transfer rejection")
	}
}

type transferUpdates struct {
	mu           sync.Mutex
	updates      []desktopapp.TransferUpdate
	terminalOnce sync.Once
	terminalDone chan struct{}
}

func (u *transferUpdates) add(update desktopapp.TransferUpdate) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.terminalDone == nil {
		u.terminalDone = make(chan struct{})
	}
	u.updates = append(u.updates, update)
	if update.State == "completed" || update.State == "failed" || update.State == "cancelled" {
		u.terminalOnce.Do(func() {
			close(u.terminalDone)
		})
	}
}

func (u *transferUpdates) all() []desktopapp.TransferUpdate {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]desktopapp.TransferUpdate(nil), u.updates...)
}

func (u *transferUpdates) waitTerminal(t *testing.T) {
	t.Helper()

	u.mu.Lock()
	done := u.terminalDone
	if done == nil {
		done = make(chan struct{})
		u.terminalDone = done
	}
	u.mu.Unlock()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for terminal transfer update; updates=%#v", u.all())
	}
}

func assertTransferCompleted(t *testing.T, result *desktopapp.TransferUpdate, updates []desktopapp.TransferUpdate) {
	t.Helper()
	if result == nil {
		t.Fatal("transfer result is nil")
	}
	if result.State != "completed" {
		t.Fatalf("transfer state = %s, want completed (result=%#v updates=%#v)", result.State, result, updates)
	}
	if result.Progress != 100 {
		t.Fatalf("transfer progress = %f, want 100", result.Progress)
	}
	if result.BytesTotal != result.BytesDone {
		t.Fatalf("transfer bytes = %d/%d, want complete", result.BytesDone, result.BytesTotal)
	}
	if len(updates) == 0 {
		t.Fatal("expected progress updates")
	}
	if updates[len(updates)-1].State != "completed" {
		t.Fatalf("last update state = %s, want completed", updates[len(updates)-1].State)
	}
	for _, update := range updates {
		if update.ID != result.ID {
			t.Fatalf("update transfer id = %s, want %s", update.ID, result.ID)
		}
	}
}

func assertNonEmptyProgressSignals(t *testing.T, updates []desktopapp.TransferUpdate) {
	t.Helper()
	var sawIntermediateProgress bool
	var sawLiveSpeed bool
	var previous float64
	for _, update := range updates {
		if update.Progress < previous {
			t.Fatalf("progress regressed from %f to %f in updates %#v", previous, update.Progress, updates)
		}
		previous = update.Progress
		if update.State != "completed" && update.BytesDone > 0 && update.Progress > 0 && update.Progress < 100 {
			sawIntermediateProgress = true
		}
		if update.SpeedBPS > 0 {
			sawLiveSpeed = true
		}
	}
	if !sawIntermediateProgress {
		t.Fatalf("expected at least one non-terminal progress update: %#v", updates)
	}
	if !sawLiveSpeed {
		t.Fatalf("expected at least one live speed update: %#v", updates)
	}
}

func assertZeroByteTransfer(t *testing.T, result *desktopapp.TransferUpdate, updates []desktopapp.TransferUpdate) {
	t.Helper()
	if result.BytesTotal != 0 || result.BytesDone != 0 {
		t.Fatalf("zero-byte result bytes = %d/%d, want 0/0", result.BytesDone, result.BytesTotal)
	}
	for _, update := range updates {
		if update.BytesTotal != 0 || update.BytesDone != 0 {
			t.Fatalf("zero-byte update bytes = %d/%d, want 0/0", update.BytesDone, update.BytesTotal)
		}
	}
}

func assertSHA256Equal(t *testing.T, got, want []byte) {
	t.Helper()
	gotSum := sha256.Sum256(got)
	wantSum := sha256.Sum256(want)
	if gotSum != wantSum {
		t.Fatalf("sha256 = %s, want %s", hex.EncodeToString(gotSum[:]), hex.EncodeToString(wantSum[:]))
	}
}

func assertCatalogContains(t *testing.T, items []protocol.CatalogItem, name string, size int64) {
	t.Helper()
	for _, item := range items {
		if item.Name == name {
			if item.Path != name {
				t.Fatalf("catalog path = %s, want %s", item.Path, name)
			}
			if item.SizeBytes != size {
				t.Fatalf("catalog size = %d, want %d", item.SizeBytes, size)
			}
			return
		}
	}
	t.Fatalf("catalog did not contain %s: %#v", name, items)
}
