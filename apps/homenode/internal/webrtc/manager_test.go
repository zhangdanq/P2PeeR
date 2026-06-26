package webrtc

import (
	"strings"
	"testing"

	pion "github.com/pion/webrtc/v4"
)

func TestManager_HandleOfferReturnsAnswer(t *testing.T) {
	mgr, err := NewManager("node-dev-001")
	if err != nil {
		t.Fatalf("NewManager() error = %v", err)
	}

	offerer, offer := newOfferPeer(t)
	defer offerer.Close()

	answer, err := mgr.HandleOffer("sess-1", offer.SDP)
	if err != nil {
		t.Fatalf("HandleOffer() error = %v", err)
	}
	if strings.TrimSpace(answer) == "" {
		t.Fatal("expected non-empty answer")
	}

	if err := offerer.SetRemoteDescription(pion.SessionDescription{
		Type: pion.SDPTypeAnswer,
		SDP:  answer,
	}); err != nil {
		t.Fatalf("SetRemoteDescription() error = %v", err)
	}
}

func TestManager_AddICECandidateBuffersBeforeOffer(t *testing.T) {
	mgr, err := NewManager("node-dev-001")
	if err != nil {
		t.Fatalf("NewManager() error = %v", err)
	}

	err = mgr.AddICECandidate("missing-session", `{"candidate":"candidate:1 1 udp 1 127.0.0.1 3478 typ host"}`)
	if err != nil {
		t.Fatalf("AddICECandidate() error = %v", err)
	}
}

func newOfferPeer(t *testing.T) (*pion.PeerConnection, pion.SessionDescription) {
	t.Helper()

	pc, err := pion.NewPeerConnection(pion.Configuration{})
	if err != nil {
		t.Fatalf("NewPeerConnection() error = %v", err)
	}

	if _, err := pc.CreateDataChannel("control", nil); err != nil {
		pc.Close()
		t.Fatalf("CreateDataChannel() error = %v", err)
	}

	offer, err := pc.CreateOffer(nil)
	if err != nil {
		pc.Close()
		t.Fatalf("CreateOffer() error = %v", err)
	}
	if err := pc.SetLocalDescription(offer); err != nil {
		pc.Close()
		t.Fatalf("SetLocalDescription() error = %v", err)
	}

	<-pion.GatheringCompletePromise(pc)

	local := pc.LocalDescription()
	if local == nil {
		pc.Close()
		t.Fatal("expected local description")
	}

	return pc, *local
}
