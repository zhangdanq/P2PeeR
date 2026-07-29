package protocol

import (
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
)

const (
	SSHOpenRequestType  = "ssh.open.request"
	SSHOpenAcceptedType = "ssh.open.accepted"
	SSHCloseType        = "ssh.close"
	SSHErrorType        = "ssh.error"

	SSHDataMaxSize     = 512
	SSHDataHeaderSize  = 4 + 1 + transferIDSize
	SSHBufferHighWater = 512 * 1024
	SSHBufferLowWater  = 128 * 1024

	sshDataMagic   = uint32(0x50325053) // P2PS
	sshDataVersion = byte(1)
)

type SSHOpenRequestPayload struct {
	ClientVersion string `json:"client_version,omitempty"`
}

type SSHOpenAcceptedPayload struct {
	Service string `json:"service"`
}

type SSHClosePayload struct {
	Reason string `json:"reason,omitempty"`
}

type SSHDataFrame struct {
	TunnelID string
	Data     []byte
}

func NewSSHTunnelID() (string, error) {
	return NewTransferID()
}

func ValidateSSHEnvelope(envelope Envelope) error {
	switch envelope.Type {
	case SSHOpenRequestType,
		SSHOpenAcceptedType,
		SSHCloseType,
		SSHErrorType:
	default:
		return fmt.Errorf("unknown SSH message type %q", envelope.Type)
	}

	if _, err := ParseTransferID(envelope.RequestID); err != nil {
		return fmt.Errorf("invalid SSH tunnel request ID: %w", err)
	}
	return nil
}

func EncodeSSHData(tunnelID string, data []byte) ([]byte, error) {
	id, err := ParseTransferID(tunnelID)
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return nil, errors.New("SSH data must not be empty")
	}
	if len(data) > SSHDataMaxSize {
		return nil, fmt.Errorf("SSH data exceeds %d bytes", SSHDataMaxSize)
	}

	frame := make([]byte, SSHDataHeaderSize+len(data))
	binary.BigEndian.PutUint32(frame[:4], sshDataMagic)
	frame[4] = sshDataVersion
	copy(frame[5:SSHDataHeaderSize], id[:])
	copy(frame[SSHDataHeaderSize:], data)
	return frame, nil
}

func DecodeSSHData(raw []byte) (SSHDataFrame, error) {
	if len(raw) < SSHDataHeaderSize {
		return SSHDataFrame{}, fmt.Errorf("SSH data frame is shorter than %d-byte header", SSHDataHeaderSize)
	}
	if binary.BigEndian.Uint32(raw[:4]) != sshDataMagic {
		return SSHDataFrame{}, errors.New("invalid SSH data magic")
	}
	if raw[4] != sshDataVersion {
		return SSHDataFrame{}, fmt.Errorf("unsupported SSH data version %d", raw[4])
	}

	dataSize := len(raw) - SSHDataHeaderSize
	if dataSize == 0 {
		return SSHDataFrame{}, errors.New("SSH data must not be empty")
	}
	if dataSize > SSHDataMaxSize {
		return SSHDataFrame{}, fmt.Errorf("SSH data exceeds %d bytes", SSHDataMaxSize)
	}

	data := make([]byte, dataSize)
	copy(data, raw[SSHDataHeaderSize:])
	return SSHDataFrame{
		TunnelID: hex.EncodeToString(raw[5:SSHDataHeaderSize]),
		Data:     data,
	}, nil
}
