package protocol

import (
	"errors"
	"testing"
)

func TestEncodeDecodeCatalogListResponse(t *testing.T) {
	msg := NewEnvelope(CatalogListResponseType, "req-100", CatalogListResponsePayload{
		Items: []CatalogItem{
			{
				MediaID:   "movie-001",
				Name:      "movie.mp4",
				Path:      "/movie.mp4",
				SizeBytes: 1024,
				Kind:      "video",
				Container: "mp4",
				Playable:  true,
				PlaybackProfile: PlaybackProfile{
					PreferredDelivery:    "direct",
					EstimatedBitrateKbps: 768,
				},
			},
		},
	})

	raw, err := Encode(msg)
	if err != nil {
		t.Fatalf("Encode() error = %v", err)
	}

	got, err := Decode(raw)
	if err != nil {
		t.Fatalf("Decode() error = %v", err)
	}

	if got.Type != CatalogListResponseType {
		t.Fatalf("type = %s", got.Type)
	}
	if got.RequestID != "req-100" {
		t.Fatalf("request id = %s", got.RequestID)
	}

	var payload CatalogListResponsePayload
	if err := got.DecodePayload(&payload); err != nil {
		t.Fatalf("DecodePayload() error = %v", err)
	}
	if len(payload.Items) != 1 {
		t.Fatalf("len(items) = %d", len(payload.Items))
	}
	if payload.Items[0].MediaID != "movie-001" {
		t.Fatalf("media id = %s", payload.Items[0].MediaID)
	}
	if payload.Items[0].PlaybackProfile.PreferredDelivery != "direct" {
		t.Fatalf("preferred delivery = %s", payload.Items[0].PlaybackProfile.PreferredDelivery)
	}
}

func TestDecodeRejectsEnvelopeWithoutType(t *testing.T) {
	_, err := Decode([]byte(`{"request_id":"req-1","payload":{"path":"/"}}`))
	if !errors.Is(err, ErrEmptyType) {
		t.Fatalf("Decode() error = %v, want %v", err, ErrEmptyType)
	}
}

func TestDecodePayloadRejectsEmptyPayload(t *testing.T) {
	msg := Envelope{Type: ControlReadyType, RequestID: "req-2"}

	var payload ControlReadyPayload
	err := msg.DecodePayload(&payload)
	if err == nil {
		t.Fatal("DecodePayload() error = nil, want error")
	}
}
