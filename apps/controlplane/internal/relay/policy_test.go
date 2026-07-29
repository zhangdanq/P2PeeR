package relay

import "testing"

func TestPolicy_DeniesHighBitrateRequest(t *testing.T) {
	p := Policy{MaxBitrateKbps: 768, MaxConcurrent: 2}

	if err := p.Allow(2048, 1); err == nil {
		t.Fatal("expected high bitrate request to be rejected")
	}
}

func TestPolicy_DeniesExcessConcurrency(t *testing.T) {
	p := Policy{MaxBitrateKbps: 768, MaxConcurrent: 2}

	if err := p.Allow(640, 2); err == nil {
		t.Fatal("expected concurrent relay request to be rejected")
	}
}

func TestPolicy_AllowsFallbackWithinGuardrails(t *testing.T) {
	if err := DefaultPolicy().Allow(384, 1); err != nil {
		t.Fatalf("Allow() error = %v", err)
	}
}
