package protocol

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

const ProtocolVersion = 1

var ErrEmptyType = errors.New("protocol message type is required")

type Envelope struct {
	Type      string     `json:"type"`
	RequestID string     `json:"request_id,omitempty"`
	Payload   any        `json:"payload,omitempty"`
	Error     *ErrorBody `json:"error,omitempty"`
}

type ErrorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func NewEnvelope(messageType, requestID string, payload any) Envelope {
	return Envelope{
		Type:      messageType,
		RequestID: requestID,
		Payload:   payload,
	}
}

func Encode(msg Envelope) ([]byte, error) {
	if strings.TrimSpace(msg.Type) == "" {
		return nil, ErrEmptyType
	}

	raw, err := json.Marshal(msg)
	if err != nil {
		return nil, fmt.Errorf("marshal protocol envelope: %w", err)
	}

	return raw, nil
}

func Decode(raw []byte) (*Envelope, error) {
	var msg Envelope
	if err := json.Unmarshal(raw, &msg); err != nil {
		return nil, fmt.Errorf("unmarshal protocol envelope: %w", err)
	}

	if strings.TrimSpace(msg.Type) == "" {
		return nil, ErrEmptyType
	}

	return &msg, nil
}

func (e Envelope) DecodePayload(target any) error {
	if target == nil {
		return errors.New("payload target is required")
	}
	if e.Payload == nil {
		return errors.New("payload is empty")
	}

	raw, err := json.Marshal(e.Payload)
	if err != nil {
		return fmt.Errorf("marshal payload: %w", err)
	}
	if err := json.Unmarshal(raw, target); err != nil {
		return fmt.Errorf("unmarshal payload: %w", err)
	}

	return nil
}
