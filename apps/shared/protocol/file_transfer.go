package protocol

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
)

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

	FileChunkSize       = 512
	FileAckInterval     = 8 * 1024
	FileChunkHeaderSize = 4 + 1 + 16 + 8
	FileBufferHighWater = 8 * 1024
	FileBufferLowWater  = 2 * 1024

	fileChunkMagic   = uint32(0x50325046) // P2PF
	fileChunkVersion = byte(1)
	transferIDSize   = 16
)

type FileOpenRequestPayload struct {
	Operation string `json:"operation"`
	Path      string `json:"path"`
	SizeBytes int64  `json:"size_bytes"`
}

type FileOpenAcceptedPayload struct {
	Path      string `json:"path"`
	SizeBytes int64  `json:"size_bytes"`
	ChunkSize int    `json:"chunk_size"`
}

type FileAckPayload struct {
	ReceivedBytes int64 `json:"received_bytes"`
}

type FileFinishPayload struct {
	SizeBytes int64  `json:"size_bytes"`
	SHA256    string `json:"sha256"`
}

type FileCompletePayload struct {
	SizeBytes  int64  `json:"size_bytes"`
	SHA256     string `json:"sha256"`
	StoredPath string `json:"stored_path,omitempty"`
}

type FileCancelPayload struct {
	Reason string `json:"reason"`
}

type FileChunk struct {
	TransferID string
	Offset     uint64
	Data       []byte
}

func NewTransferID() (string, error) {
	var id [transferIDSize]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", fmt.Errorf("generate transfer ID: %w", err)
	}

	return hex.EncodeToString(id[:]), nil
}

func ParseTransferID(value string) ([transferIDSize]byte, error) {
	var id [transferIDSize]byte
	if len(value) != hex.EncodedLen(len(id)) {
		return id, errors.New("transfer ID must be 32 lowercase hexadecimal characters")
	}

	decoded, err := hex.DecodeString(value)
	if err != nil {
		return id, fmt.Errorf("decode transfer ID: %w", err)
	}
	copy(id[:], decoded)
	if hex.EncodeToString(id[:]) != value {
		return [transferIDSize]byte{}, errors.New("transfer ID must use canonical lowercase hexadecimal")
	}

	return id, nil
}

func ValidateFileEnvelope(envelope Envelope) error {
	switch envelope.Type {
	case FileOpenRequestType,
		FileOpenAcceptedType,
		FileAckType,
		FileFinishType,
		FileCompleteType,
		FileCancelType,
		FileErrorType:
	default:
		return fmt.Errorf("unknown file message type %q", envelope.Type)
	}

	if _, err := ParseTransferID(envelope.RequestID); err != nil {
		return fmt.Errorf("invalid file transfer request ID: %w", err)
	}

	return nil
}

func EncodeFileChunk(transferID string, offset uint64, data []byte) ([]byte, error) {
	id, err := ParseTransferID(transferID)
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return nil, errors.New("file chunk data must not be empty")
	}
	if len(data) > FileChunkSize {
		return nil, fmt.Errorf("file chunk data exceeds %d bytes", FileChunkSize)
	}

	frame := make([]byte, FileChunkHeaderSize+len(data))
	binary.BigEndian.PutUint32(frame[:4], fileChunkMagic)
	frame[4] = fileChunkVersion
	copy(frame[5:21], id[:])
	binary.BigEndian.PutUint64(frame[21:FileChunkHeaderSize], offset)
	copy(frame[FileChunkHeaderSize:], data)

	return frame, nil
}

func DecodeFileChunk(raw []byte) (FileChunk, error) {
	if len(raw) < FileChunkHeaderSize {
		return FileChunk{}, fmt.Errorf("file chunk frame is shorter than %d-byte header", FileChunkHeaderSize)
	}
	if binary.BigEndian.Uint32(raw[:4]) != fileChunkMagic {
		return FileChunk{}, errors.New("invalid file chunk magic")
	}
	if raw[4] != fileChunkVersion {
		return FileChunk{}, fmt.Errorf("unsupported file chunk version %d", raw[4])
	}

	dataSize := len(raw) - FileChunkHeaderSize
	if dataSize == 0 {
		return FileChunk{}, errors.New("file chunk data must not be empty")
	}
	if dataSize > FileChunkSize {
		return FileChunk{}, fmt.Errorf("file chunk data exceeds %d bytes", FileChunkSize)
	}

	transferID := hex.EncodeToString(raw[5:21])
	data := make([]byte, dataSize)
	copy(data, raw[FileChunkHeaderSize:])

	return FileChunk{
		TransferID: transferID,
		Offset:     binary.BigEndian.Uint64(raw[21:FileChunkHeaderSize]),
		Data:       data,
	}, nil
}
