package transfer

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"golang.org/x/sys/unix"
)

var errStoreClosed = errors.New("transfer store is closed")

type Store struct {
	root              *os.Root
	dir               *os.File
	mu                sync.Mutex
	closed            bool
	uploads           map[*Upload]struct{}
	beforeCloseLock   func()
	beforeAbortUpload func()
	beforePublish     func() error
	syncDirectory     func() error
}

type Upload struct {
	mu             sync.Mutex
	store          *Store
	target         string
	part           string
	partInfo       os.FileInfo
	file           *os.File
	hash           hash.Hash
	written        int64
	closed         bool
	afterWriteLock func()
}

func OpenStore(base string) (*Store, error) {
	absoluteBase, err := filepath.Abs(base)
	if err != nil {
		return nil, fmt.Errorf("resolve media root: %w", err)
	}

	root, err := os.OpenRoot(absoluteBase)
	if err != nil {
		return nil, fmt.Errorf("open media root: %w", err)
	}
	dir, err := os.Open(absoluteBase)
	if err != nil {
		_ = root.Close()
		return nil, fmt.Errorf("open media root directory: %w", err)
	}
	rootInfo, err := root.Stat(".")
	if err != nil {
		_ = dir.Close()
		_ = root.Close()
		return nil, fmt.Errorf("stat media root: %w", err)
	}
	dirInfo, err := dir.Stat()
	if err != nil || !os.SameFile(rootInfo, dirInfo) {
		_ = dir.Close()
		_ = root.Close()
		return nil, errors.New("media root changed while opening")
	}
	return &Store{
		root:          root,
		dir:           dir,
		uploads:       make(map[*Upload]struct{}),
		syncDirectory: dir.Sync,
	}, nil
}

func (s *Store) Close() error {
	if s == nil {
		return nil
	}
	if s.beforeCloseLock != nil {
		s.beforeCloseLock()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true

	var abortErrs []error
	for upload := range s.uploads {
		if s.beforeAbortUpload != nil {
			s.beforeAbortUpload()
		}
		upload.mu.Lock()
		if err := upload.abortLocked(); err != nil {
			abortErrs = append(abortErrs, err)
		}
		upload.mu.Unlock()
	}

	rootErr := s.root.Close()
	dirErr := s.dir.Close()
	s.root = nil
	s.dir = nil
	s.syncDirectory = nil
	return errors.Join(errors.Join(abortErrs...), rootErr, dirErr)
}

func (s *Store) OpenDownload(path string) (*os.File, os.FileInfo, error) {
	if err := validateLogicalPath(path); err != nil {
		return nil, nil, err
	}
	if s == nil {
		return nil, nil, errStoreClosed
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, nil, errStoreClosed
	}
	root := s.root

	pathInfo, err := root.Lstat(path)
	if err != nil {
		return nil, nil, fmt.Errorf("inspect download %q: %w", path, err)
	}
	if !pathInfo.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("download %q is not a regular file", path)
	}

	file, err := root.OpenFile(path, os.O_RDONLY, 0)
	if err != nil {
		return nil, nil, fmt.Errorf("open download %q: %w", path, err)
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, nil, fmt.Errorf("stat opened download %q: %w", path, err)
	}
	if !info.Mode().IsRegular() || !os.SameFile(pathInfo, info) {
		_ = file.Close()
		return nil, nil, fmt.Errorf("download %q changed while opening", path)
	}
	currentInfo, err := root.Lstat(path)
	if err != nil || !currentInfo.Mode().IsRegular() || !os.SameFile(currentInfo, info) {
		_ = file.Close()
		return nil, nil, fmt.Errorf("download %q changed while opening", path)
	}
	return file, info, nil
}

func (s *Store) BeginUpload(path, transferID string) (*Upload, error) {
	if err := validateLogicalPath(path); err != nil {
		return nil, err
	}
	if transferID == "" {
		return nil, errors.New("transfer ID must not be empty")
	}
	if s == nil {
		return nil, errStoreClosed
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, errStoreClosed
	}
	root := s.root
	if err := requireMissing(root, path); err != nil {
		return nil, fmt.Errorf("prepare upload %q: %w", path, err)
	}

	part := partName(path, transferID)
	file, err := root.OpenFile(part, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, fmt.Errorf("create upload part: %w", err)
	}
	partInfo, err := file.Stat()
	if err != nil {
		_ = file.Close()
		_ = s.removePartLocked(part)
		return nil, fmt.Errorf("stat upload part: %w", err)
	}
	upload := &Upload{
		store:    s,
		target:   path,
		part:     part,
		partInfo: partInfo,
		file:     file,
		hash:     sha256.New(),
	}
	s.uploads[upload] = struct{}{}
	return upload, nil
}

func (u *Upload) Write(data []byte) (int, error) {
	if u == nil {
		return 0, errors.New("upload is closed")
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.afterWriteLock != nil {
		u.afterWriteLock()
	}
	if u.closed || u.file == nil {
		return 0, errors.New("upload is closed")
	}
	n, err := u.file.Write(data)
	if n > 0 {
		_, _ = u.hash.Write(data[:n])
		u.written += int64(n)
	}
	return n, err
}

func (u *Upload) Commit(size int64, sha256Hex string) error {
	if u == nil || u.store == nil {
		return errors.New("upload is closed")
	}
	u.store.mu.Lock()
	defer u.store.mu.Unlock()
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.store.closed {
		return errStoreClosed
	}
	if u.closed || u.file == nil {
		return errors.New("upload is closed")
	}
	if size < 0 || size != u.written {
		return u.failLocked(fmt.Errorf("upload size = %d, want %d", u.written, size))
	}
	if !isCanonicalSHA256(sha256Hex) {
		return u.failLocked(errors.New("SHA-256 must be 64 lowercase hexadecimal characters"))
	}
	if actual := hex.EncodeToString(u.hash.Sum(nil)); actual != sha256Hex {
		return u.failLocked(fmt.Errorf("upload SHA-256 = %s, want %s", actual, sha256Hex))
	}
	if err := u.file.Sync(); err != nil {
		return u.failLocked(fmt.Errorf("sync upload part: %w", err))
	}
	if err := u.file.Close(); err != nil {
		u.file = nil
		return u.failLocked(fmt.Errorf("close upload part: %w", err))
	}
	u.file = nil

	partInfo, err := u.store.root.Lstat(u.part)
	if err != nil {
		return u.failLocked(fmt.Errorf("inspect upload part: %w", err))
	}
	if !partInfo.Mode().IsRegular() || !os.SameFile(partInfo, u.partInfo) {
		return u.failLocked(errors.New("upload part changed before commit"))
	}

	if err := validateLogicalPath(u.target); err != nil {
		return u.failLocked(err)
	}
	if err := validateLogicalPath(u.part); err != nil {
		return u.failLocked(err)
	}

	if u.store.beforePublish != nil {
		if err := u.store.beforePublish(); err != nil {
			return u.failLocked(fmt.Errorf("before publish upload %q: %w", u.target, err))
		}
	}
	dirFD := int(u.store.dir.Fd())
	if err := unix.Linkat(dirFD, u.part, dirFD, u.target, 0); err != nil {
		return u.failLocked(fmt.Errorf("publish upload %q: %w", u.target, err))
	}
	if err := unix.Unlinkat(dirFD, u.part, 0); err != nil {
		return u.failLocked(fmt.Errorf("remove published upload part: %w", err))
	}
	if err := u.store.syncDirectoryNow(); err != nil {
		u.finishLocked()
		return fmt.Errorf("sync media root after publishing %q: %w", u.target, err)
	}
	u.finishLocked()
	return nil
}

func (u *Upload) Abort() error {
	if u == nil {
		return nil
	}
	if u.store == nil {
		u.mu.Lock()
		defer u.mu.Unlock()
		u.closed = true
		return nil
	}
	u.store.mu.Lock()
	defer u.store.mu.Unlock()
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.closed {
		return nil
	}
	return u.abortLocked()
}

func (u *Upload) abortLocked() error {
	u.closed = true
	var closeErr error
	if u.file != nil {
		closeErr = u.file.Close()
		u.file = nil
	}
	removeErr := u.store.removePartLocked(u.part)
	delete(u.store.uploads, u)
	return errors.Join(closeErr, removeErr)
}

func (u *Upload) failLocked(commitErr error) error {
	abortErr := u.abortLocked()
	if abortErr == nil {
		return commitErr
	}
	return errors.Join(commitErr, fmt.Errorf("abort upload: %w", abortErr))
}

func (u *Upload) finishLocked() {
	u.closed = true
	delete(u.store.uploads, u)
}

func (s *Store) syncDirectoryNow() error {
	if s.syncDirectory == nil {
		return errors.New("media root directory is closed")
	}
	return s.syncDirectory()
}

func (s *Store) removePartLocked(part string) error {
	if s.dir == nil {
		return errStoreClosed
	}
	err := unix.Unlinkat(int(s.dir.Fd()), part, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return s.syncDirectoryNow()
}

func requireMissing(root *os.Root, name string) error {
	_, err := root.Lstat(name)
	switch {
	case err == nil:
		return fs.ErrExist
	case errors.Is(err, fs.ErrNotExist):
		return nil
	default:
		return err
	}
}

func validateLogicalPath(path string) error {
	if path == "" || path == "." || path == ".." {
		return fmt.Errorf("invalid logical path %q", path)
	}
	if strings.ContainsRune(path, 0) || strings.Contains(path, `\`) {
		return fmt.Errorf("invalid logical path %q", path)
	}
	if filepath.IsAbs(path) || filepath.VolumeName(path) != "" || hasDrivePrefix(path) {
		return fmt.Errorf("invalid logical path %q", path)
	}
	if filepath.Base(path) != path {
		return fmt.Errorf("logical path must be one file name: %q", path)
	}
	return nil
}

func hasDrivePrefix(path string) bool {
	if len(path) < 2 || path[1] != ':' {
		return false
	}
	first := path[0]
	return first >= 'A' && first <= 'Z' || first >= 'a' && first <= 'z'
}

func partName(path, transferID string) string {
	sum := sha256.Sum256([]byte(path + "\x00" + transferID))
	return ".p2peer-" + hex.EncodeToString(sum[:]) + ".part"
}

func isCanonicalSHA256(value string) bool {
	if len(value) != sha256.Size*2 || value != strings.ToLower(value) {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}
