package protocol

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
)

const testTransferID = "00112233445566778899aabbccddeeff"

func TestFileTransferConstants(t *testing.T) {
	messageTypes := map[string]string{
		"open request":  FileOpenRequestType,
		"open accepted": FileOpenAcceptedType,
		"ack":           FileAckType,
		"finish":        FileFinishType,
		"complete":      FileCompleteType,
		"cancel":        FileCancelType,
		"error":         FileErrorType,
	}
	wantMessageTypes := map[string]string{
		"open request":  "file.open.request",
		"open accepted": "file.open.accepted",
		"ack":           "file.ack",
		"finish":        "file.finish",
		"complete":      "file.complete",
		"cancel":        "file.cancel",
		"error":         "file.error",
	}
	for name, got := range messageTypes {
		if got != wantMessageTypes[name] {
			t.Errorf("%s type = %q, want %q", name, got, wantMessageTypes[name])
		}
	}

	if FileOperationUpload != "upload" {
		t.Errorf("FileOperationUpload = %q, want upload", FileOperationUpload)
	}
	if FileOperationDownload != "download" {
		t.Errorf("FileOperationDownload = %q, want download", FileOperationDownload)
	}
	if FileChunkSize != 512 {
		t.Errorf("FileChunkSize = %d, want 512", FileChunkSize)
	}
	if FileAckInterval != 8*1024 {
		t.Errorf("FileAckInterval = %d, want %d", FileAckInterval, 8*1024)
	}
	if FileChunkHeaderSize != 29 {
		t.Errorf("FileChunkHeaderSize = %d, want 29", FileChunkHeaderSize)
	}
	if FileBufferHighWater != 8*1024 {
		t.Errorf("FileBufferHighWater = %d, want %d", FileBufferHighWater, 8*1024)
	}
	if FileBufferLowWater != 2*1024 {
		t.Errorf("FileBufferLowWater = %d, want %d", FileBufferLowWater, 2*1024)
	}
}

func TestFileTransferPayloadJSON(t *testing.T) {
	payloads := []struct {
		name string
		got  any
		want string
	}{
		{
			name: "open request",
			got: FileOpenRequestPayload{
				Operation: FileOperationUpload,
				Path:      "movies/example.mp4",
				SizeBytes: 123,
			},
			want: `{"operation":"upload","path":"movies/example.mp4","size_bytes":123}`,
		},
		{
			name: "open accepted",
			got: FileOpenAcceptedPayload{
				Path:      "movies/example.mp4",
				SizeBytes: 123,
				ChunkSize: FileChunkSize,
			},
			want: `{"path":"movies/example.mp4","size_bytes":123,"chunk_size":512}`,
		},
		{
			name: "ack",
			got:  FileAckPayload{ReceivedBytes: 123},
			want: `{"received_bytes":123}`,
		},
		{
			name: "finish",
			got:  FileFinishPayload{SizeBytes: 123, SHA256: "abc"},
			want: `{"size_bytes":123,"sha256":"abc"}`,
		},
		{
			name: "complete",
			got:  FileCompletePayload{SizeBytes: 123, SHA256: "abc", StoredPath: "/srv/p2peer/share/example.bin"},
			want: `{"size_bytes":123,"sha256":"abc","stored_path":"/srv/p2peer/share/example.bin"}`,
		},
		{
			name: "cancel",
			got:  FileCancelPayload{Reason: "user request"},
			want: `{"reason":"user request"}`,
		},
	}

	for _, tt := range payloads {
		t.Run(tt.name, func(t *testing.T) {
			raw, err := json.Marshal(tt.got)
			if err != nil {
				t.Fatalf("json.Marshal() error = %v", err)
			}
			if string(raw) != tt.want {
				t.Fatalf("json.Marshal() = %s, want %s", raw, tt.want)
			}
		})
	}
}

func TestNewTransferIDReturnsCanonicalRandomID(t *testing.T) {
	first, err := NewTransferID()
	if err != nil {
		t.Fatalf("NewTransferID() error = %v", err)
	}
	second, err := NewTransferID()
	if err != nil {
		t.Fatalf("NewTransferID() second call error = %v", err)
	}

	if len(first) != 32 {
		t.Fatalf("len(NewTransferID()) = %d, want 32", len(first))
	}
	if first != strings.ToLower(first) {
		t.Fatalf("NewTransferID() = %q, want lowercase hex", first)
	}
	decoded, err := hex.DecodeString(first)
	if err != nil {
		t.Fatalf("NewTransferID() = %q, want hex: %v", first, err)
	}
	if len(decoded) != 16 {
		t.Fatalf("decoded transfer ID length = %d, want 16", len(decoded))
	}
	if first == second {
		t.Fatalf("two NewTransferID() calls returned the same ID %q", first)
	}
}

func TestParseTransferIDAcceptsCanonicalValue(t *testing.T) {
	got, err := ParseTransferID(testTransferID)
	if err != nil {
		t.Fatalf("ParseTransferID() error = %v", err)
	}
	want, err := hex.DecodeString(testTransferID)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got[:], want) {
		t.Fatalf("ParseTransferID() = %x, want %x", got, want)
	}
}

func TestParseTransferIDRejectsNonCanonicalValues(t *testing.T) {
	for _, value := range []string{
		"",
		"abcd",
		strings.Repeat("g", 32),
		strings.Repeat("A", 32),
		strings.Repeat("a", 31),
		strings.Repeat("a", 33),
	} {
		t.Run(value, func(t *testing.T) {
			if _, err := ParseTransferID(value); err == nil {
				t.Fatalf("ParseTransferID(%q) error = nil, want error", value)
			}
		})
	}
}

func TestFileChunkRoundTrip(t *testing.T) {
	payload := bytes.Repeat([]byte{0x5a}, FileChunkSize)
	const offset = uint64(0x0102030405060708)

	raw, err := EncodeFileChunk(testTransferID, offset, payload)
	if err != nil {
		t.Fatalf("EncodeFileChunk() error = %v", err)
	}
	if len(raw) != FileChunkHeaderSize+len(payload) {
		t.Fatalf("len(encoded frame) = %d, want %d", len(raw), FileChunkHeaderSize+len(payload))
	}
	if !bytes.Equal(raw[:4], []byte("P2PF")) {
		t.Fatalf("magic = %q, want P2PF", raw[:4])
	}
	if raw[4] != 1 {
		t.Fatalf("version = %d, want 1", raw[4])
	}
	if !bytes.Equal(raw[21:29], []byte{1, 2, 3, 4, 5, 6, 7, 8}) {
		t.Fatalf("encoded offset = %x, want big-endian 0102030405060708", raw[21:29])
	}

	frame, err := DecodeFileChunk(raw)
	if err != nil {
		t.Fatalf("DecodeFileChunk() error = %v", err)
	}
	if frame.TransferID != testTransferID {
		t.Errorf("TransferID = %q, want %q", frame.TransferID, testTransferID)
	}
	if frame.Offset != offset {
		t.Errorf("Offset = %d, want %d", frame.Offset, offset)
	}
	if !bytes.Equal(frame.Data, payload) {
		t.Fatal("decoded data does not match payload")
	}
}

func TestDecodeFileChunkCopiesData(t *testing.T) {
	raw, err := EncodeFileChunk(testTransferID, 0, []byte("payload"))
	if err != nil {
		t.Fatal(err)
	}
	frame, err := DecodeFileChunk(raw)
	if err != nil {
		t.Fatal(err)
	}

	raw[FileChunkHeaderSize] = 'X'
	if string(frame.Data) != "payload" {
		t.Fatalf("decoded data changed after input mutation: %q", frame.Data)
	}
}

func TestEncodeFileChunkRejectsInvalidInput(t *testing.T) {
	tests := map[string]struct {
		id   string
		data []byte
	}{
		"short transfer ID":     {id: "abcd", data: []byte("ok")},
		"uppercase transfer ID": {id: strings.Repeat("A", 32), data: []byte("ok")},
		"oversized data":        {id: testTransferID, data: make([]byte, FileChunkSize+1)},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := EncodeFileChunk(tt.id, 0, tt.data); err == nil {
				t.Fatal("EncodeFileChunk() error = nil, want error")
			}
		})
	}
}

func TestEncodeFileChunkRejectsZeroLengthData(t *testing.T) {
	if _, err := EncodeFileChunk(testTransferID, 0, nil); err == nil {
		t.Fatal("EncodeFileChunk() error = nil, want zero-length data error")
	}
}

func TestDecodeFileChunkRejectsZeroLengthData(t *testing.T) {
	valid, err := EncodeFileChunk(testTransferID, 0, []byte("ok"))
	if err != nil {
		t.Fatal(err)
	}

	if _, err := DecodeFileChunk(valid[:FileChunkHeaderSize]); err == nil {
		t.Fatal("DecodeFileChunk() error = nil, want zero-length data error")
	}
}

func TestDecodeFileChunkRejectsMalformedFrames(t *testing.T) {
	valid, err := EncodeFileChunk(testTransferID, 0, []byte("ok"))
	if err != nil {
		t.Fatal(err)
	}

	short := append([]byte(nil), valid[:FileChunkHeaderSize-1]...)
	badMagic := append([]byte(nil), valid...)
	copy(badMagic[:4], "FAIL")
	badVersion := append([]byte(nil), valid...)
	badVersion[4] = 2
	tooLarge := append([]byte(nil), valid[:FileChunkHeaderSize]...)
	tooLarge = append(tooLarge, bytes.Repeat([]byte{1}, FileChunkSize+1)...)

	tests := map[string][]byte{
		"short":       short,
		"bad magic":   badMagic,
		"bad version": badVersion,
		"too large":   tooLarge,
	}
	for name, raw := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := DecodeFileChunk(raw); err == nil {
				t.Fatal("DecodeFileChunk() error = nil, want malformed frame error")
			}
		})
	}
}

func TestValidateFileEnvelopeAcceptsKnownTypes(t *testing.T) {
	messageTypes := []string{
		FileOpenRequestType,
		FileOpenAcceptedType,
		FileAckType,
		FileFinishType,
		FileCompleteType,
		FileCancelType,
		FileErrorType,
	}
	for _, messageType := range messageTypes {
		t.Run(messageType, func(t *testing.T) {
			err := ValidateFileEnvelope(Envelope{
				Type:      messageType,
				RequestID: testTransferID,
			})
			if err != nil {
				t.Fatalf("ValidateFileEnvelope() error = %v", err)
			}
		})
	}
}

func TestValidateFileEnvelopeRejectsUnknownType(t *testing.T) {
	err := ValidateFileEnvelope(Envelope{
		Type:      "file.unknown",
		RequestID: testTransferID,
	})
	if err == nil {
		t.Fatal("ValidateFileEnvelope() error = nil, want unknown type error")
	}
}

func TestValidateFileEnvelopeRejectsNonCanonicalTransferID(t *testing.T) {
	err := ValidateFileEnvelope(Envelope{
		Type:      FileAckType,
		RequestID: strings.Repeat("A", 32),
	})
	if err == nil {
		t.Fatal("ValidateFileEnvelope() error = nil, want non-canonical transfer ID error")
	}
}
