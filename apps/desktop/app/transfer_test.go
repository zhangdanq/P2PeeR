package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zth/p2peer/apps/shared/protocol"
)

const testTransferID = "00112233445566778899aabbccddeeff"

func TestProgressTrackerAdvancesOnlyFromAcknowledgedBytes(t *testing.T) {
	now := time.Unix(100, 0)
	tracker := newProgressTracker(1024, func() time.Time { return now })

	first := tracker.update(256)
	now = now.Add(time.Second)
	second := tracker.update(768)

	if first.Progress != 25 {
		t.Fatalf("first progress = %v", first.Progress)
	}
	if second.Progress != 75 {
		t.Fatalf("second progress = %v", second.Progress)
	}
	if second.SpeedBPS <= 0 {
		t.Fatalf("second speed = %f", second.SpeedBPS)
	}
}

func TestProgressTrackerUsesExactThreeSecondWindow(t *testing.T) {
	now := time.Unix(100, 0)
	tracker := newProgressTracker(600, func() time.Time { return now })

	tracker.update(0)
	now = now.Add(3 * time.Second)
	atBoundary := tracker.update(300)
	if atBoundary.SpeedBPS != 100 {
		t.Fatalf("speed at three-second boundary = %f, want 100", atBoundary.SpeedBPS)
	}

	now = now.Add(time.Nanosecond)
	afterBoundary := tracker.update(300)
	if afterBoundary.SpeedBPS != 0 {
		t.Fatalf("speed after old sample expires = %f, want 0", afterBoundary.SpeedBPS)
	}

	now = now.Add(time.Second)
	monotonic := tracker.update(200)
	if monotonic.BytesDone != 300 || monotonic.Progress != 50 {
		t.Fatalf("regressing update = %#v", monotonic)
	}
}

func TestWaitForBufferedAmountResumesOnlyAtLowWater(t *testing.T) {
	dc := newFakeTransferChannel()
	dc.setBufferedAmount(protocol.FileBufferHighWater)
	lowCh := make(chan struct{}, 2)
	done := make(chan struct{})
	result := make(chan error, 1)

	go func() {
		result <- waitForBufferedAmount(context.Background(), done, dc, lowCh)
	}()

	select {
	case err := <-result:
		t.Fatalf("backpressure did not engage at high water: %v", err)
	case <-time.After(20 * time.Millisecond):
	}

	dc.setBufferedAmount(protocol.FileBufferLowWater + 1)
	lowCh <- struct{}{}
	select {
	case err := <-result:
		t.Fatalf("backpressure released above low water with error %v", err)
	case <-time.After(50 * time.Millisecond):
	}

	dc.setBufferedAmount(protocol.FileBufferLowWater)
	lowCh <- struct{}{}
	select {
	case err := <-result:
		if err != nil {
			t.Fatalf("waitForBufferedAmount() error = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("backpressure did not release at low water")
	}
}

func TestDesktopDownloadZeroByteFileCompletesAfterFinish(t *testing.T) {
	destination := filepath.Join(t.TempDir(), "empty.bin")
	dc := newFakeTransferChannel()
	client := newTransferClient(dc)
	client.newID = func() (string, error) { return testTransferID, nil }

	done := make(chan error, 1)
	go func() {
		_, err := client.download(context.Background(), "empty.bin", destination, nil)
		done <- err
	}()

	dc.waitForEnvelopeType(t, protocol.FileOpenRequestType)
	if err := client.handleText(mustEnvelope(t, protocol.FileOpenAcceptedType, testTransferID, protocol.FileOpenAcceptedPayload{
		Path:      "empty.bin",
		SizeBytes: 0,
		ChunkSize: protocol.FileChunkSize,
	})); err != nil {
		t.Fatal(err)
	}

	sum := sha256.Sum256(nil)
	if err := client.handleText(mustEnvelope(t, protocol.FileFinishType, testTransferID, protocol.FileFinishPayload{
		SizeBytes: 0,
		SHA256:    hex.EncodeToString(sum[:]),
	})); err != nil {
		t.Fatal(err)
	}

	if err := <-done; err != nil {
		t.Fatal(err)
	}

	info, err := os.Stat(destination)
	if err != nil {
		t.Fatalf("Stat(%q) error = %v", destination, err)
	}
	if info.Size() != 0 {
		t.Fatalf("downloaded size = %d", info.Size())
	}
}

func TestDesktopTransferProtocolErrorsFailActiveDownloadAndCleanPart(t *testing.T) {
	otherTransferID := "ffeeddccbbaa99887766554433221100"
	tests := []struct {
		name   string
		handle func(*testing.T, *transferClient) error
	}{
		{
			name: "malformed envelope",
			handle: func(_ *testing.T, client *transferClient) error {
				return client.handleText([]byte("{"))
			},
		},
		{
			name: "invalid file envelope",
			handle: func(t *testing.T, client *transferClient) error {
				return client.handleText(mustEnvelope(t, "file.unknown", testTransferID, nil))
			},
		},
		{
			name: "bad chunk magic",
			handle: func(t *testing.T, client *transferClient) error {
				raw := mustChunk(t, testTransferID, 0, []byte("payload"))
				raw[0] ^= 0xff
				return client.handleBinary(raw)
			},
		},
		{
			name: "bad chunk version",
			handle: func(t *testing.T, client *transferClient) error {
				raw := mustChunk(t, testTransferID, 0, []byte("payload"))
				raw[4]++
				return client.handleBinary(raw)
			},
		},
		{
			name: "wrong active transfer id",
			handle: func(t *testing.T, client *transferClient) error {
				return client.handleBinary(mustChunk(t, otherTransferID, 0, []byte("payload")))
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			destination := filepath.Join(t.TempDir(), "bad.bin")
			partPath := filepath.Join(filepath.Dir(destination), ".p2peer-"+testTransferID+".part")
			dc := newFakeTransferChannel()
			client := newTransferClient(dc)
			client.newID = func() (string, error) { return testTransferID, nil }
			updates := newTransferUpdateCollector()
			done := make(chan transferCallResult, 1)

			go func() {
				update, err := client.download(context.Background(), "bad.bin", destination, updates.add)
				done <- transferCallResult{update: update, err: err}
			}()

			dc.waitForEnvelopeType(t, protocol.FileOpenRequestType)
			if err := client.handleText(mustEnvelope(t, protocol.FileOpenAcceptedType, testTransferID, protocol.FileOpenAcceptedPayload{
				Path:      "bad.bin",
				SizeBytes: int64(len("payload")),
				ChunkSize: protocol.FileChunkSize,
			})); err != nil {
				t.Fatal(err)
			}

			if err := tc.handle(t, client); err == nil {
				t.Fatal("expected protocol error")
			}

			var result transferCallResult
			select {
			case result = <-done:
			case <-time.After(250 * time.Millisecond):
				client.closeWithError(errors.New("test cleanup"))
				t.Fatal("active download was not terminated")
			}
			if result.err == nil {
				t.Fatal("expected caller to receive transfer failure")
			}
			if result.update == nil || result.update.State != transferStateFailed {
				t.Fatalf("terminal update = %#v", result.update)
			}
			if _, err := os.Stat(partPath); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("part file still exists: %v", err)
			}

			errorEnvelope := dc.waitForEnvelopeType(t, protocol.FileErrorType)
			if errorEnvelope.RequestID != testTransferID || errorEnvelope.Error == nil || errorEnvelope.Error.Message == "" {
				t.Fatalf("file.error envelope = %#v", errorEnvelope)
			}
		})
	}
}

func TestDesktopDownloadWritesPartThenRenamesAfterComplete(t *testing.T) {
	destination := filepath.Join(t.TempDir(), "download.mp4")
	dc := newFakeTransferChannel()
	client := newTransferClient(dc)
	client.newID = func() (string, error) { return testTransferID, nil }

	data := bytes.Repeat([]byte("d"), protocol.FileChunkSize+11)
	updates := newTransferUpdateCollector()
	done := make(chan error, 1)
	go func() {
		_, err := client.download(context.Background(), "movie.mp4", destination, func(update TransferUpdate) {
			updates.add(update)
		})
		done <- err
	}()

	dc.waitForEnvelopeType(t, protocol.FileOpenRequestType)
	if err := client.handleText(mustEnvelope(t, protocol.FileOpenAcceptedType, testTransferID, protocol.FileOpenAcceptedPayload{
		Path:      "movie.mp4",
		SizeBytes: int64(len(data)),
		ChunkSize: protocol.FileChunkSize,
	})); err != nil {
		t.Fatal(err)
	}
	if err := client.handleBinary(mustChunk(t, testTransferID, 0, data[:protocol.FileChunkSize])); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(destination); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("destination exists before completion: %v", err)
	}
	if err := client.handleBinary(mustChunk(t, testTransferID, protocol.FileChunkSize, data[protocol.FileChunkSize:])); err != nil {
		t.Fatal(err)
	}
	tr, err := client.activeTransfer(testTransferID)
	if err != nil {
		t.Fatal(err)
	}

	sum := sha256.Sum256(data)
	if err := client.handleText(mustEnvelope(t, protocol.FileFinishType, testTransferID, protocol.FileFinishPayload{
		SizeBytes: int64(len(data)),
		SHA256:    hex.EncodeToString(sum[:]),
	})); err != nil {
		t.Fatal(err)
	}

	if err := <-done; err != nil {
		t.Fatal(err)
	}
	// download returns as soon as its result is finalized, while UI progress is
	// delivered by a separate notifier goroutine. Wait for that terminal event
	// before asserting the progress sequence to avoid a scheduling race.
	select {
	case <-tr.notifierDone:
	case <-time.After(time.Second):
		t.Fatal("download notifier did not finish")
	}

	got, err := os.ReadFile(destination)
	if err != nil {
		t.Fatalf("ReadFile(%q) error = %v", destination, err)
	}
	if !bytes.Equal(got, data) {
		t.Fatal("downloaded bytes mismatch")
	}

	acks := dc.envelopesOfType(t, protocol.FileAckType)
	if len(acks) != 1 {
		t.Fatalf("ack count = %d", len(acks))
	}
	assertMonotonicCompletedProgress(t, updates.all())
}

func TestDesktopDownloadReportsVerifyingCommittingCompletedInOrder(t *testing.T) {
	destination := filepath.Join(t.TempDir(), "states.bin")
	data := []byte("state contract")
	dc := newFakeTransferChannel()
	client := newTransferClient(dc)
	client.newID = func() (string, error) { return testTransferID, nil }
	stateAtPublish := make(chan string, 1)
	client.beforePublish = func() {
		tr, err := client.activeTransfer(testTransferID)
		if err != nil {
			stateAtPublish <- "missing active transfer"
			return
		}
		tr.mu.Lock()
		stateAtPublish <- tr.state
		tr.mu.Unlock()
	}
	updates := newTransferUpdateCollector()
	done := make(chan transferCallResult, 1)
	go func() {
		update, err := client.download(context.Background(), "states.bin", destination, updates.add)
		done <- transferCallResult{update: update, err: err}
	}()

	dc.waitForEnvelopeType(t, protocol.FileOpenRequestType)
	if err := client.handleText(mustEnvelope(t, protocol.FileOpenAcceptedType, testTransferID, protocol.FileOpenAcceptedPayload{
		Path:      "states.bin",
		SizeBytes: int64(len(data)),
		ChunkSize: protocol.FileChunkSize,
	})); err != nil {
		t.Fatal(err)
	}
	if err := client.handleBinary(mustChunk(t, testTransferID, 0, data)); err != nil {
		t.Fatal(err)
	}
	tr, err := client.activeTransfer(testTransferID)
	if err != nil {
		t.Fatal(err)
	}

	sum := sha256.Sum256(data)
	if err := client.handleText(mustEnvelope(t, protocol.FileFinishType, testTransferID, protocol.FileFinishPayload{
		SizeBytes: int64(len(data)),
		SHA256:    hex.EncodeToString(sum[:]),
	})); err != nil {
		t.Fatal(err)
	}
	if result := <-done; result.err != nil {
		t.Fatal(result.err)
	}
	select {
	case <-tr.notifierDone:
	case <-time.After(time.Second):
		t.Fatal("download notifier did not finish")
	}

	if got := <-stateAtPublish; got != transferStateCommitting {
		t.Fatalf("state before publish = %q, want committing", got)
	}
	all := updates.all()
	var contractStates []string
	for _, update := range all {
		switch update.State {
		case transferStateVerifying, transferStateCommitting, transferStateCompleted:
			contractStates = append(contractStates, update.State)
		}
	}
	if got := strings.Join(contractStates, " -> "); got != "verifying -> committing -> completed" {
		t.Fatalf("download state contract = %q", got)
	}
	if len(all) == 0 || all[len(all)-1].State != transferStateCompleted {
		t.Fatalf("last update = %#v, want completed terminal", all)
	}
	assertSingleTerminalUpdate(t, all, transferStateCompleted)
}

func TestDesktopDownloadPublishNeverOverwritesRacingDestination(t *testing.T) {
	directory := t.TempDir()
	destination := filepath.Join(directory, "racing.bin")
	partPath := filepath.Join(directory, ".p2peer-"+testTransferID+".part")
	data := []byte("downloaded payload")
	existing := []byte("existing destination")
	dc := newFakeTransferChannel()
	client := newTransferClient(dc)
	client.newID = func() (string, error) { return testTransferID, nil }
	client.beforePublish = func() {
		if err := os.WriteFile(destination, existing, 0o644); err != nil {
			t.Errorf("WriteFile(racing destination) error = %v", err)
		}
	}

	done := make(chan transferCallResult, 1)
	go func() {
		update, err := client.download(context.Background(), "racing.bin", destination, nil)
		done <- transferCallResult{update: update, err: err}
	}()

	dc.waitForEnvelopeType(t, protocol.FileOpenRequestType)
	if err := client.handleText(mustEnvelope(t, protocol.FileOpenAcceptedType, testTransferID, protocol.FileOpenAcceptedPayload{
		Path:      "racing.bin",
		SizeBytes: int64(len(data)),
		ChunkSize: protocol.FileChunkSize,
	})); err != nil {
		t.Fatal(err)
	}
	if err := client.handleBinary(mustChunk(t, testTransferID, 0, data)); err != nil {
		t.Fatal(err)
	}

	sum := sha256.Sum256(data)
	if err := client.handleText(mustEnvelope(t, protocol.FileFinishType, testTransferID, protocol.FileFinishPayload{
		SizeBytes: int64(len(data)),
		SHA256:    hex.EncodeToString(sum[:]),
	})); err == nil {
		t.Fatal("expected no-clobber publish failure")
	}

	result := <-done
	if result.err == nil || result.update == nil || result.update.State != transferStateFailed {
		t.Fatalf("download result = %#v, error = %v", result.update, result.err)
	}
	got, err := os.ReadFile(destination)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, existing) {
		t.Fatalf("destination was overwritten: got %q", got)
	}
	if _, err := os.Stat(partPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("part file still exists: %v", err)
	}
	if completes := dc.envelopesOfType(t, protocol.FileCompleteType); len(completes) != 0 {
		t.Fatalf("sent file.complete after failed publish: %#v", completes)
	}
}

func TestDesktopDownloadCancelWinningBeforeCommitPreventsPublish(t *testing.T) {
	terminalEntered := make(chan TransferUpdate, 1)
	releaseTerminal := make(chan struct{})
	updates := newTransferUpdateCollector()
	prepared := prepareDownloadFinishRace(t, nil, func(update TransferUpdate) {
		updates.add(update)
		if update.State == transferStateCancelled {
			terminalEntered <- update
			<-releaseTerminal
		}
	})

	cancelDone := make(chan error, 1)
	go func() {
		cancelDone <- prepared.client.cancel(testTransferID, "cancel wins")
	}()
	select {
	case update := <-terminalEntered:
		if update.State != transferStateCancelled {
			t.Fatalf("first terminal state = %q", update.State)
		}
	case <-time.After(time.Second):
		t.Fatal("cancel did not enter terminal transition")
	}

	finishStarted := make(chan struct{})
	finishDone := make(chan error, 1)
	go func() {
		close(finishStarted)
		finishDone <- prepared.client.handleFinish(prepared.transfer, prepared.finish)
	}()
	<-finishStarted

	if _, err := os.Stat(prepared.destination); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("destination published after cancel won: %v", err)
	}
	if completes := prepared.dc.envelopesOfType(t, protocol.FileCompleteType); len(completes) != 0 {
		t.Fatalf("sent file.complete after cancel won: %#v", completes)
	}

	close(releaseTerminal)
	if err := <-cancelDone; err != nil {
		t.Fatalf("cancel() error = %v", err)
	}
	if err := <-finishDone; err == nil {
		t.Fatal("finish returned nil after cancel won")
	}
	result := <-prepared.done
	if result.err == nil || result.update == nil || result.update.State != transferStateCancelled {
		t.Fatalf("download result = %#v, error = %v", result.update, result.err)
	}
	assertDownloadFinishRaceOutcome(t, prepared, updates, transferStateCancelled, false, 0)
}

func TestDesktopDownloadCommitWinningBeforePublishMakesCancelNoOp(t *testing.T) {
	publishEntered := make(chan struct{})
	releasePublish := make(chan struct{})
	var publishOnce sync.Once
	updates := newTransferUpdateCollector()
	prepared := prepareDownloadFinishRace(t, func() {
		publishOnce.Do(func() {
			close(publishEntered)
		})
		<-releasePublish
	}, updates.add)

	finishDone := make(chan error, 1)
	go func() {
		finishDone <- prepared.client.handleFinish(prepared.transfer, prepared.finish)
	}()
	select {
	case <-publishEntered:
	case <-time.After(time.Second):
		t.Fatal("commit did not reach pre-publish barrier")
	}

	cancelAttempted := make(chan struct{})
	cancelDone := make(chan error, 1)
	go func() {
		close(cancelAttempted)
		cancelDone <- prepared.client.cancel(testTransferID, "cancel loses")
	}()
	<-cancelAttempted
	select {
	case err := <-cancelDone:
		t.Fatalf("cancel returned before commit completed: %v", err)
	case <-time.After(100 * time.Millisecond):
	}

	if _, err := os.Stat(prepared.destination); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("destination exists before publish barrier release: %v", err)
	}
	if completes := prepared.dc.envelopesOfType(t, protocol.FileCompleteType); len(completes) != 0 {
		t.Fatalf("sent file.complete before publish: %#v", completes)
	}

	close(releasePublish)
	if err := <-finishDone; err != nil {
		t.Fatalf("handleFinish() error = %v", err)
	}
	if err := <-cancelDone; err != nil {
		t.Fatalf("losing cancel error = %v", err)
	}
	result := <-prepared.done
	if result.err != nil || result.update == nil || result.update.State != transferStateCompleted {
		t.Fatalf("download result = %#v, error = %v", result.update, result.err)
	}
	assertDownloadFinishRaceOutcome(t, prepared, updates, transferStateCompleted, true, 1)
	if cancels := prepared.dc.envelopesOfType(t, protocol.FileCancelType); len(cancels) != 0 {
		t.Fatalf("losing cancel sent file.cancel: %#v", cancels)
	}
}

func TestDesktopTransferTerminalTransitionOccursExactlyOnce(t *testing.T) {
	dc := newFakeTransferChannel()
	client := newTransferClient(dc)
	client.newID = func() (string, error) { return testTransferID, nil }
	terminalEntered := make(chan TransferUpdate, 2)
	releaseTerminal := make(chan struct{})
	updates := newTransferUpdateCollector()

	tr, err := client.startTransfer(protocol.FileOperationUpload, "race.bin", 1, func(update TransferUpdate) {
		updates.add(update)
		if update.State == transferStateCompleted || update.State == transferStateCancelled || update.State == transferStateFailed {
			terminalEntered <- update
			<-releaseTerminal
		}
	})
	if err != nil {
		t.Fatal(err)
	}

	start := make(chan struct{})
	var workers sync.WaitGroup
	workers.Add(2)
	go func() {
		defer workers.Done()
		<-start
		client.completeTransfer(tr)
	}()
	go func() {
		defer workers.Done()
		<-start
		client.abortTransfer(tr, errors.New("cancelled concurrently"), true)
	}()
	close(start)

	first := <-terminalEntered
	select {
	case second := <-terminalEntered:
		close(releaseTerminal)
		workers.Wait()
		t.Fatalf("multiple terminal updates: first=%q second=%q", first.State, second.State)
	case <-time.After(100 * time.Millisecond):
	}
	close(releaseTerminal)
	workers.Wait()

	result := tr.currentResult()
	if result.update == nil || result.update.State != first.State {
		t.Fatalf("stored result = %#v, first terminal = %#v", result.update, first)
	}
	var terminalCount int
	for _, update := range updates.all() {
		if update.State == transferStateCompleted || update.State == transferStateCancelled || update.State == transferStateFailed {
			terminalCount++
		}
	}
	if terminalCount != 1 {
		t.Fatalf("terminal update count = %d", terminalCount)
	}
}

func TestDesktopTransferNotificationsNeverRegressAfterTerminal(t *testing.T) {
	dc := newFakeTransferChannel()
	client := newTransferClient(dc)
	client.newID = func() (string, error) { return testTransferID, nil }
	nonTerminalEntered := make(chan struct{})
	releaseNonTerminal := make(chan struct{})
	terminalNotified := make(chan struct{})
	var enteredOnce sync.Once
	var terminalOnce sync.Once
	updates := newTransferUpdateCollector()

	tr, err := client.startTransfer(protocol.FileOperationUpload, "ordered.bin", 1, func(update TransferUpdate) {
		if update.State == transferStateTransferring {
			enteredOnce.Do(func() {
				close(nonTerminalEntered)
				<-releaseNonTerminal
			})
		}
		updates.add(update)
		if update.State == transferStateCancelled {
			terminalOnce.Do(func() {
				close(terminalNotified)
			})
		}
	})
	if err != nil {
		t.Fatal(err)
	}

	emitDone := make(chan struct{})
	go func() {
		tr.emit(transferStateTransferring, 1, "", false)
		close(emitDone)
	}()
	select {
	case <-nonTerminalEntered:
	case <-time.After(time.Second):
		t.Fatal("non-terminal notification did not reach barrier")
	}

	terminalDone := make(chan struct{})
	go func() {
		client.abortTransfer(tr, errors.New("cancelled"), true)
		close(terminalDone)
	}()

	terminalBeforeRelease := false
	select {
	case <-terminalNotified:
		terminalBeforeRelease = true
	case <-time.After(100 * time.Millisecond):
	}
	close(releaseNonTerminal)

	select {
	case <-emitDone:
	case <-time.After(time.Second):
		t.Fatal("non-terminal notification did not complete")
	}
	select {
	case <-terminalDone:
	case <-time.After(time.Second):
		t.Fatal("terminal notification did not complete")
	}
	select {
	case <-tr.notifierDone:
	case <-time.After(time.Second):
		t.Fatal("notifier did not drain terminal event")
	}
	if terminalBeforeRelease {
		t.Fatal("terminal notification overtook an earlier non-terminal notification")
	}

	tr.emit(transferStateTransferring, 1, "", false)
	all := updates.all()
	if len(all) != 2 {
		t.Fatalf("notification count = %d, updates = %#v", len(all), all)
	}
	if all[0].State != transferStateTransferring || all[1].State != transferStateCancelled {
		t.Fatalf("notification order = [%q, %q]", all[0].State, all[1].State)
	}
}

func TestDesktopTransferProgressCallbackCanReenterCancel(t *testing.T) {
	dc := newFakeTransferChannel()
	client := newTransferClient(dc)
	client.newID = func() (string, error) { return testTransferID, nil }
	updates := newTransferUpdateCollector()
	terminalNotified := make(chan struct{})
	var terminalOnce sync.Once

	tr, err := client.startTransfer(protocol.FileOperationUpload, "reentrant.bin", 1, func(update TransferUpdate) {
		updates.add(update)
		if update.State == transferStateTransferring {
			if err := client.cancel(testTransferID, "cancel from callback"); err != nil {
				t.Errorf("reentrant cancel error = %v", err)
			}
		}
		if update.State == transferStateCancelled {
			terminalOnce.Do(func() {
				close(terminalNotified)
			})
		}
	})
	if err != nil {
		t.Fatal(err)
	}

	tr.emit(transferStateTransferring, 1, "", false)
	select {
	case <-terminalNotified:
	case <-time.After(time.Second):
		t.Fatal("reentrant cancel deadlocked notifier")
	}
	select {
	case <-tr.notifierDone:
	case <-time.After(time.Second):
		t.Fatal("notifier did not stop after terminal callback")
	}
	result := tr.currentResult()
	if result.err == nil || result.update == nil || result.update.State != transferStateCancelled {
		t.Fatalf("terminal result = %#v, error = %v", result.update, result.err)
	}
	all := updates.all()
	if len(all) != 2 || all[0].State != transferStateTransferring || all[1].State != transferStateCancelled {
		t.Fatalf("updates = %#v", all)
	}
}

func TestDesktopUploadOpeningCallbackCancelPreventsOpenSend(t *testing.T) {
	source := filepath.Join(t.TempDir(), "opening.bin")
	if err := os.WriteFile(source, []byte("payload"), 0o644); err != nil {
		t.Fatal(err)
	}
	dc := newFakeTransferChannel()
	client := newTransferClient(dc)
	client.newID = func() (string, error) { return testTransferID, nil }
	openingCancelled := make(chan struct{})
	client.beforeOpenSend = func() {
		select {
		case <-openingCancelled:
		case <-time.After(time.Second):
			t.Error("opening callback did not cancel")
		}
	}
	done := make(chan transferCallResult, 1)

	go func() {
		update, err := client.upload(context.Background(), source, "opening.bin", func(update TransferUpdate) {
			if update.State == transferStateOpening {
				if err := client.cancel(testTransferID, "cancel opening"); err != nil {
					t.Errorf("cancel opening error = %v", err)
				}
				close(openingCancelled)
			}
		})
		done <- transferCallResult{update: update, err: err}
	}()

	select {
	case result := <-done:
		if result.err == nil || result.update == nil || result.update.State != transferStateCancelled {
			t.Fatalf("upload result = %#v, error = %v", result.update, result.err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("upload did not stop after opening cancel")
	}
	if opens := dc.envelopesOfType(t, protocol.FileOpenRequestType); len(opens) != 0 {
		t.Fatalf("sent open after opening cancel: %#v", opens)
	}
	if frames := dc.binaryFrames(); len(frames) != 0 {
		t.Fatalf("sent %d chunks after opening cancel", len(frames))
	}
	if finishes := dc.envelopesOfType(t, protocol.FileFinishType); len(finishes) != 0 {
		t.Fatalf("sent finish after opening cancel: %#v", finishes)
	}
}

func TestDesktopUploadTeardownBeforeSourceAttachClosesLateFile(t *testing.T) {
	source := filepath.Join(t.TempDir(), "late-source.bin")
	if err := os.WriteFile(source, []byte("payload"), 0o644); err != nil {
		t.Fatal(err)
	}

	dc := newFakeTransferChannel()
	client := newTransferClient(dc)
	client.newID = func() (string, error) { return testTransferID, nil }
	attachEntered := make(chan *os.File, 1)
	releaseAttach := make(chan struct{})
	client.beforeSourceAttach = func(file *os.File) {
		attachEntered <- file
		<-releaseAttach
	}
	updates := newTransferUpdateCollector()
	done := make(chan transferCallResult, 1)
	go func() {
		update, err := client.upload(context.Background(), source, "late-source.bin", updates.add)
		done <- transferCallResult{update: update, err: err}
	}()

	var opened *os.File
	select {
	case opened = <-attachEntered:
	case <-time.After(time.Second):
		t.Fatal("upload did not reach source attach barrier")
	}
	tr, err := client.activeTransfer(testTransferID)
	if err != nil {
		t.Fatal(err)
	}

	client.closeWithError(errors.New("session lost"))
	close(releaseAttach)

	var result transferCallResult
	select {
	case result = <-done:
	case <-time.After(time.Second):
		t.Fatal("upload did not return after teardown")
	}
	if result.err == nil || result.update == nil || result.update.State != transferStateCancelled {
		t.Fatalf("upload result = %#v, error = %v", result.update, result.err)
	}
	if _, err := opened.Stat(); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("late upload source remains open: %v", err)
	}
	select {
	case <-tr.notifierDone:
	case <-time.After(time.Second):
		t.Fatal("upload notifier did not finish")
	}
	assertSingleTerminalUpdate(t, updates.all(), transferStateCancelled)
}

func TestDesktopDownloadCancelBeforePartAttachClosesAndRemovesLatePart(t *testing.T) {
	directory := t.TempDir()
	destination := filepath.Join(directory, "late-part.bin")
	partPath := filepath.Join(directory, ".p2peer-"+testTransferID+".part")
	dc := newFakeTransferChannel()
	client := newTransferClient(dc)
	client.newID = func() (string, error) { return testTransferID, nil }
	attachEntered := make(chan *os.File, 1)
	releaseAttach := make(chan struct{})
	client.beforePartAttach = func(path string, file *os.File) {
		if path != partPath {
			t.Errorf("part path = %q, want %q", path, partPath)
		}
		attachEntered <- file
		<-releaseAttach
	}
	updates := newTransferUpdateCollector()
	done := make(chan transferCallResult, 1)
	go func() {
		update, err := client.download(context.Background(), "late-part.bin", destination, updates.add)
		done <- transferCallResult{update: update, err: err}
	}()

	dc.waitForEnvelopeType(t, protocol.FileOpenRequestType)
	acceptedDone := make(chan error, 1)
	go func() {
		acceptedDone <- client.handleText(mustEnvelope(t, protocol.FileOpenAcceptedType, testTransferID, protocol.FileOpenAcceptedPayload{
			Path:      "late-part.bin",
			SizeBytes: int64(len("payload")),
			ChunkSize: protocol.FileChunkSize,
		}))
	}()

	var opened *os.File
	select {
	case opened = <-attachEntered:
	case <-time.After(time.Second):
		t.Fatal("download did not reach part attach barrier")
	}
	tr, err := client.activeTransfer(testTransferID)
	if err != nil {
		t.Fatal(err)
	}
	if err := client.cancel(testTransferID, "cancel before part attach"); err != nil {
		t.Fatal(err)
	}
	close(releaseAttach)

	if err := <-acceptedDone; !errors.Is(err, errTransferStopped) {
		t.Fatalf("accepted handler error = %v, want transfer stopped", err)
	}
	var result transferCallResult
	select {
	case result = <-done:
	case <-time.After(time.Second):
		t.Fatal("download did not return after cancel")
	}
	if result.err == nil || result.update == nil || result.update.State != transferStateCancelled {
		t.Fatalf("download result = %#v, error = %v", result.update, result.err)
	}
	if _, err := opened.Stat(); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("late download part remains open: %v", err)
	}
	if _, err := os.Stat(partPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("late download part still exists: %v", err)
	}
	select {
	case <-tr.notifierDone:
	case <-time.After(time.Second):
		t.Fatal("download notifier did not finish")
	}
	assertSingleTerminalUpdate(t, updates.all(), transferStateCancelled)
	client.closeWithError(errors.New("test cleanup"))
}

func TestDesktopUploadCancelLinearizesWithBlockedChunkSend(t *testing.T) {
	source := filepath.Join(t.TempDir(), "blocked-send.bin")
	data := bytes.Repeat([]byte("b"), 2*protocol.FileChunkSize)
	if err := os.WriteFile(source, data, 0o644); err != nil {
		t.Fatal(err)
	}
	dc := newFakeTransferChannel()
	sendEntered := make(chan struct{}, 1)
	releaseSend := make(chan struct{})
	dc.blockBinary(sendEntered, releaseSend)
	client := newTransferClient(dc)
	client.newID = func() (string, error) { return testTransferID, nil }
	done := make(chan transferCallResult, 1)
	go func() {
		update, err := client.upload(context.Background(), source, "blocked-send.bin", nil)
		done <- transferCallResult{update: update, err: err}
	}()

	dc.waitForEnvelopeType(t, protocol.FileOpenRequestType)
	if err := client.handleText(mustEnvelope(t, protocol.FileOpenAcceptedType, testTransferID, protocol.FileOpenAcceptedPayload{
		Path:      "blocked-send.bin",
		SizeBytes: int64(len(data)),
		ChunkSize: protocol.FileChunkSize,
	})); err != nil {
		t.Fatal(err)
	}
	select {
	case <-sendEntered:
	case <-time.After(time.Second):
		t.Fatal("upload did not enter blocked chunk send")
	}

	cancelDone := make(chan error, 1)
	go func() {
		cancelDone <- client.cancel(testTransferID, "cancel blocked send")
	}()
	cancelReturnedBeforeSend := false
	select {
	case err := <-cancelDone:
		if err != nil {
			t.Fatalf("cancel error = %v", err)
		}
		cancelReturnedBeforeSend = true
	case <-time.After(100 * time.Millisecond):
	}
	close(releaseSend)
	if !cancelReturnedBeforeSend {
		if err := <-cancelDone; err != nil {
			t.Fatalf("cancel error = %v", err)
		}
	}
	if cancelReturnedBeforeSend {
		t.Fatal("cancel returned while a chunk send could still complete")
	}

	result := <-done
	if result.err == nil || result.update == nil || result.update.State != transferStateCancelled {
		t.Fatalf("upload result = %#v, error = %v", result.update, result.err)
	}
	dc.mu.Lock()
	completedBeforeCancelReturned := len(dc.binaries)
	dc.mu.Unlock()
	dc.assertBinaryCountStable(t, completedBeforeCancelReturned, 100*time.Millisecond)
	if finishes := dc.envelopesOfType(t, protocol.FileFinishType); len(finishes) != 0 {
		t.Fatalf("sent finish after cancel: %#v", finishes)
	}
}

func TestDesktopNotifierCoalescesAndAPIReturnsBeforeBlockedCallback(t *testing.T) {
	dc := newFakeTransferChannel()
	client := newTransferClient(dc)
	client.newID = func() (string, error) { return testTransferID, nil }
	callbackEntered := make(chan struct{}, 1)
	releaseCallback := make(chan struct{})
	updates := newTransferUpdateCollector()
	tr, err := client.startTransfer(protocol.FileOperationUpload, "coalesce.bin", 1000, func(update TransferUpdate) {
		if update.State == transferStateOpening {
			callbackEntered <- struct{}{}
			<-releaseCallback
		}
		updates.add(update)
	})
	if err != nil {
		t.Fatal(err)
	}
	tr.emit(transferStateOpening, 0, "", false)
	select {
	case <-callbackEntered:
	case <-time.After(time.Second):
		t.Fatal("notifier callback did not block")
	}

	for index := int64(1); index <= 1000; index++ {
		tr.emit(transferStateTransferring, index, "", false)
	}
	resultDone := make(chan transferCallResult, 1)
	go func() {
		update, err := client.waitResult(context.Background(), tr)
		resultDone <- transferCallResult{update: update, err: err}
	}()
	closeDone := make(chan struct{})
	go func() {
		client.closeWithError(errors.New("terminal"))
		close(closeDone)
	}()

	apiReturnedBeforeRelease := false
	select {
	case result := <-resultDone:
		if result.err == nil || result.update == nil || result.update.State != transferStateCancelled {
			t.Fatalf("result = %#v, error = %v", result.update, result.err)
		}
		apiReturnedBeforeRelease = true
	case <-time.After(100 * time.Millisecond):
	}
	closeReturnedBeforeRelease := false
	select {
	case <-closeDone:
		closeReturnedBeforeRelease = true
	case <-time.After(100 * time.Millisecond):
	}
	tr.eventMu.Lock()
	pending := len(tr.eventQueue)
	lastState := ""
	if pending > 0 {
		lastState = tr.eventQueue[pending-1].State
	}
	tr.eventMu.Unlock()
	close(releaseCallback)
	if !apiReturnedBeforeRelease {
		result := <-resultDone
		if result.err == nil {
			t.Fatal("expected terminal result")
		}
		t.Fatal("API waited for blocked progress callback")
	}
	if !closeReturnedBeforeRelease {
		<-closeDone
		t.Fatal("close waited for blocked progress callback")
	}
	if pending > 2 || lastState != transferStateCancelled {
		t.Fatalf("pending events = %d, last state = %q", pending, lastState)
	}
	select {
	case <-tr.notifierDone:
	case <-time.After(time.Second):
		t.Fatal("notifier did not stop")
	}
	all := updates.all()
	if len(all) != 3 {
		t.Fatalf("delivered updates = %d, want opening/latest/terminal: %#v", len(all), all)
	}
	if all[len(all)-2].BytesDone != 1000 || all[len(all)-1].State != transferStateCancelled {
		t.Fatalf("delivered updates = %#v", all)
	}
}

func TestTransferInboundQueueOverflowFailsTaskAndCloseStopsWorker(t *testing.T) {
	destination := filepath.Join(t.TempDir(), "overflow.bin")
	partPath := filepath.Join(filepath.Dir(destination), ".p2peer-"+testTransferID+".part")
	dc := newFakeTransferChannel()
	ackEntered := make(chan struct{}, 1)
	releaseAck := make(chan struct{})
	dc.blockTextType(protocol.FileAckType, ackEntered, releaseAck)
	client := newTransferClientWithInboundCapacity(dc, 1)
	client.newID = func() (string, error) { return testTransferID, nil }
	done := make(chan transferCallResult, 1)

	go func() {
		update, err := client.download(context.Background(), "overflow.bin", destination, nil)
		done <- transferCallResult{update: update, err: err}
	}()
	dc.waitForEnvelopeType(t, protocol.FileOpenRequestType)
	if err := client.handleText(mustEnvelope(t, protocol.FileOpenAcceptedType, testTransferID, protocol.FileOpenAcceptedPayload{
		Path:      "overflow.bin",
		SizeBytes: protocol.FileChunkSize,
		ChunkSize: protocol.FileChunkSize,
	})); err != nil {
		t.Fatal(err)
	}

	first := mustChunk(t, testTransferID, 0, bytes.Repeat([]byte{1}, protocol.FileChunkSize))
	second := mustChunk(t, testTransferID, protocol.FileChunkSize, bytes.Repeat([]byte{2}, protocol.FileChunkSize))
	if !client.enqueueInbound(first, false) {
		t.Fatal("first inbound frame was rejected")
	}
	select {
	case <-ackEntered:
	case <-time.After(time.Second):
		t.Fatal("worker did not begin processing first frame")
	}
	if !client.enqueueInbound(second, false) {
		t.Fatal("second inbound frame did not fill queue")
	}
	if client.enqueueInbound(second, false) {
		t.Fatal("overflowing inbound frame was accepted")
	}
	close(releaseAck)

	select {
	case result := <-done:
		if result.err == nil || result.update == nil || result.update.State != transferStateFailed {
			t.Fatalf("overflow result = %#v, error = %v", result.update, result.err)
		}
	case <-time.After(time.Second):
		t.Fatal("overflow did not fail active transfer")
	}
	if _, err := os.Stat(partPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("part file still exists: %v", err)
	}

	client.closeWithError(errors.New("test close"))
	select {
	case <-client.inboundDone:
	case <-time.After(time.Second):
		t.Fatal("inbound worker did not stop")
	}
}

func TestDesktopDownloadSyncsParentDirectoryAfterPublish(t *testing.T) {
	directory := t.TempDir()
	destination := filepath.Join(directory, "synced.bin")
	data := []byte("synced payload")
	dc := newFakeTransferChannel()
	client := newTransferClient(dc)
	client.newID = func() (string, error) { return testTransferID, nil }
	synced := make(chan string, 1)
	client.syncParent = func(path string) error {
		synced <- path
		return nil
	}
	done := make(chan transferCallResult, 1)

	go func() {
		update, err := client.download(context.Background(), "synced.bin", destination, nil)
		done <- transferCallResult{update: update, err: err}
	}()
	dc.waitForEnvelopeType(t, protocol.FileOpenRequestType)
	if err := client.handleText(mustEnvelope(t, protocol.FileOpenAcceptedType, testTransferID, protocol.FileOpenAcceptedPayload{
		Path:      "synced.bin",
		SizeBytes: int64(len(data)),
		ChunkSize: protocol.FileChunkSize,
	})); err != nil {
		t.Fatal(err)
	}
	if err := client.handleBinary(mustChunk(t, testTransferID, 0, data)); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	if err := client.handleText(mustEnvelope(t, protocol.FileFinishType, testTransferID, protocol.FileFinishPayload{
		SizeBytes: int64(len(data)),
		SHA256:    hex.EncodeToString(sum[:]),
	})); err != nil {
		t.Fatal(err)
	}
	if result := <-done; result.err != nil {
		t.Fatal(result.err)
	}
	select {
	case got := <-synced:
		if got != directory {
			t.Fatalf("synced directory = %q, want %q", got, directory)
		}
	default:
		t.Fatal("parent directory was not synced")
	}
}

func TestDesktopDownloadCompleteSendFailureStillCompletesPublishedFile(t *testing.T) {
	destination := filepath.Join(t.TempDir(), "published.bin")
	partPath := filepath.Join(filepath.Dir(destination), ".p2peer-"+testTransferID+".part")
	data := []byte("published payload")
	dc := newFakeTransferChannel()
	dc.failTextType(protocol.FileCompleteType, errors.New("data channel closed"))
	client := newTransferClient(dc)
	client.newID = func() (string, error) { return testTransferID, nil }
	updates := newTransferUpdateCollector()
	done := make(chan transferCallResult, 1)

	go func() {
		update, err := client.download(context.Background(), "published.bin", destination, updates.add)
		done <- transferCallResult{update: update, err: err}
	}()
	dc.waitForEnvelopeType(t, protocol.FileOpenRequestType)
	if err := client.handleText(mustEnvelope(t, protocol.FileOpenAcceptedType, testTransferID, protocol.FileOpenAcceptedPayload{
		Path:      "published.bin",
		SizeBytes: int64(len(data)),
		ChunkSize: protocol.FileChunkSize,
	})); err != nil {
		t.Fatal(err)
	}
	if err := client.handleBinary(mustChunk(t, testTransferID, 0, data)); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	if err := client.handleText(mustEnvelope(t, protocol.FileFinishType, testTransferID, protocol.FileFinishPayload{
		SizeBytes: int64(len(data)),
		SHA256:    hex.EncodeToString(sum[:]),
	})); err != nil {
		t.Fatalf("handle finish error = %v", err)
	}

	result := <-done
	if result.err != nil || result.update == nil || result.update.State != transferStateCompleted {
		t.Fatalf("download result = %#v, error = %v", result.update, result.err)
	}
	if !strings.Contains(result.update.Error, "file.complete") {
		t.Fatalf("completed update error = %q", result.update.Error)
	}
	got, err := os.ReadFile(destination)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, data) {
		t.Fatalf("published data = %q, want %q", got, data)
	}
	if _, err := os.Stat(partPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("part file still exists: %v", err)
	}
	if attempts := dc.textAttempts(protocol.FileCompleteType); attempts != 1 {
		t.Fatalf("file.complete attempts = %d", attempts)
	}
	all := updates.all()
	if got := all[len(all)-1].State; got != transferStateCompleted {
		t.Fatalf("last progress state = %q", got)
	}
}

func TestDesktopDownloadPostLinkFailuresRemainCompletedWithWarning(t *testing.T) {
	tests := []struct {
		name      string
		configure func(*transferClient)
		wantText  string
	}{
		{
			name: "remove part",
			configure: func(client *transferClient) {
				var calls int
				client.removePart = func(path string) error {
					calls++
					if calls == 1 {
						return errors.New("remove failed")
					}
					return os.Remove(path)
				}
			},
			wantText: "remove",
		},
		{
			name: "sync parent",
			configure: func(client *transferClient) {
				client.syncParent = func(string) error {
					return errors.New("sync failed")
				}
			},
			wantText: "sync",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			destination := filepath.Join(t.TempDir(), "post-link.bin")
			partPath := filepath.Join(filepath.Dir(destination), ".p2peer-"+testTransferID+".part")
			data := []byte("post link payload")
			dc := newFakeTransferChannel()
			client := newTransferClient(dc)
			client.newID = func() (string, error) { return testTransferID, nil }
			tc.configure(client)
			done := make(chan transferCallResult, 1)
			go func() {
				update, err := client.download(context.Background(), "post-link.bin", destination, nil)
				done <- transferCallResult{update: update, err: err}
			}()

			dc.waitForEnvelopeType(t, protocol.FileOpenRequestType)
			if err := client.handleText(mustEnvelope(t, protocol.FileOpenAcceptedType, testTransferID, protocol.FileOpenAcceptedPayload{
				Path:      "post-link.bin",
				SizeBytes: int64(len(data)),
				ChunkSize: protocol.FileChunkSize,
			})); err != nil {
				t.Fatal(err)
			}
			if err := client.handleBinary(mustChunk(t, testTransferID, 0, data)); err != nil {
				t.Fatal(err)
			}
			sum := sha256.Sum256(data)
			if err := client.handleText(mustEnvelope(t, protocol.FileFinishType, testTransferID, protocol.FileFinishPayload{
				SizeBytes: int64(len(data)),
				SHA256:    hex.EncodeToString(sum[:]),
			})); err != nil {
				t.Fatalf("handle finish error = %v", err)
			}

			result := <-done
			if result.err != nil || result.update == nil || result.update.State != transferStateCompleted {
				t.Fatalf("result = %#v, error = %v", result.update, result.err)
			}
			if !strings.Contains(result.update.Error, tc.wantText) {
				t.Fatalf("warning = %q, want %q", result.update.Error, tc.wantText)
			}
			got, err := os.ReadFile(destination)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, data) {
				t.Fatalf("published data = %q", got)
			}
			if _, err := os.Stat(partPath); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("part file still exists: %v", err)
			}
		})
	}
}

func TestDesktopDownloadRejectsShortNonFinalChunkAndCleansPart(t *testing.T) {
	destination := filepath.Join(t.TempDir(), "short.bin")
	partPath := filepath.Join(filepath.Dir(destination), ".p2peer-"+testTransferID+".part")
	dc := newFakeTransferChannel()
	client := newTransferClient(dc)
	client.newID = func() (string, error) { return testTransferID, nil }
	done := make(chan transferCallResult, 1)

	go func() {
		update, err := client.download(context.Background(), "short.bin", destination, nil)
		done <- transferCallResult{update: update, err: err}
	}()

	dc.waitForEnvelopeType(t, protocol.FileOpenRequestType)
	if err := client.handleText(mustEnvelope(t, protocol.FileOpenAcceptedType, testTransferID, protocol.FileOpenAcceptedPayload{
		Path:      "short.bin",
		SizeBytes: protocol.FileChunkSize + 1,
		ChunkSize: protocol.FileChunkSize,
	})); err != nil {
		t.Fatal(err)
	}
	if err := client.handleBinary(mustChunk(t, testTransferID, 0, []byte{1})); err == nil {
		t.Fatal("expected short non-final chunk error")
	}

	result := <-done
	if result.err == nil || result.update == nil || result.update.State != transferStateFailed {
		t.Fatalf("download result = %#v, error = %v", result.update, result.err)
	}
	if _, err := os.Stat(partPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("part file still exists: %v", err)
	}
	if acks := dc.envelopesOfType(t, protocol.FileAckType); len(acks) != 0 {
		t.Fatalf("short chunk was acknowledged: %#v", acks)
	}
}

func TestDesktopDownloadRejectsInboundOpenRequestAndCleansPart(t *testing.T) {
	destination := filepath.Join(t.TempDir(), "unexpected-open.bin")
	partPath := filepath.Join(filepath.Dir(destination), ".p2peer-"+testTransferID+".part")
	dc := newFakeTransferChannel()
	client := newTransferClient(dc)
	client.newID = func() (string, error) { return testTransferID, nil }
	done := make(chan transferCallResult, 1)

	go func() {
		update, err := client.download(context.Background(), "unexpected-open.bin", destination, nil)
		done <- transferCallResult{update: update, err: err}
	}()

	dc.waitForEnvelopeType(t, protocol.FileOpenRequestType)
	if err := client.handleText(mustEnvelope(t, protocol.FileOpenAcceptedType, testTransferID, protocol.FileOpenAcceptedPayload{
		Path:      "unexpected-open.bin",
		SizeBytes: 1,
		ChunkSize: protocol.FileChunkSize,
	})); err != nil {
		t.Fatal(err)
	}
	if err := client.handleText(mustEnvelope(t, protocol.FileOpenRequestType, testTransferID, protocol.FileOpenRequestPayload{
		Operation: protocol.FileOperationUpload,
		Path:      "other.bin",
		SizeBytes: 1,
	})); err == nil {
		t.Fatal("expected inbound file.open.request to fail")
	}

	result := <-done
	if result.err == nil || result.update == nil || result.update.State != transferStateFailed {
		t.Fatalf("download result = %#v, error = %v", result.update, result.err)
	}
	if _, err := os.Stat(partPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("part file still exists: %v", err)
	}
	errorEnvelope := dc.waitForEnvelopeType(t, protocol.FileErrorType)
	if errorEnvelope.Error == nil || errorEnvelope.Error.Code != "invalid_frame" {
		t.Fatalf("file.error envelope = %#v", errorEnvelope)
	}
}

func TestDesktopUploadRejectsAckBeforeOpenAccepted(t *testing.T) {
	source := filepath.Join(t.TempDir(), "early-ack.bin")
	if err := os.WriteFile(source, []byte("payload"), 0o644); err != nil {
		t.Fatal(err)
	}
	dc := newFakeTransferChannel()
	client := newTransferClient(dc)
	client.newID = func() (string, error) { return testTransferID, nil }
	done := make(chan transferCallResult, 1)

	go func() {
		update, err := client.upload(context.Background(), source, "early-ack.bin", nil)
		done <- transferCallResult{update: update, err: err}
	}()

	dc.waitForEnvelopeType(t, protocol.FileOpenRequestType)
	if err := client.handleText(mustEnvelope(t, protocol.FileAckType, testTransferID, protocol.FileAckPayload{
		ReceivedBytes: 1,
	})); err == nil {
		t.Fatal("expected early ack to fail")
	}
	result := <-done
	if result.err == nil || result.update == nil || result.update.State != transferStateFailed {
		t.Fatalf("upload result = %#v, error = %v", result.update, result.err)
	}
}

func TestDesktopDownloadRejectsOffsetMismatchAndRemovesPartFile(t *testing.T) {
	destination := filepath.Join(t.TempDir(), "bad.bin")
	dc := newFakeTransferChannel()
	client := newTransferClient(dc)
	client.newID = func() (string, error) { return testTransferID, nil }

	done := make(chan error, 1)
	go func() {
		_, err := client.download(context.Background(), "bad.bin", destination, nil)
		done <- err
	}()

	dc.waitForEnvelopeType(t, protocol.FileOpenRequestType)
	if err := client.handleText(mustEnvelope(t, protocol.FileOpenAcceptedType, testTransferID, protocol.FileOpenAcceptedPayload{
		Path:      "bad.bin",
		SizeBytes: int64(len("payload")),
		ChunkSize: protocol.FileChunkSize,
	})); err != nil {
		t.Fatal(err)
	}

	err := client.handleBinary(mustChunk(t, testTransferID, 1, []byte("payload")))
	if err == nil {
		t.Fatal("expected offset mismatch error")
	}
	if err := <-done; err == nil {
		t.Fatal("expected download to fail")
	}

	partPath := filepath.Join(filepath.Dir(destination), ".p2peer-"+testTransferID+".part")
	if _, err := os.Stat(partPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("part file still exists: %v", err)
	}
}

func TestDesktopDownloadRejectsChecksumMismatchAndRemovesPartFile(t *testing.T) {
	destination := filepath.Join(t.TempDir(), "checksum.bin")
	dc := newFakeTransferChannel()
	client := newTransferClient(dc)
	client.newID = func() (string, error) { return testTransferID, nil }

	data := []byte("payload")
	done := make(chan error, 1)
	go func() {
		_, err := client.download(context.Background(), "checksum.bin", destination, nil)
		done <- err
	}()

	dc.waitForEnvelopeType(t, protocol.FileOpenRequestType)
	if err := client.handleText(mustEnvelope(t, protocol.FileOpenAcceptedType, testTransferID, protocol.FileOpenAcceptedPayload{
		Path:      "checksum.bin",
		SizeBytes: int64(len(data)),
		ChunkSize: protocol.FileChunkSize,
	})); err != nil {
		t.Fatal(err)
	}
	if err := client.handleBinary(mustChunk(t, testTransferID, 0, data)); err != nil {
		t.Fatal(err)
	}
	if err := client.handleText(mustEnvelope(t, protocol.FileFinishType, testTransferID, protocol.FileFinishPayload{
		SizeBytes: int64(len(data)),
		SHA256:    strings.Repeat("0", 64),
	})); err == nil {
		t.Fatal("expected checksum mismatch error")
	}
	if err := <-done; err == nil {
		t.Fatal("expected checksum failure")
	}

	partPath := filepath.Join(filepath.Dir(destination), ".p2peer-"+testTransferID+".part")
	if _, err := os.Stat(partPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("part file still exists: %v", err)
	}
}

func TestDesktopUploadUsesRemoteACKForProgress(t *testing.T) {
	source := filepath.Join(t.TempDir(), "upload.mp4")
	data := bytes.Repeat([]byte("u"), protocol.FileChunkSize)
	if err := os.WriteFile(source, data, 0o644); err != nil {
		t.Fatal(err)
	}

	dc := newFakeTransferChannel()
	client := newTransferClient(dc)
	client.newID = func() (string, error) { return testTransferID, nil }

	updates := newTransferUpdateCollector()
	done := make(chan error, 1)
	go func() {
		_, err := client.upload(context.Background(), source, "upload.mp4", func(update TransferUpdate) {
			updates.add(update)
		})
		done <- err
	}()

	dc.waitForEnvelopeType(t, protocol.FileOpenRequestType)
	if err := client.handleText(mustEnvelope(t, protocol.FileOpenAcceptedType, testTransferID, protocol.FileOpenAcceptedPayload{
		Path:      "upload.mp4",
		SizeBytes: int64(len(data)),
		ChunkSize: protocol.FileChunkSize,
	})); err != nil {
		t.Fatal(err)
	}

	dc.waitForBinaryCount(t, 1)
	dc.waitForEnvelopeType(t, protocol.FileFinishType)
	if all := updates.all(); len(all) > 0 && all[len(all)-1].BytesDone != 0 {
		t.Fatalf("progress advanced before ack: %#v", all[len(all)-1])
	}

	if err := client.handleText(mustEnvelope(t, protocol.FileAckType, testTransferID, protocol.FileAckPayload{
		ReceivedBytes: int64(len(data)),
	})); err != nil {
		t.Fatal(err)
	}
	tr, err := client.activeTransfer(testTransferID)
	if err != nil {
		t.Fatal(err)
	}

	sum := sha256.Sum256(data)
	if err := client.handleText(mustEnvelope(t, protocol.FileCompleteType, testTransferID, protocol.FileCompletePayload{
		SizeBytes:  int64(len(data)),
		SHA256:     hex.EncodeToString(sum[:]),
		StoredPath: "/srv/p2peer/share/upload.mp4",
	})); err != nil {
		t.Fatal(err)
	}

	if err := <-done; err != nil {
		t.Fatal(err)
	}

	<-tr.notifierDone
	all := updates.all()
	assertMonotonicCompletedProgress(t, all)
	for _, update := range all {
		if update.State == transferStateCommitting {
			t.Fatalf("upload reported download-only committing state: %#v", all)
		}
	}
	if got := all[len(all)-1].SavedPath; got != "/srv/p2peer/share/upload.mp4" {
		t.Fatalf("saved path = %q", got)
	}
}

func TestDesktopUploadZeroByteFileCompletes(t *testing.T) {
	source := filepath.Join(t.TempDir(), "empty.bin")
	if err := os.WriteFile(source, nil, 0o644); err != nil {
		t.Fatal(err)
	}

	dc := newFakeTransferChannel()
	client := newTransferClient(dc)
	client.newID = func() (string, error) { return testTransferID, nil }
	updates := newTransferUpdateCollector()
	done := make(chan transferCallResult, 1)

	go func() {
		update, err := client.upload(context.Background(), source, "empty.bin", updates.add)
		done <- transferCallResult{update: update, err: err}
	}()

	dc.waitForEnvelopeType(t, protocol.FileOpenRequestType)
	if err := client.handleText(mustEnvelope(t, protocol.FileOpenAcceptedType, testTransferID, protocol.FileOpenAcceptedPayload{
		Path:      "empty.bin",
		SizeBytes: 0,
		ChunkSize: protocol.FileChunkSize,
	})); err != nil {
		t.Fatal(err)
	}

	finish := dc.waitForEnvelopeType(t, protocol.FileFinishType)
	var finishPayload protocol.FileFinishPayload
	if err := finish.DecodePayload(&finishPayload); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(nil)
	wantHash := hex.EncodeToString(sum[:])
	if finishPayload.SizeBytes != 0 || finishPayload.SHA256 != wantHash {
		t.Fatalf("finish payload = %#v", finishPayload)
	}
	if frames := dc.binaryFrames(); len(frames) != 0 {
		t.Fatalf("zero-byte upload sent %d chunks", len(frames))
	}
	tr, err := client.activeTransfer(testTransferID)
	if err != nil {
		t.Fatal(err)
	}

	if err := client.handleText(mustEnvelope(t, protocol.FileCompleteType, testTransferID, protocol.FileCompletePayload{
		SizeBytes: 0,
		SHA256:    wantHash,
	})); err != nil {
		t.Fatal(err)
	}
	result := <-done
	if result.err != nil {
		t.Fatal(result.err)
	}
	<-tr.notifierDone
	assertMonotonicCompletedProgress(t, updates.all())
}

func TestDesktopUploadMultipleChunksCompletesWithOrderedFrames(t *testing.T) {
	source := filepath.Join(t.TempDir(), "multi.bin")
	data := bytes.Repeat([]byte("m"), 2*protocol.FileChunkSize+17)
	if err := os.WriteFile(source, data, 0o644); err != nil {
		t.Fatal(err)
	}

	dc := newFakeTransferChannel()
	client := newTransferClient(dc)
	client.newID = func() (string, error) { return testTransferID, nil }
	updates := newTransferUpdateCollector()
	done := make(chan transferCallResult, 1)

	go func() {
		update, err := client.upload(context.Background(), source, "multi.bin", updates.add)
		done <- transferCallResult{update: update, err: err}
	}()

	dc.waitForEnvelopeType(t, protocol.FileOpenRequestType)
	if err := client.handleText(mustEnvelope(t, protocol.FileOpenAcceptedType, testTransferID, protocol.FileOpenAcceptedPayload{
		Path:      "multi.bin",
		SizeBytes: int64(len(data)),
		ChunkSize: protocol.FileChunkSize,
	})); err != nil {
		t.Fatal(err)
	}

	dc.waitForBinaryCount(t, 3)
	var reconstructed []byte
	var offset uint64
	for index, raw := range dc.binaryFrames() {
		frame, err := protocol.DecodeFileChunk(raw)
		if err != nil {
			t.Fatalf("DecodeFileChunk(%d) error = %v", index, err)
		}
		if frame.TransferID != testTransferID || frame.Offset != offset {
			t.Fatalf("frame %d = %#v, want offset %d", index, frame, offset)
		}
		reconstructed = append(reconstructed, frame.Data...)
		offset += uint64(len(frame.Data))
	}
	if !bytes.Equal(reconstructed, data) {
		t.Fatal("uploaded frame data mismatch")
	}
	tr, err := client.activeTransfer(testTransferID)
	if err != nil {
		t.Fatal(err)
	}

	dc.waitForEnvelopeType(t, protocol.FileFinishType)
	if err := client.handleText(mustEnvelope(t, protocol.FileAckType, testTransferID, protocol.FileAckPayload{
		ReceivedBytes: int64(len(data)),
	})); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	if err := client.handleText(mustEnvelope(t, protocol.FileCompleteType, testTransferID, protocol.FileCompletePayload{
		SizeBytes: int64(len(data)),
		SHA256:    hex.EncodeToString(sum[:]),
	})); err != nil {
		t.Fatal(err)
	}

	result := <-done
	if result.err != nil {
		t.Fatal(result.err)
	}
	<-tr.notifierDone
	assertMonotonicCompletedProgress(t, updates.all())
}

func TestDesktopUploadBackpressureBusyAndCancel(t *testing.T) {
	source := filepath.Join(t.TempDir(), "large.bin")
	data := bytes.Repeat([]byte("b"), protocol.FileBufferHighWater+protocol.FileChunkSize)
	if err := os.WriteFile(source, data, 0o644); err != nil {
		t.Fatal(err)
	}

	dc := newFakeTransferChannel()
	client := newTransferClient(dc)
	client.newID = func() (string, error) { return testTransferID, nil }

	updates := newTransferUpdateCollector()
	done := make(chan transferCallResult, 1)
	go func() {
		update, err := client.upload(context.Background(), source, "large.bin", updates.add)
		done <- transferCallResult{update: update, err: err}
	}()

	dc.waitForEnvelopeType(t, protocol.FileOpenRequestType)
	if err := client.handleText(mustEnvelope(t, protocol.FileOpenAcceptedType, testTransferID, protocol.FileOpenAcceptedPayload{
		Path:      "large.bin",
		SizeBytes: int64(len(data)),
		ChunkSize: protocol.FileChunkSize,
	})); err != nil {
		t.Fatal(err)
	}

	dc.waitForBinaryCount(t, protocol.FileBufferHighWater/protocol.FileChunkSize)
	dc.assertBinaryCountStable(t, protocol.FileBufferHighWater/protocol.FileChunkSize, 100*time.Millisecond)
	if _, err := client.download(context.Background(), "busy.bin", filepath.Join(t.TempDir(), "busy.bin"), nil); err == nil {
		t.Fatal("expected busy transfer rejection")
	}
	tr, err := client.activeTransfer(testTransferID)
	if err != nil {
		t.Fatal(err)
	}

	if err := client.cancel(testTransferID, "user_cancelled"); err != nil {
		t.Fatalf("cancel() error = %v", err)
	}
	result := <-done
	if result.err == nil {
		t.Fatal("expected cancelled upload to fail")
	}
	if result.update == nil || result.update.State != transferStateCancelled {
		t.Fatalf("terminal update = %#v", result.update)
	}
	<-tr.notifierDone
	allUpdates := updates.all()
	if got := allUpdates[len(allUpdates)-1].State; got != transferStateCancelled {
		t.Fatalf("last progress state = %q", got)
	}

	dc.waitForEnvelopeType(t, protocol.FileCancelType)
}

func TestDesktopDownloadContextCancellationRemovesPartFile(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	destination := filepath.Join(t.TempDir(), "cancel.bin")
	dc := newFakeTransferChannel()
	client := newTransferClient(dc)
	client.newID = func() (string, error) { return testTransferID, nil }

	done := make(chan error, 1)
	go func() {
		_, err := client.download(ctx, "cancel.bin", destination, nil)
		done <- err
	}()

	dc.waitForEnvelopeType(t, protocol.FileOpenRequestType)
	if err := client.handleText(mustEnvelope(t, protocol.FileOpenAcceptedType, testTransferID, protocol.FileOpenAcceptedPayload{
		Path:      "cancel.bin",
		SizeBytes: int64(len("payload")),
		ChunkSize: protocol.FileChunkSize,
	})); err != nil {
		t.Fatal(err)
	}
	if err := client.handleBinary(mustChunk(t, testTransferID, 0, []byte("payload"))); err != nil {
		t.Fatal(err)
	}

	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("download error = %v, want context canceled", err)
	}

	partPath := filepath.Join(filepath.Dir(destination), ".p2peer-"+testTransferID+".part")
	if _, err := os.Stat(partPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("part file still exists: %v", err)
	}
	dc.waitForEnvelopeType(t, protocol.FileCancelType)
}

func mustEnvelope(t *testing.T, messageType, requestID string, payload any) []byte {
	t.Helper()

	raw, err := protocol.Encode(protocol.NewEnvelope(messageType, requestID, payload))
	if err != nil {
		t.Fatalf("Encode(%s) error = %v", messageType, err)
	}
	return raw
}

func mustChunk(t *testing.T, transferID string, offset uint64, payload []byte) []byte {
	t.Helper()

	raw, err := protocol.EncodeFileChunk(transferID, offset, payload)
	if err != nil {
		t.Fatalf("EncodeFileChunk() error = %v", err)
	}
	return raw
}

type transferCallResult struct {
	update *TransferUpdate
	err    error
}

type preparedDownloadFinishRace struct {
	client      *transferClient
	dc          *fakeTransferChannel
	transfer    *desktopTransfer
	destination string
	partPath    string
	data        []byte
	finish      *protocol.Envelope
	done        <-chan transferCallResult
}

func prepareDownloadFinishRace(
	t *testing.T,
	beforePublish func(),
	progress TransferProgress,
) preparedDownloadFinishRace {
	t.Helper()

	directory := t.TempDir()
	destination := filepath.Join(directory, "race.bin")
	dc := newFakeTransferChannel()
	client := newTransferClient(dc)
	client.newID = func() (string, error) { return testTransferID, nil }
	client.beforePublish = beforePublish
	data := []byte("race payload")
	done := make(chan transferCallResult, 1)
	go func() {
		update, err := client.download(context.Background(), "race.bin", destination, progress)
		done <- transferCallResult{update: update, err: err}
	}()

	dc.waitForEnvelopeType(t, protocol.FileOpenRequestType)
	if err := client.handleText(mustEnvelope(t, protocol.FileOpenAcceptedType, testTransferID, protocol.FileOpenAcceptedPayload{
		Path:      "race.bin",
		SizeBytes: int64(len(data)),
		ChunkSize: protocol.FileChunkSize,
	})); err != nil {
		t.Fatal(err)
	}
	if err := client.handleBinary(mustChunk(t, testTransferID, 0, data)); err != nil {
		t.Fatal(err)
	}
	tr, err := client.activeTransfer(testTransferID)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	finish := protocol.NewEnvelope(protocol.FileFinishType, testTransferID, protocol.FileFinishPayload{
		SizeBytes: int64(len(data)),
		SHA256:    hex.EncodeToString(sum[:]),
	})

	return preparedDownloadFinishRace{
		client:      client,
		dc:          dc,
		transfer:    tr,
		destination: destination,
		partPath:    filepath.Join(directory, ".p2peer-"+testTransferID+".part"),
		data:        data,
		finish:      &finish,
		done:        done,
	}
}

func assertDownloadFinishRaceOutcome(
	t *testing.T,
	prepared preparedDownloadFinishRace,
	updates *transferUpdateCollector,
	wantState string,
	wantDestination bool,
	wantCompleteCount int,
) {
	t.Helper()

	select {
	case <-prepared.transfer.notifierDone:
	case <-time.After(time.Second):
		t.Fatal("notifier did not finish")
	}
	if _, err := os.Stat(prepared.partPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("part file still exists: %v", err)
	}
	got, err := os.ReadFile(prepared.destination)
	if wantDestination {
		if err != nil {
			t.Fatalf("ReadFile(destination) error = %v", err)
		}
		if !bytes.Equal(got, prepared.data) {
			t.Fatalf("destination data = %q, want %q", got, prepared.data)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unexpected destination read error = %v", err)
	}
	if completes := prepared.dc.envelopesOfType(t, protocol.FileCompleteType); len(completes) != wantCompleteCount {
		t.Fatalf("file.complete count = %d, want %d", len(completes), wantCompleteCount)
	}

	var terminalStates []string
	for _, update := range updates.all() {
		if update.State == transferStateCompleted || update.State == transferStateCancelled || update.State == transferStateFailed {
			terminalStates = append(terminalStates, update.State)
		}
	}
	if len(terminalStates) != 1 || terminalStates[0] != wantState {
		t.Fatalf("terminal states = %#v, want [%q]", terminalStates, wantState)
	}
}

func assertMonotonicCompletedProgress(t *testing.T, updates []TransferUpdate) {
	t.Helper()

	if len(updates) == 0 {
		t.Fatal("expected transfer updates")
	}
	var last float64
	for _, update := range updates {
		if update.Progress < last {
			t.Fatalf("progress regressed from %f to %f", last, update.Progress)
		}
		if update.Progress < 0 || update.Progress > 100 {
			t.Fatalf("progress out of range: %f", update.Progress)
		}
		last = update.Progress
	}
	if got := updates[len(updates)-1].State; got != "completed" {
		t.Fatalf("final state = %q", got)
	}
	if got := updates[len(updates)-1].Progress; got != 100 {
		t.Fatalf("final progress = %f", got)
	}
}

func assertSingleTerminalUpdate(t *testing.T, updates []TransferUpdate, wantState string) {
	t.Helper()

	var terminal []TransferUpdate
	for _, update := range updates {
		if update.State == transferStateCompleted || update.State == transferStateCancelled || update.State == transferStateFailed {
			terminal = append(terminal, update)
		}
	}
	if len(terminal) != 1 || terminal[0].State != wantState {
		t.Fatalf("terminal updates = %#v, want one %q", terminal, wantState)
	}
}

type fakeTransferChannel struct {
	mu                 sync.Mutex
	texts              []string
	binaries           [][]byte
	events             chan struct{}
	buffered           uint64
	lowThreshold       uint64
	onLow              func()
	textFailures       map[string]error
	textBlocks         map[string]fakeTextBlock
	textAttemptsByType map[string]int
	binaryBlock        fakeBinaryBlock
}

type fakeTextBlock struct {
	entered chan<- struct{}
	release <-chan struct{}
}

type fakeBinaryBlock struct {
	entered chan<- struct{}
	release <-chan struct{}
}

func newFakeTransferChannel() *fakeTransferChannel {
	return &fakeTransferChannel{
		events:             make(chan struct{}, 128),
		textFailures:       make(map[string]error),
		textBlocks:         make(map[string]fakeTextBlock),
		textAttemptsByType: make(map[string]int),
	}
}

func (f *fakeTransferChannel) assertBinaryCountStable(t *testing.T, want int, window time.Duration) {
	t.Helper()

	time.Sleep(window)
	f.mu.Lock()
	defer f.mu.Unlock()
	if got := len(f.binaries); got != want {
		t.Fatalf("binary count = %d, want stable at %d", got, want)
	}
}

func (f *fakeTransferChannel) Send(data []byte) error {
	f.mu.Lock()
	block := f.binaryBlock
	f.mu.Unlock()
	if block.entered != nil {
		select {
		case block.entered <- struct{}{}:
		default:
		}
		<-block.release
	}
	f.mu.Lock()
	frame := append([]byte(nil), data...)
	f.binaries = append(f.binaries, frame)
	f.buffered += uint64(len(data))
	f.notifyLocked()
	f.mu.Unlock()
	return nil
}

func (f *fakeTransferChannel) blockBinary(entered chan<- struct{}, release <-chan struct{}) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.binaryBlock = fakeBinaryBlock{entered: entered, release: release}
}

func (f *fakeTransferChannel) SendText(data string) error {
	messageType := envelopeType(data)
	f.mu.Lock()
	f.textAttemptsByType[messageType]++
	block := f.textBlocks[messageType]
	failure := f.textFailures[messageType]
	f.mu.Unlock()

	if block.entered != nil {
		select {
		case block.entered <- struct{}{}:
		default:
		}
		<-block.release
	}
	if failure != nil {
		return failure
	}

	f.mu.Lock()
	f.texts = append(f.texts, data)
	f.notifyLocked()
	f.mu.Unlock()
	return nil
}

func (f *fakeTransferChannel) blockTextType(messageType string, entered chan<- struct{}, release <-chan struct{}) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.textBlocks[messageType] = fakeTextBlock{entered: entered, release: release}
}

func (f *fakeTransferChannel) failTextType(messageType string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.textFailures[messageType] = err
}

func (f *fakeTransferChannel) textAttempts(messageType string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.textAttemptsByType[messageType]
}

func envelopeType(raw string) string {
	msg, err := protocol.Decode([]byte(raw))
	if err != nil {
		return ""
	}
	return msg.Type
}

func (f *fakeTransferChannel) BufferedAmount() uint64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.buffered
}

func (f *fakeTransferChannel) SetBufferedAmountLowThreshold(threshold uint64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lowThreshold = threshold
}

func (f *fakeTransferChannel) OnBufferedAmountLow(fn func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.onLow = fn
}

func (f *fakeTransferChannel) waitForEnvelopeType(t *testing.T, messageType string) protocol.Envelope {
	t.Helper()

	deadline := time.After(2 * time.Second)
	for {
		if envelope, ok := f.findEnvelopeLocked(t, messageType); ok {
			return envelope
		}

		select {
		case <-deadline:
			t.Fatalf("timed out waiting for %s", messageType)
		case <-f.events:
		}
	}
}

func (f *fakeTransferChannel) envelopesOfType(t *testing.T, messageType string) []protocol.Envelope {
	t.Helper()

	f.mu.Lock()
	texts := append([]string(nil), f.texts...)
	f.mu.Unlock()

	var out []protocol.Envelope
	for _, raw := range texts {
		msg, err := protocol.Decode([]byte(raw))
		if err != nil {
			t.Fatalf("Decode() error = %v", err)
		}
		if msg.Type == messageType {
			out = append(out, *msg)
		}
	}
	return out
}

func (f *fakeTransferChannel) waitForBinaryCount(t *testing.T, count int) {
	t.Helper()

	deadline := time.After(2 * time.Second)
	for {
		f.mu.Lock()
		got := len(f.binaries)
		f.mu.Unlock()
		if got >= count {
			return
		}

		select {
		case <-deadline:
			t.Fatalf("timed out waiting for %d binary frames, got %d", count, got)
		case <-f.events:
		}
	}
}

func (f *fakeTransferChannel) binaryFrames() [][]byte {
	f.mu.Lock()
	defer f.mu.Unlock()

	frames := make([][]byte, len(f.binaries))
	for index, frame := range f.binaries {
		frames[index] = append([]byte(nil), frame...)
	}
	return frames
}

func (f *fakeTransferChannel) setBufferedAmount(next uint64) {
	f.mu.Lock()
	f.buffered = next
	threshold := f.lowThreshold
	onLow := f.onLow
	f.mu.Unlock()

	if next <= threshold && onLow != nil {
		onLow()
	}
}

func (f *fakeTransferChannel) findEnvelopeLocked(t *testing.T, messageType string) (protocol.Envelope, bool) {
	t.Helper()

	f.mu.Lock()
	texts := append([]string(nil), f.texts...)
	f.mu.Unlock()

	for _, raw := range texts {
		msg, err := protocol.Decode([]byte(raw))
		if err != nil {
			t.Fatalf("Decode() error = %v", err)
		}
		if msg.Type == messageType {
			return *msg, true
		}
	}
	return protocol.Envelope{}, false
}

func (f *fakeTransferChannel) notifyLocked() {
	select {
	case f.events <- struct{}{}:
	default:
	}
}

type transferUpdateCollector struct {
	mu      sync.Mutex
	updates []TransferUpdate
}

func newTransferUpdateCollector() *transferUpdateCollector {
	return &transferUpdateCollector{}
}

func (c *transferUpdateCollector) add(update TransferUpdate) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.updates = append(c.updates, update)
}

func (c *transferUpdateCollector) all() []TransferUpdate {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]TransferUpdate, len(c.updates))
	copy(out, c.updates)
	return out
}
