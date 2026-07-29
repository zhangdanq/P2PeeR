package transfer

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestStoreOpenDownloadReturnsOpenedRegularFileAndInfo(t *testing.T) {
	root := t.TempDir()
	content := []byte("demo-video")
	if err := os.WriteFile(filepath.Join(root, "movie.mp4"), content, 0o644); err != nil {
		t.Fatal(err)
	}
	store := openTestStore(t, root)

	file, info, err := store.OpenDownload("movie.mp4")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	got, err := io.ReadAll(file)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(content) {
		t.Fatalf("content = %q, want %q", got, content)
	}
	if !info.Mode().IsRegular() {
		t.Fatalf("mode = %v, want regular file", info.Mode())
	}
	if info.Size() != int64(len(content)) {
		t.Fatalf("size = %d, want %d", info.Size(), len(content))
	}
}

func TestStoreRejectsUnsafePaths(t *testing.T) {
	store := openTestStore(t, t.TempDir())

	for _, path := range []string{
		"",
		".",
		"..",
		"../secret",
		"dir/file",
		"/etc/passwd",
		`C:secret`,
		`C:\secret`,
		`dir\file`,
		"a\x00b",
	} {
		t.Run(path, func(t *testing.T) {
			if _, _, err := store.OpenDownload(path); err == nil {
				t.Fatalf("OpenDownload(%q) expected error", path)
			}
			if _, err := store.BeginUpload(path, "transfer"); err == nil {
				t.Fatalf("BeginUpload(%q) expected error", path)
			}
		})
	}
}

func TestStoreRejectsDirectoriesAndSymlinks(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "movie.mp4"), []byte("movie"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "folder"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("movie.mp4", filepath.Join(root, "movie-link.mp4")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	store := openTestStore(t, root)

	for _, path := range []string{"folder", "movie-link.mp4"} {
		t.Run(path, func(t *testing.T) {
			if _, _, err := store.OpenDownload(path); err == nil {
				t.Fatalf("OpenDownload(%q) expected error", path)
			}
			if _, err := store.BeginUpload(path, "transfer-"+path); err == nil {
				t.Fatalf("BeginUpload(%q) expected error", path)
			}
		})
	}
}

func TestUploadCommitPublishesCompleteFile(t *testing.T) {
	root := t.TempDir()
	store := openTestStore(t, root)
	upload, err := store.BeginUpload("new.mp4", "00112233445566778899aabbccddeeff")
	if err != nil {
		t.Fatal(err)
	}

	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || !strings.HasPrefix(entries[0].Name(), ".") {
		t.Fatalf("temporary entries = %#v, want one hidden file", entries)
	}
	info, err := entries[0].Info()
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("temporary mode = %o, want 600", info.Mode().Perm())
	}

	for _, chunk := range [][]byte{[]byte("pay"), []byte("load")} {
		if _, err := upload.Write(chunk); err != nil {
			t.Fatal(err)
		}
	}
	sum := sha256.Sum256([]byte("payload"))
	if err := upload.Commit(7, hex.EncodeToString(sum[:])); err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(filepath.Join(root, "new.mp4"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "payload" {
		t.Fatalf("content = %q, want payload", got)
	}
	entries, err = os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "new.mp4" {
		t.Fatalf("entries after commit = %#v", entries)
	}
}

func TestUploadCommitSyncsDirectoryAfterPublish(t *testing.T) {
	store := openTestStore(t, t.TempDir())
	syncCalls := 0
	store.syncDirectory = func() error {
		syncCalls++
		return nil
	}
	upload, err := store.BeginUpload("new.mp4", "sync-publish")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := upload.Write([]byte("payload")); err != nil {
		t.Fatal(err)
	}
	if err := upload.Commit(7, sha256Hex("payload")); err != nil {
		t.Fatal(err)
	}
	if syncCalls != 1 {
		t.Fatalf("directory sync calls = %d, want 1", syncCalls)
	}
}

func TestUploadRefusesOverwrite(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "existing.mp4"), []byte("original"), 0o644); err != nil {
		t.Fatal(err)
	}
	store := openTestStore(t, root)

	if _, err := store.BeginUpload("existing.mp4", "first"); err == nil {
		t.Fatal("expected existing target rejection")
	}

	upload, err := store.BeginUpload("new.mp4", "second")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := upload.Write([]byte("replacement")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "new.mp4"), []byte("raced"), 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("replacement"))
	if err := upload.Commit(int64(len("replacement")), hex.EncodeToString(sum[:])); err == nil {
		t.Fatal("expected commit-time overwrite rejection")
	}
	got, err := os.ReadFile(filepath.Join(root, "new.mp4"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "raced" {
		t.Fatalf("target content = %q, want raced", got)
	}
	assertNoPartFiles(t, root)
}

func TestUploadCommitDoesNotOverwriteTargetCreatedAtPublish(t *testing.T) {
	root := t.TempDir()
	store := openTestStore(t, root)
	upload, err := store.BeginUpload("new.mp4", "publish-race")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := upload.Write([]byte("replacement")); err != nil {
		t.Fatal(err)
	}

	store.beforePublish = func() error {
		return os.WriteFile(filepath.Join(root, "new.mp4"), []byte("raced"), 0o644)
	}
	err = upload.Commit(int64(len("replacement")), sha256Hex("replacement"))
	if err == nil {
		t.Fatal("Commit() expected no-clobber error")
	}

	got, err := os.ReadFile(filepath.Join(root, "new.mp4"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "raced" {
		t.Fatalf("target content = %q, want raced", got)
	}
	assertNoPartFiles(t, root)
}

func TestUploadCommitRejectsSizeAndHashMismatch(t *testing.T) {
	tests := []struct {
		name string
		size int64
		hash string
	}{
		{name: "size", size: 8, hash: sha256Hex("payload")},
		{name: "hash", size: 7, hash: sha256Hex("different")},
		{name: "uppercase hash", size: 7, hash: strings.ToUpper(sha256Hex("payload"))},
		{name: "short hash", size: 7, hash: "abcd"},
		{name: "non-hex hash", size: 7, hash: strings.Repeat("z", 64)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			store := openTestStore(t, root)
			upload, err := store.BeginUpload("new.mp4", "transfer-"+tt.name)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := upload.Write([]byte("payload")); err != nil {
				t.Fatal(err)
			}
			if err := upload.Commit(tt.size, tt.hash); err == nil {
				t.Fatal("Commit() expected error")
			}
			if _, err := os.Stat(filepath.Join(root, "new.mp4")); !os.IsNotExist(err) {
				t.Fatalf("target stat error = %v, want not exist", err)
			}
			assertNoPartFiles(t, root)
		})
	}
}

func TestUploadAbortRemovesPartFile(t *testing.T) {
	root := t.TempDir()
	store := openTestStore(t, root)
	syncCalls := 0
	store.syncDirectory = func() error {
		syncCalls++
		return nil
	}
	upload, err := store.BeginUpload("new.mp4", "00112233445566778899aabbccddeeff")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := upload.Write([]byte("partial")); err != nil {
		t.Fatal(err)
	}
	if err := upload.Abort(); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("temporary entries remain: %#v", entries)
	}
	if syncCalls != 1 {
		t.Fatalf("directory sync calls = %d, want 1", syncCalls)
	}
}

func TestStoreCloseAbortsActiveUploads(t *testing.T) {
	root := t.TempDir()
	store := openTestStore(t, root)
	first, err := store.BeginUpload("first.mp4", "close-first")
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.BeginUpload("second.mp4", "close-second")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := first.Write([]byte("first")); err != nil {
		t.Fatal(err)
	}
	if _, err := second.Write([]byte("second")); err != nil {
		t.Fatal(err)
	}

	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("entries after Close = %#v, want none", entries)
	}
	if err := first.Commit(5, sha256Hex("first")); !errors.Is(err, errStoreClosed) {
		t.Fatalf("first Commit() error = %v, want store closed", err)
	}
	if err := second.Commit(6, sha256Hex("second")); !errors.Is(err, errStoreClosed) {
		t.Fatalf("second Commit() error = %v, want store closed", err)
	}
	if _, err := store.BeginUpload("third.mp4", "after-close"); !errors.Is(err, errStoreClosed) {
		t.Fatalf("BeginUpload() error = %v, want store closed", err)
	}
}

func TestStoreCloseAndUploadAbortAreIdempotent(t *testing.T) {
	store := openTestStore(t, t.TempDir())
	upload, err := store.BeginUpload("new.mp4", "idempotent")
	if err != nil {
		t.Fatal(err)
	}
	if err := upload.Abort(); err != nil {
		t.Fatal(err)
	}
	if err := upload.Abort(); err != nil {
		t.Fatalf("second Abort() error = %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("second Close() error = %v", err)
	}
}

func TestUploadWriteOverlapsStoreClose(t *testing.T) {
	root := t.TempDir()
	store := openTestStore(t, root)
	upload, err := store.BeginUpload("new.mp4", "write-close-overlap")
	if err != nil {
		t.Fatal(err)
	}

	writeLocked := make(chan struct{})
	releaseWrite := make(chan struct{})
	upload.afterWriteLock = func() {
		close(writeLocked)
		<-releaseWrite
	}
	closeAtAbort := make(chan struct{})
	store.beforeAbortUpload = func() {
		close(closeAtAbort)
	}

	type writeResult struct {
		n   int
		err error
	}
	writeDone := make(chan writeResult, 1)
	go func() {
		n, err := upload.Write([]byte("complete-payload"))
		writeDone <- writeResult{n: n, err: err}
	}()
	waitSignal(t, "Write lock", writeLocked)

	closeDone := make(chan error, 1)
	go func() {
		closeDone <- store.Close()
	}()
	waitSignal(t, "Close abort", closeAtAbort)
	close(releaseWrite)

	write := waitResult(t, "Write", writeDone)
	if write.err != nil {
		if write.err.Error() != "upload is closed" {
			t.Fatalf("Write() error = %v, want closed error", write.err)
		}
	} else if write.n != len("complete-payload") {
		t.Fatalf("Write() bytes = %d, want %d", write.n, len("complete-payload"))
	}
	if err := waitResult(t, "Close", closeDone); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "new.mp4")); !os.IsNotExist(err) {
		t.Fatalf("target stat error = %v, want not exist", err)
	}
	assertNoPartFiles(t, root)
}

func TestUploadCommitOverlapsStoreClose(t *testing.T) {
	root := t.TempDir()
	store := openTestStore(t, root)
	payload := []byte("complete-payload")
	upload, err := store.BeginUpload("new.mp4", "commit-close-overlap")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := upload.Write(payload); err != nil {
		t.Fatal(err)
	}

	commitAtPublish := make(chan struct{})
	releaseCommit := make(chan struct{})
	store.beforePublish = func() error {
		close(commitAtPublish)
		<-releaseCommit
		return nil
	}
	closeEntered := make(chan struct{})
	var closeHookOnce sync.Once
	store.beforeCloseLock = func() {
		closeHookOnce.Do(func() { close(closeEntered) })
	}

	commitDone := make(chan error, 1)
	go func() {
		commitDone <- upload.Commit(int64(len(payload)), sha256Hex(string(payload)))
	}()
	waitSignal(t, "Commit publish", commitAtPublish)

	closeDone := make(chan error, 1)
	go func() {
		closeDone <- store.Close()
	}()
	waitSignal(t, "Close entry", closeEntered)
	close(releaseCommit)

	commitErr := waitResult(t, "Commit", commitDone)
	if commitErr != nil && !errors.Is(commitErr, errStoreClosed) {
		t.Fatalf("Commit() error = %v, want success or store closed", commitErr)
	}
	if err := waitResult(t, "Close", closeDone); err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	target := filepath.Join(root, "new.mp4")
	content, err := os.ReadFile(target)
	switch {
	case commitErr == nil && err != nil:
		t.Fatalf("read committed target: %v", err)
	case commitErr == nil && string(content) != string(payload):
		t.Fatalf("target content = %q, want %q", content, payload)
	case errors.Is(commitErr, errStoreClosed) && !os.IsNotExist(err):
		t.Fatalf("closed commit target error = %v, want not exist", err)
	}
	assertNoPartFiles(t, root)
}

func openTestStore(t *testing.T, root string) *Store {
	t.Helper()
	store, err := OpenStore(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Errorf("Close() error = %v", err)
		}
	})
	return store
}

func waitSignal(t *testing.T, name string, signal <-chan struct{}) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(2 * time.Second):
		t.Fatalf("%s timed out", name)
	}
}

func waitResult[T any](t *testing.T, name string, result <-chan T) T {
	t.Helper()
	select {
	case value := <-result:
		return value
	case <-time.After(2 * time.Second):
		t.Fatalf("%s timed out", name)
		var zero T
		return zero
	}
}

func sha256Hex(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func assertNoPartFiles(t *testing.T, root string) {
	t.Helper()
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".") {
			t.Fatalf("temporary entry remains: %s", entry.Name())
		}
	}
}
