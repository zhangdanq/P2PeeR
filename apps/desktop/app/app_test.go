package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
	"github.com/zth/p2peer/apps/shared/protocol"
)

type fakeControlPlane struct {
	nodes             []Node
	lastConnectNodeID string
	loginCalls        int
	nodesCalls        int
	connectNodeCalls  int
}

type memoryCredentialStore struct {
	credentials SavedCredentials
	deletes     int
}

func (s *memoryCredentialStore) Load(context.Context) (SavedCredentials, error) {
	if !s.credentials.Remember {
		return SavedCredentials{}, errCredentialsNotFound
	}
	return s.credentials, nil
}

func (s *memoryCredentialStore) Save(_ context.Context, credentials SavedCredentials) error {
	s.credentials = credentials
	return nil
}

func (s *memoryCredentialStore) Delete(context.Context) error {
	s.deletes++
	s.credentials = SavedCredentials{}
	return nil
}

func (f *fakeControlPlane) Login(_ context.Context, username, password string) (string, error) {
	f.loginCalls++
	if username == "" || password == "" {
		return "", errUnauthenticated
	}
	return "token-1", nil
}

func (f *fakeControlPlane) Nodes(_ context.Context, token string) ([]Node, error) {
	f.nodesCalls++
	if token == "" {
		return nil, errUnauthenticated
	}
	return f.nodes, nil
}

func (f *fakeControlPlane) ConnectNode(_ context.Context, token, nodeID string) (*ConnectResult, error) {
	f.connectNodeCalls++
	if token == "" {
		return nil, errUnauthenticated
	}
	f.lastConnectNodeID = nodeID
	return &ConnectResult{
		NodeID:  nodeID,
		Status:  "pending",
		Message: "placeholder signaling offer sent",
	}, nil
}

type fakeWebRTCSession struct {
	mu sync.Mutex

	startResult  *ConnectResult
	catalogItems []protocol.CatalogItem
	state        string
	startNodeID  string
	requestPath  string

	startCalls       int
	requestCalls     []catalogCall
	startHasDeadline bool
	startDeadline    time.Time

	uploadCalls          int
	uploadLocalPath      string
	uploadRemoteName     string
	uploadResult         *TransferUpdate
	uploadErr            error
	uploadProgress       []TransferUpdate
	uploadCtxHasDeadline bool
	uploadCtxDeadline    time.Time

	downloadCalls          int
	downloadRemotePath     string
	downloadDestination    string
	downloadResult         *TransferUpdate
	downloadErr            error
	downloadProgress       []TransferUpdate
	downloadCtxHasDeadline bool
	downloadCtxDeadline    time.Time

	cancelCalls      int
	cancelTransferID string
	cancelErr        error

	sshStartCalls int
	sshUsername   string
	sshResult     *SSHTunnelInfo
	sshErr        error
	sshUpdates    []SSHTunnelInfo
	sshStopCalls  int
	sshStopErr    error
	closeCalls    int
	closeErr      error
}

type catalogCall struct {
	path        string
	hasDeadline bool
	deadline    time.Time
}

type fakeRuntime struct {
	mu sync.Mutex

	openPath  string
	openErr   error
	openOpts  wailsruntime.OpenDialogOptions
	openCalls int

	savePath  string
	saveErr   error
	saveOpts  wailsruntime.SaveDialogOptions
	saveCalls int

	events []emittedEvent
}

type emittedEvent struct {
	name string
	data []any
}

func (f *fakeWebRTCSession) StartSession(ctx context.Context, _ string, nodeID string) (*ConnectResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.startCalls++
	f.startNodeID = nodeID
	f.startDeadline, f.startHasDeadline = ctx.Deadline()
	return f.startResult, nil
}

func (f *fakeWebRTCSession) RequestCatalog(ctx context.Context, path string) ([]protocol.CatalogItem, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requestPath = path
	call := catalogCall{path: path}
	call.deadline, call.hasDeadline = ctx.Deadline()
	f.requestCalls = append(f.requestCalls, call)
	return f.catalogItems, nil
}

func (f *fakeWebRTCSession) State() string {
	return f.state
}

func (f *fakeWebRTCSession) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closeCalls++
	return f.closeErr
}

func (f *fakeWebRTCSession) UploadFile(ctx context.Context, localPath, remoteName string, progress TransferProgress) (*TransferUpdate, error) {
	f.mu.Lock()
	f.uploadCalls++
	f.uploadLocalPath = localPath
	f.uploadRemoteName = remoteName
	f.uploadCtxDeadline, f.uploadCtxHasDeadline = ctx.Deadline()
	updates := append([]TransferUpdate(nil), f.uploadProgress...)
	result := f.uploadResult
	err := f.uploadErr
	f.mu.Unlock()

	for _, update := range updates {
		if progress != nil {
			progress(update)
		}
	}
	return result, err
}

func (f *fakeWebRTCSession) DownloadFile(ctx context.Context, remotePath, destination string, progress TransferProgress) (*TransferUpdate, error) {
	f.mu.Lock()
	f.downloadCalls++
	f.downloadRemotePath = remotePath
	f.downloadDestination = destination
	f.downloadCtxDeadline, f.downloadCtxHasDeadline = ctx.Deadline()
	updates := append([]TransferUpdate(nil), f.downloadProgress...)
	result := f.downloadResult
	err := f.downloadErr
	f.mu.Unlock()

	for _, update := range updates {
		if progress != nil {
			progress(update)
		}
	}
	return result, err
}

func (f *fakeWebRTCSession) CancelTransfer(transferID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cancelCalls++
	f.cancelTransferID = transferID
	return f.cancelErr
}

func (f *fakeWebRTCSession) StartSSHTunnel(_ context.Context, username string, progress SSHProgress) (*SSHTunnelInfo, error) {
	f.mu.Lock()
	f.sshStartCalls++
	f.sshUsername = username
	updates := append([]SSHTunnelInfo(nil), f.sshUpdates...)
	result := f.sshResult
	err := f.sshErr
	f.mu.Unlock()
	for _, update := range updates {
		if progress != nil {
			progress(update)
		}
	}
	return result, err
}

func (f *fakeWebRTCSession) StopSSHTunnel() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sshStopCalls++
	return f.sshStopErr
}

func (r *fakeRuntime) openFileDialog(_ context.Context, opts wailsruntime.OpenDialogOptions) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.openCalls++
	r.openOpts = opts
	return r.openPath, r.openErr
}

func (r *fakeRuntime) saveFileDialog(_ context.Context, opts wailsruntime.SaveDialogOptions) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.saveCalls++
	r.saveOpts = opts
	return r.savePath, r.saveErr
}

func (r *fakeRuntime) eventsEmit(_ context.Context, name string, data ...any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, emittedEvent{name: name, data: append([]any(nil), data...)})
}

func TestApp_LoginThenLoadNodes(t *testing.T) {
	client := &fakeControlPlane{
		nodes: []Node{{ID: "node-dev-001", Name: "home-node-dev", Status: "online"}},
	}
	a := New(client)

	loginResult, err := a.Login("alice", "passw0rd")
	if err != nil {
		t.Fatalf("Login() error = %v", err)
	}
	if loginResult.Token == "" {
		t.Fatal("expected non-empty token")
	}

	nodes, err := a.Nodes()
	if err != nil {
		t.Fatalf("Nodes() error = %v", err)
	}
	if len(nodes) != 1 {
		t.Fatalf("len(nodes) = %d", len(nodes))
	}
	if nodes[0].ID != "node-dev-001" {
		t.Fatalf("node id = %s", nodes[0].ID)
	}
	if client.loginCalls != 1 {
		t.Fatalf("login calls = %d", client.loginCalls)
	}
	if client.nodesCalls != 1 {
		t.Fatalf("nodes calls = %d", client.nodesCalls)
	}
}

func TestApp_LoginWithOptionsSavesAndClearsCredentials(t *testing.T) {
	store := &memoryCredentialStore{}
	a := New(&fakeControlPlane{}, WithCredentialStore(store))

	if _, err := a.LoginWithOptions("p2peer", "secret", true); err != nil {
		t.Fatalf("LoginWithOptions() error = %v", err)
	}
	saved, err := a.SavedCredentials()
	if err != nil {
		t.Fatalf("SavedCredentials() error = %v", err)
	}
	if saved.Username != "p2peer" || saved.Password != "secret" || !saved.Remember {
		t.Fatalf("saved credentials = %#v", saved)
	}

	if _, err := a.LoginWithOptions("p2peer", "secret", false); err != nil {
		t.Fatalf("LoginWithOptions() without remember error = %v", err)
	}
	saved, err = a.SavedCredentials()
	if err != nil {
		t.Fatalf("SavedCredentials() after clear error = %v", err)
	}
	if saved.Remember || saved.Username != "" || store.deletes != 1 {
		t.Fatalf("credentials after clear = %#v, deletes=%d", saved, store.deletes)
	}
}

func TestApp_ConnectNodeLoadsRealCatalogAfterSessionStarts(t *testing.T) {
	client := &fakeControlPlane{}
	session := &fakeWebRTCSession{
		startResult: &ConnectResult{
			NodeID:  "node-dev-001",
			Status:  connectionStateAwaitingAnswer,
			Message: "real webrtc offer sent; awaiting answer",
		},
		catalogItems: []protocol.CatalogItem{
			{
				MediaID:   "movie-001",
				Name:      "movie.mp4",
				Path:      "/movie.mp4",
				Kind:      "video",
				Container: "mp4",
				Playable:  true,
			},
		},
		state: connectionStateCatalogReady,
	}
	a := New(
		client,
		WithWebRTCFactory(func() WebRTCSessionStarter {
			return session
		}),
	)

	if _, err := a.Login("alice", "passw0rd"); err != nil {
		t.Fatalf("Login() error = %v", err)
	}

	result, err := a.ConnectNode("node-dev-001")
	if err != nil {
		t.Fatalf("ConnectNode() error = %v", err)
	}
	if result.NodeID != "node-dev-001" {
		t.Fatalf("node id = %s", result.NodeID)
	}
	if result.Status != connectionStateCatalogReady {
		t.Fatalf("status = %s", result.Status)
	}
	if session.startNodeID != "node-dev-001" {
		t.Fatalf("start node id = %s", session.startNodeID)
	}
	if !session.startHasDeadline {
		t.Fatal("expected connection attempt deadline")
	}
	assertApproxDuration(t, time.Until(session.startDeadline), connectRequestTimeout)
	if session.requestPath != "/" {
		t.Fatalf("request path = %s", session.requestPath)
	}
	if len(result.CatalogItems) != 1 {
		t.Fatalf("len(result.CatalogItems) = %d", len(result.CatalogItems))
	}
	if result.CatalogItems[0].MediaID != "movie-001" {
		t.Fatalf("media id = %s", result.CatalogItems[0].MediaID)
	}
	if client.lastConnectNodeID != "" {
		t.Fatalf("expected legacy control-plane ConnectNode to stay unused, got %s", client.lastConnectNodeID)
	}
	if client.connectNodeCalls != 0 {
		t.Fatalf("connect calls = %d", client.connectNodeCalls)
	}
	if result.Message == "" {
		t.Fatal("expected catalog ready message")
	}
}

func TestApp_ConnectNodeClosesPreviousSessionAndShutdownClosesCurrent(t *testing.T) {
	first := &fakeWebRTCSession{
		startResult: &ConnectResult{NodeID: "node-1", Status: connectionStateAwaitingAnswer},
		state:       connectionStateCatalogReady,
	}
	second := &fakeWebRTCSession{
		startResult: &ConnectResult{NodeID: "node-2", Status: connectionStateAwaitingAnswer},
		state:       connectionStateCatalogReady,
	}
	sessions := []*fakeWebRTCSession{first, second}
	factoryCall := 0
	a := New(
		&fakeControlPlane{},
		WithWebRTCFactory(func() WebRTCSessionStarter {
			session := sessions[factoryCall]
			factoryCall++
			return session
		}),
	)
	if _, err := a.Login("alice", "passw0rd"); err != nil {
		t.Fatalf("Login() error = %v", err)
	}
	if _, err := a.ConnectNode("node-1"); err != nil {
		t.Fatalf("first ConnectNode() error = %v", err)
	}
	if _, err := a.ConnectNode("node-2"); err != nil {
		t.Fatalf("second ConnectNode() error = %v", err)
	}
	if first.closeCalls != 1 {
		t.Fatalf("first session close calls = %d", first.closeCalls)
	}
	if second.closeCalls != 0 {
		t.Fatalf("second session closed before shutdown: %d", second.closeCalls)
	}

	a.Shutdown(context.Background())
	if second.closeCalls != 1 {
		t.Fatalf("current session close calls after shutdown = %d", second.closeCalls)
	}
}

func TestHTTPControlPlaneClientsUseUniquePeerIDs(t *testing.T) {
	first := NewHTTPControlPlaneClient("http://127.0.0.1:18080")
	second := NewHTTPControlPlaneClient("http://127.0.0.1:18080")
	if first.SignalPeerID() == "" || second.SignalPeerID() == "" {
		t.Fatal("expected non-empty peer ids")
	}
	if first.SignalPeerID() == second.SignalPeerID() {
		t.Fatalf("desktop instances reused peer id %q", first.SignalPeerID())
	}
}

func TestApp_NodesRequiresLogin(t *testing.T) {
	a := New(&fakeControlPlane{})

	if _, err := a.Nodes(); err == nil {
		t.Fatal("expected Nodes() to require login")
	}
}

func TestApp_UploadFileUsesDialogBasenameAndEmitsTransferEvents(t *testing.T) {
	client := &fakeControlPlane{}
	session := &fakeWebRTCSession{
		startResult: &ConnectResult{
			NodeID:  "node-dev-001",
			Status:  connectionStateAwaitingAnswer,
			Message: "real webrtc offer sent; awaiting answer",
		},
		state: connectionStateCatalogReady,
		uploadProgress: []TransferUpdate{
			{ID: "tr-1", State: transferStateOpening, Name: "video.mp4"},
			{ID: "tr-1", State: transferStateCompleted, Name: "video.mp4", Progress: 100},
		},
		uploadResult: &TransferUpdate{ID: "tr-1", State: transferStateCompleted, Name: "video.mp4", Progress: 100},
	}
	rt := &fakeRuntime{}
	source := filepath.Join(t.TempDir(), "nested", "video.mp4")
	if err := os.MkdirAll(filepath.Dir(source), 0o755); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}
	if err := os.WriteFile(source, []byte("video"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	rt.openPath = source

	a := New(
		client,
		WithWebRTCFactory(func() WebRTCSessionStarter { return session }),
		WithOpenFileDialog(rt.openFileDialog),
		WithEventsEmit(rt.eventsEmit),
	)
	mustLoginAndConnect(t, a)

	result, err := a.UploadFile()
	if err != nil {
		t.Fatalf("UploadFile() error = %v", err)
	}
	if result == nil || result.ID != "tr-1" {
		t.Fatalf("UploadFile() result = %#v", result)
	}
	if session.uploadCalls != 1 {
		t.Fatalf("upload calls = %d", session.uploadCalls)
	}
	if session.uploadLocalPath != source {
		t.Fatalf("upload local path = %s", session.uploadLocalPath)
	}
	if session.uploadRemoteName != filepath.Base(source) {
		t.Fatalf("upload remote name = %s", session.uploadRemoteName)
	}
	if !session.uploadCtxHasDeadline {
		t.Fatal("expected upload context deadline")
	}
	assertApproxDuration(t, time.Until(session.uploadCtxDeadline), 30*time.Minute)
	if rt.openCalls != 1 {
		t.Fatalf("open dialog calls = %d", rt.openCalls)
	}
	if len(rt.events) != 2 {
		t.Fatalf("len(events) = %d", len(rt.events))
	}
	for i, event := range rt.events {
		if event.name != transferUpdateEventName {
			t.Fatalf("event[%d].name = %s", i, event.name)
		}
		if len(event.data) != 1 {
			t.Fatalf("len(event[%d].data) = %d", i, len(event.data))
		}
		update, ok := event.data[0].(TransferUpdate)
		if !ok {
			t.Fatalf("event[%d].data[0] type = %T", i, event.data[0])
		}
		if update.ID != "tr-1" {
			t.Fatalf("event[%d] id = %s", i, update.ID)
		}
	}
}

func TestApp_UploadFileDialogCancelDoesNotStartTransfer(t *testing.T) {
	session := &fakeWebRTCSession{
		startResult: &ConnectResult{
			NodeID:  "node-dev-001",
			Status:  connectionStateAwaitingAnswer,
			Message: "real webrtc offer sent; awaiting answer",
		},
		state: connectionStateCatalogReady,
	}
	rt := &fakeRuntime{}
	a := New(
		&fakeControlPlane{},
		WithWebRTCFactory(func() WebRTCSessionStarter { return session }),
		WithOpenFileDialog(rt.openFileDialog),
	)
	mustLoginAndConnect(t, a)

	result, err := a.UploadFile()
	if !errors.Is(err, ErrDialogCancelled) {
		t.Fatalf("UploadFile() error = %v, want %v", err, ErrDialogCancelled)
	}
	if result != nil {
		t.Fatalf("UploadFile() result = %#v", result)
	}
	if session.uploadCalls != 0 {
		t.Fatalf("upload calls = %d", session.uploadCalls)
	}
}

func TestApp_UploadFileRequiresActiveSession(t *testing.T) {
	rt := &fakeRuntime{openPath: "/tmp/file.bin"}
	a := New(
		&fakeControlPlane{},
		WithOpenFileDialog(rt.openFileDialog),
	)

	if _, err := a.UploadFile(); err == nil || !strings.Contains(err.Error(), "session") {
		t.Fatalf("UploadFile() error = %v", err)
	}
	if rt.openCalls != 0 {
		t.Fatalf("open dialog calls = %d", rt.openCalls)
	}
}

func TestApp_TransferAPIsRequireActiveSession(t *testing.T) {
	rt := &fakeRuntime{openPath: "/tmp/file.bin", savePath: "/tmp/save.bin"}
	a := New(
		&fakeControlPlane{},
		WithOpenFileDialog(rt.openFileDialog),
		WithSaveFileDialog(rt.saveFileDialog),
	)

	cases := []struct {
		name string
		run  func() error
	}{
		{
			name: "upload",
			run: func() error {
				_, err := a.UploadFile()
				return err
			},
		},
		{
			name: "download",
			run: func() error {
				_, err := a.DownloadFile("remote.bin", "local.bin")
				return err
			},
		},
		{
			name: "cancel",
			run: func() error {
				return a.CancelTransfer("tr-1")
			},
		},
		{
			name: "refresh",
			run: func() error {
				_, err := a.RefreshCatalog()
				return err
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.run(); !errors.Is(err, errNoActiveSession) {
				t.Fatalf("error = %v, want %v", err, errNoActiveSession)
			}
		})
	}
	if rt.openCalls != 0 {
		t.Fatalf("open dialog calls = %d", rt.openCalls)
	}
	if rt.saveCalls != 0 {
		t.Fatalf("save dialog calls = %d", rt.saveCalls)
	}
}

func TestApp_DownloadFileUsesSaveDialogAndEmitsTransferEvents(t *testing.T) {
	session := &fakeWebRTCSession{
		startResult: &ConnectResult{
			NodeID:  "node-dev-001",
			Status:  connectionStateAwaitingAnswer,
			Message: "real webrtc offer sent; awaiting answer",
		},
		state: connectionStateCatalogReady,
		downloadProgress: []TransferUpdate{
			{ID: "tr-2", State: transferStateOpening, Name: "movie.mp4"},
			{ID: "tr-2", State: transferStateCompleted, Name: "movie.mp4", Progress: 100},
		},
		downloadResult: &TransferUpdate{ID: "tr-2", State: transferStateCompleted, Name: "movie.mp4", Progress: 100},
	}
	rt := &fakeRuntime{savePath: filepath.Join(t.TempDir(), "movie.mp4")}
	a := New(
		&fakeControlPlane{},
		WithWebRTCFactory(func() WebRTCSessionStarter { return session }),
		WithSaveFileDialog(rt.saveFileDialog),
		WithEventsEmit(rt.eventsEmit),
	)
	mustLoginAndConnect(t, a)

	result, err := a.DownloadFile("folder/original.mp4", "friendly-name.mp4")
	if err != nil {
		t.Fatalf("DownloadFile() error = %v", err)
	}
	if result == nil || result.ID != "tr-2" {
		t.Fatalf("DownloadFile() result = %#v", result)
	}
	if session.downloadCalls != 1 {
		t.Fatalf("download calls = %d", session.downloadCalls)
	}
	if session.downloadRemotePath != "folder/original.mp4" {
		t.Fatalf("download remote path = %s", session.downloadRemotePath)
	}
	if session.downloadDestination != rt.savePath {
		t.Fatalf("download destination = %s", session.downloadDestination)
	}
	if !session.downloadCtxHasDeadline {
		t.Fatal("expected download context deadline")
	}
	assertApproxDuration(t, time.Until(session.downloadCtxDeadline), 30*time.Minute)
	if rt.saveCalls != 1 {
		t.Fatalf("save dialog calls = %d", rt.saveCalls)
	}
	if rt.saveOpts.DefaultFilename != "friendly-name.mp4" {
		t.Fatalf("save dialog default filename = %s", rt.saveOpts.DefaultFilename)
	}
	if len(rt.events) != 2 {
		t.Fatalf("len(events) = %d", len(rt.events))
	}
}

func TestApp_DownloadFileRejectsEmptyRemotePath(t *testing.T) {
	rt := &fakeRuntime{savePath: filepath.Join(t.TempDir(), "movie.mp4")}
	session := &fakeWebRTCSession{}
	a := New(
		&fakeControlPlane{},
		WithWebRTCFactory(func() WebRTCSessionStarter { return session }),
		WithSaveFileDialog(rt.saveFileDialog),
	)
	a.setCurrentSession(session)

	if _, err := a.DownloadFile("", "movie.mp4"); err == nil {
		t.Fatal("expected DownloadFile() to reject empty remote path")
	}
	if rt.saveCalls != 0 {
		t.Fatalf("save dialog calls = %d", rt.saveCalls)
	}
	if session.downloadCalls != 0 {
		t.Fatalf("download calls = %d", session.downloadCalls)
	}
}

func TestApp_DownloadFileDialogCancelDoesNotStartTransfer(t *testing.T) {
	session := &fakeWebRTCSession{
		startResult: &ConnectResult{
			NodeID:  "node-dev-001",
			Status:  connectionStateAwaitingAnswer,
			Message: "real webrtc offer sent; awaiting answer",
		},
		state: connectionStateCatalogReady,
	}
	rt := &fakeRuntime{}
	a := New(
		&fakeControlPlane{},
		WithWebRTCFactory(func() WebRTCSessionStarter { return session }),
		WithSaveFileDialog(rt.saveFileDialog),
	)
	mustLoginAndConnect(t, a)

	result, err := a.DownloadFile("/remote/library/movie.mp4", "movie.mp4")
	if !errors.Is(err, ErrDialogCancelled) {
		t.Fatalf("DownloadFile() error = %v, want %v", err, ErrDialogCancelled)
	}
	if result != nil {
		t.Fatalf("DownloadFile() result = %#v", result)
	}
	if session.downloadCalls != 0 {
		t.Fatalf("download calls = %d", session.downloadCalls)
	}
}

func TestApp_CancelTransferDelegatesToSession(t *testing.T) {
	session := &fakeWebRTCSession{}
	a := New(&fakeControlPlane{})
	a.setCurrentSession(session)

	if err := a.CancelTransfer("tr-9"); err != nil {
		t.Fatalf("CancelTransfer() error = %v", err)
	}
	if session.cancelCalls != 1 {
		t.Fatalf("cancel calls = %d", session.cancelCalls)
	}
	if session.cancelTransferID != "tr-9" {
		t.Fatalf("cancel transfer id = %s", session.cancelTransferID)
	}
}

func TestApp_RefreshCatalogUsesCurrentSessionAndTimeout(t *testing.T) {
	session := &fakeWebRTCSession{
		startResult: &ConnectResult{
			NodeID:  "node-dev-001",
			Status:  connectionStateAwaitingAnswer,
			Message: "real webrtc offer sent; awaiting answer",
		},
		state: connectionStateCatalogReady,
		catalogItems: []protocol.CatalogItem{
			{MediaID: "movie-001", Name: "movie.mp4", Path: "/movie.mp4", Playable: true},
		},
	}
	factoryCalls := 0
	a := New(
		&fakeControlPlane{},
		WithWebRTCFactory(func() WebRTCSessionStarter {
			factoryCalls++
			return session
		}),
	)
	mustLoginAndConnect(t, a)

	items, err := a.RefreshCatalog()
	if err != nil {
		t.Fatalf("RefreshCatalog() error = %v", err)
	}
	if len(items) != 1 || items[0].MediaID != "movie-001" {
		t.Fatalf("RefreshCatalog() items = %#v", items)
	}
	if factoryCalls != 1 {
		t.Fatalf("factory calls = %d", factoryCalls)
	}
	if len(session.requestCalls) != 2 {
		t.Fatalf("request call count = %d", len(session.requestCalls))
	}
	last := session.requestCalls[1]
	if last.path != "/" {
		t.Fatalf("refresh request path = %s", last.path)
	}
	if !last.hasDeadline {
		t.Fatal("expected refresh catalog deadline")
	}
	assertApproxDuration(t, time.Until(last.deadline), 10*time.Second)
}

func TestApp_CurrentSessionConcurrentAccessIsRaceSafe(t *testing.T) {
	a := New(&fakeControlPlane{})
	sessions := []*fakeWebRTCSession{
		{state: connectionStateConnected},
		{state: connectionStateCatalogReady},
	}

	const readers = 12
	const iterations = 200
	var wg sync.WaitGroup
	wg.Add(readers + 1)

	for i := 0; i < readers; i++ {
		go func() {
			defer wg.Done()
			for j := 0; j < iterations; j++ {
				_, _ = a.currentSession()
			}
		}()
	}

	go func() {
		defer wg.Done()
		for j := 0; j < iterations; j++ {
			a.setCurrentSession(sessions[j%len(sessions)])
		}
	}()

	wg.Wait()
}

func TestApp_StartSSHTunnelDelegatesAndEmitsUpdates(t *testing.T) {
	session := &fakeWebRTCSession{
		sshUpdates: []SSHTunnelInfo{
			{State: sshTunnelStateListening, Host: "127.0.0.1", Port: 22001, Username: "z"},
			{State: sshTunnelStateConnected, Host: "127.0.0.1", Port: 22001, Username: "z"},
		},
		sshResult: &SSHTunnelInfo{
			State:    sshTunnelStateListening,
			Host:     "127.0.0.1",
			Port:     22001,
			Username: "z",
			Command:  "ssh -p 22001 z@127.0.0.1",
		},
	}
	runtime := &fakeRuntime{}
	a := New(&fakeControlPlane{}, WithEventsEmit(runtime.eventsEmit))
	a.setCurrentSession(session)

	result, err := a.StartSSHTunnel("z")
	if err != nil {
		t.Fatalf("StartSSHTunnel() error = %v", err)
	}
	if result == nil || result.Port != 22001 {
		t.Fatalf("StartSSHTunnel() result = %#v", result)
	}
	if session.sshStartCalls != 1 || session.sshUsername != "z" {
		t.Fatalf("SSH start calls=%d username=%q", session.sshStartCalls, session.sshUsername)
	}
	if len(runtime.events) != 2 {
		t.Fatalf("SSH events = %#v", runtime.events)
	}
	for _, event := range runtime.events {
		if event.name != sshTunnelUpdateEventName {
			t.Fatalf("event name = %q", event.name)
		}
	}
}

func TestApp_StopSSHTunnelDelegates(t *testing.T) {
	session := &fakeWebRTCSession{}
	a := New(&fakeControlPlane{})
	a.setCurrentSession(session)
	if err := a.StopSSHTunnel(); err != nil {
		t.Fatalf("StopSSHTunnel() error = %v", err)
	}
	if session.sshStopCalls != 1 {
		t.Fatalf("SSH stop calls = %d", session.sshStopCalls)
	}
}

func mustLoginAndConnect(t *testing.T, a *App) {
	t.Helper()
	if _, err := a.Login("alice", "passw0rd"); err != nil {
		t.Fatalf("Login() error = %v", err)
	}
	if _, err := a.ConnectNode("node-dev-001"); err != nil {
		t.Fatalf("ConnectNode() error = %v", err)
	}
}

func assertApproxDuration(t *testing.T, got, want time.Duration) {
	t.Helper()
	const tolerance = 3 * time.Second
	if got < want-tolerance || got > want+tolerance {
		t.Fatalf("duration = %s, want about %s", got, want)
	}
}
