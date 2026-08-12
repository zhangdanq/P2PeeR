package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
	"github.com/zth/p2peer/apps/shared/protocol"
	"github.com/zth/p2peer/apps/shared/webrtcconfig"
)

const (
	connectRequestTimeout    = 20 * time.Second
	catalogRequestTimeout    = 10 * time.Second
	transferRequestTimeout   = 30 * time.Minute
	transferUpdateEventName  = "transfer:update"
	sshTunnelUpdateEventName = "ssh:tunnel:update"
)

var (
	errUnauthenticated = errors.New("not logged in")
	errNoActiveSession = errors.New("webrtc session is not ready")
	ErrDialogCancelled = errors.New("dialog cancelled")
)

type Node struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Runtime string `json:"runtime"`
	Status  string `json:"status"`
}

type LoginResult struct {
	Token string `json:"token"`
}

type ConnectResult struct {
	NodeID       string                 `json:"node_id"`
	Status       string                 `json:"status"`
	Message      string                 `json:"message"`
	CatalogItems []protocol.CatalogItem `json:"catalog_items"`
}

type AppOption func(*App)

type ControlPlaneClient interface {
	Login(ctx context.Context, username, password string) (string, error)
	Nodes(ctx context.Context, token string) ([]Node, error)
	ConnectNode(ctx context.Context, token, nodeID string) (*ConnectResult, error)
}

type appWebRTCSession interface {
	WebRTCSessionStarter
	UploadFile(ctx context.Context, localPath, remoteName string, progress TransferProgress) (*TransferUpdate, error)
	DownloadFile(ctx context.Context, remotePath, destination string, progress TransferProgress) (*TransferUpdate, error)
	CancelTransfer(transferID string) error
	StartSSHTunnel(ctx context.Context, username string, progress SSHProgress) (*SSHTunnelInfo, error)
	StopSSHTunnel() error
	Close() error
}

type signalPeerIDProvider interface {
	SignalPeerID() string
}

type openFileDialogFunc func(ctx context.Context, options wailsruntime.OpenDialogOptions) (string, error)
type saveFileDialogFunc func(ctx context.Context, options wailsruntime.SaveDialogOptions) (string, error)
type eventsEmitFunc func(ctx context.Context, eventName string, optionalData ...interface{})

type App struct {
	ctx         context.Context
	client      ControlPlaneClient
	credentials credentialStore

	mu            sync.RWMutex
	token         string
	webrtc        appWebRTCSession
	webrtcFactory func() appWebRTCSession
	peerID        string

	openFileDialog openFileDialogFunc
	saveFileDialog saveFileDialogFunc
	eventsEmit     eventsEmitFunc

	terminalMu       sync.Mutex
	sshTerminal      sshTerminalProcess
	terminalDone     chan struct{}
	terminalStopping bool
	terminalLauncher sshTerminalLauncher
}

func New(client ControlPlaneClient, opts ...AppOption) *App {
	peerID := newDesktopPeerID()
	if provider, ok := client.(signalPeerIDProvider); ok {
		if provided := strings.TrimSpace(provider.SignalPeerID()); provided != "" {
			peerID = provided
		}
	}
	app := &App{
		client:           client,
		ctx:              context.Background(),
		openFileDialog:   wailsruntime.OpenFileDialog,
		saveFileDialog:   wailsruntime.SaveFileDialog,
		eventsEmit:       wailsruntime.EventsEmit,
		terminalLauncher: launchSSHTerminal,
		peerID:           peerID,
	}

	if signalOpener, ok := client.(signalChannelOpener); ok {
		app.webrtcFactory = func() appWebRTCSession {
			return NewWebRTCClient(app.peerID, signalOpener)
		}
	}

	for _, opt := range opts {
		opt(app)
	}

	return app
}

func WithWebRTCFactory(factory func() WebRTCSessionStarter) AppOption {
	return func(a *App) {
		if factory != nil {
			a.webrtcFactory = func() appWebRTCSession {
				session := factory()
				if session == nil {
					return nil
				}
				extended, ok := session.(appWebRTCSession)
				if !ok {
					return nil
				}
				return extended
			}
		}
	}
}

func WithWebRTCICEServers(urls []string) AppOption {
	return func(a *App) {
		signalOpener, ok := a.client.(signalChannelOpener)
		if !ok {
			return
		}
		a.webrtcFactory = func() appWebRTCSession {
			return NewWebRTCClient(a.peerID, signalOpener, WithICEServers(urls))
		}
	}
}

func WithWebRTCICEConfig(config webrtcconfig.ICEConfig) AppOption {
	return func(a *App) {
		signalOpener, ok := a.client.(signalChannelOpener)
		if !ok {
			return
		}
		a.webrtcFactory = func() appWebRTCSession {
			return NewWebRTCClient(a.peerID, signalOpener, WithICEConfig(config))
		}
	}
}

func WithOpenFileDialog(open openFileDialogFunc) AppOption {
	return func(a *App) {
		if open != nil {
			a.openFileDialog = open
		}
	}
}

func WithSaveFileDialog(save saveFileDialogFunc) AppOption {
	return func(a *App) {
		if save != nil {
			a.saveFileDialog = save
		}
	}
}

func WithEventsEmit(emit eventsEmitFunc) AppOption {
	return func(a *App) {
		if emit != nil {
			a.eventsEmit = emit
		}
	}
}

func WithCredentialStore(store credentialStore) AppOption {
	return func(a *App) {
		a.credentials = store
	}
}

func (a *App) Startup(ctx context.Context) {
	a.ctx = ctx
}

func (a *App) Shutdown(_ context.Context) {
	_ = a.StopSSHTerminal()
	a.mu.Lock()
	session := a.webrtc
	a.webrtc = nil
	a.mu.Unlock()
	if session != nil {
		_ = session.Close()
	}
}

func (a *App) Login(username, password string) (*LoginResult, error) {
	return a.LoginWithOptions(username, password, false)
}

func (a *App) LoginWithOptions(username, password string, remember bool) (*LoginResult, error) {
	token, err := a.client.Login(a.context(), username, password)
	if err != nil {
		return nil, err
	}

	a.mu.Lock()
	a.token = token
	a.mu.Unlock()

	if a.credentials != nil {
		if remember {
			if err := a.credentials.Save(a.context(), SavedCredentials{Username: username, Password: password, Remember: true}); err != nil {
				return nil, err
			}
		} else if err := a.credentials.Delete(a.context()); err != nil {
			return nil, err
		}
	}

	return &LoginResult{Token: token}, nil
}

func (a *App) SavedCredentials() (*SavedCredentials, error) {
	if a.credentials == nil {
		return &SavedCredentials{}, nil
	}
	credentials, err := a.credentials.Load(a.context())
	if errors.Is(err, errCredentialsNotFound) {
		return &SavedCredentials{}, nil
	}
	if err != nil {
		return nil, err
	}
	return &credentials, nil
}

func (a *App) Nodes() ([]Node, error) {
	token, err := a.currentToken()
	if err != nil {
		return nil, err
	}

	return a.client.Nodes(a.context(), token)
}

func (a *App) ConnectNode(nodeID string) (*ConnectResult, error) {
	token, err := a.currentToken()
	if err != nil {
		return nil, err
	}

	a.mu.RLock()
	factory := a.webrtcFactory
	a.mu.RUnlock()
	if factory == nil {
		return nil, errors.New("webrtc client is not configured")
	}

	sessionStarter := factory()
	if sessionStarter == nil {
		return nil, errors.New("webrtc client factory returned nil")
	}

	connectCtx, cancelConnect := context.WithTimeout(a.context(), connectRequestTimeout)
	defer cancelConnect()
	result, err := sessionStarter.StartSession(connectCtx, token, nodeID)
	if err != nil {
		return nil, err
	}

	// A terminal belongs to the previous session's local tunnel. Stop it before
	// closing that session so it cannot remain attached to a dead local port.
	_ = a.StopSSHTerminal()
	a.setCurrentSession(sessionStarter)

	items, err := a.refreshCatalogWithSession(sessionStarter)
	if err != nil {
		return nil, err
	}

	result.Status = sessionStarter.State()
	result.CatalogItems = items
	result.Message = buildCatalogReadyMessage(items)

	return result, nil
}

func (a *App) UploadFile() (*TransferUpdate, error) {
	session, err := a.currentSession()
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(a.context(), transferRequestTimeout)
	defer cancel()

	localPath, err := a.openFileDialog(ctx, wailsruntime.OpenDialogOptions{
		Title: "选择要上传的文件",
	})
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(localPath) == "" {
		return nil, ErrDialogCancelled
	}

	return session.UploadFile(ctx, localPath, filepath.Base(localPath), a.emitTransferUpdate)
}

func (a *App) DownloadFile(remotePath, suggestedName string) (*TransferUpdate, error) {
	if strings.TrimSpace(remotePath) == "" {
		return nil, errors.New("remote path is required")
	}

	session, err := a.currentSession()
	if err != nil {
		return nil, err
	}

	if strings.TrimSpace(suggestedName) == "" {
		suggestedName = filepath.Base(remotePath)
	}

	ctx, cancel := context.WithTimeout(a.context(), transferRequestTimeout)
	defer cancel()

	destination, err := a.saveFileDialog(ctx, wailsruntime.SaveDialogOptions{
		Title:           "选择保存位置",
		DefaultFilename: suggestedName,
	})
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(destination) == "" {
		return nil, ErrDialogCancelled
	}

	return session.DownloadFile(ctx, remotePath, destination, a.emitTransferUpdate)
}

func (a *App) CancelTransfer(transferID string) error {
	session, err := a.currentSession()
	if err != nil {
		return err
	}
	return session.CancelTransfer(transferID)
}

func (a *App) RefreshCatalog() ([]protocol.CatalogItem, error) {
	session, err := a.currentSession()
	if err != nil {
		return nil, err
	}
	return a.refreshCatalogWithSession(session)
}

func (a *App) StartSSHTunnel(username string) (*SSHTunnelInfo, error) {
	session, err := a.currentSession()
	if err != nil {
		return nil, err
	}
	return session.StartSSHTunnel(a.context(), username, a.emitSSHTunnelUpdate)
}

func (a *App) StopSSHTunnel() error {
	session, err := a.currentSession()
	if err != nil {
		return err
	}
	return session.StopSSHTunnel()
}

func (a *App) currentToken() (string, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()

	if a.token == "" {
		return "", errUnauthenticated
	}

	return a.token, nil
}

func (a *App) currentSession() (appWebRTCSession, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()

	if a.webrtc == nil {
		return nil, errNoActiveSession
	}
	return a.webrtc, nil
}

func (a *App) setCurrentSession(session appWebRTCSession) {
	a.mu.Lock()
	previous := a.webrtc
	a.webrtc = session
	a.mu.Unlock()

	if previous != nil && previous != session {
		_ = previous.Close()
	}
}

func (a *App) refreshCatalogWithSession(session WebRTCSessionStarter) ([]protocol.CatalogItem, error) {
	requestCtx, cancel := context.WithTimeout(a.context(), catalogRequestTimeout)
	defer cancel()
	return session.RequestCatalog(requestCtx, "/")
}

func (a *App) emitTransferUpdate(update TransferUpdate) {
	if a.eventsEmit == nil {
		return
	}
	a.eventsEmit(a.context(), transferUpdateEventName, update)
}

func (a *App) emitSSHTunnelUpdate(update SSHTunnelInfo) {
	if a.eventsEmit == nil {
		return
	}
	a.eventsEmit(a.context(), sshTunnelUpdateEventName, update)
}

func (a *App) context() context.Context {
	if a.ctx != nil {
		return a.ctx
	}
	return context.Background()
}

func buildCatalogReadyMessage(items []protocol.CatalogItem) string {
	if len(items) == 0 {
		return "真实目录已就绪，但当前节点没有可播放媒体。"
	}
	return fmt.Sprintf("真实目录已就绪，共返回 %d 项媒体。", len(items))
}

type HTTPControlPlaneClient struct {
	baseURL    string
	httpClient *http.Client
	dialer     *websocket.Dialer
	peerID     string
}

func NewHTTPControlPlaneClient(baseURL string) *HTTPControlPlaneClient {
	return &HTTPControlPlaneClient{
		baseURL: strings.TrimRight(baseURL, "/"),
		httpClient: &http.Client{
			Timeout: 5 * time.Second,
		},
		dialer: websocket.DefaultDialer,
		peerID: newDesktopPeerID(),
	}
}

func (c *HTTPControlPlaneClient) SignalPeerID() string {
	if c == nil {
		return ""
	}
	return c.peerID
}

func (c *HTTPControlPlaneClient) Login(ctx context.Context, username, password string) (string, error) {
	body, err := json.Marshal(map[string]string{
		"username": username,
		"password": password,
	})
	if err != nil {
		return "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/v1/auth/login", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("login failed with status %d", resp.StatusCode)
	}

	var payload struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return "", err
	}
	if payload.AccessToken == "" {
		return "", errors.New("empty access token")
	}

	return payload.AccessToken, nil
}

func (c *HTTPControlPlaneClient) Nodes(ctx context.Context, token string) ([]Node, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/v1/nodes", nil)
	if err != nil {
		return nil, err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("nodes request failed with status %d", resp.StatusCode)
	}

	var nodes []Node
	if err := json.NewDecoder(resp.Body).Decode(&nodes); err != nil {
		return nil, err
	}

	return nodes, nil
}

func (c *HTTPControlPlaneClient) ConnectNode(ctx context.Context, token, nodeID string) (*ConnectResult, error) {
	return NewWebRTCClient(c.peerID, c).StartSession(ctx, token, nodeID)
}

func websocketURL(baseURL, peerID string) (string, error) {
	parsed, err := url.Parse(strings.TrimRight(baseURL, "/"))
	if err != nil {
		return "", err
	}

	switch parsed.Scheme {
	case "http":
		parsed.Scheme = "ws"
	case "https":
		parsed.Scheme = "wss"
	default:
		return "", fmt.Errorf("unsupported base url scheme %q", parsed.Scheme)
	}

	parsed.Path = strings.TrimRight(parsed.Path, "/") + "/v1/signal"
	query := parsed.Query()
	query.Set("peer_id", peerID)
	parsed.RawQuery = query.Encode()

	return parsed.String(), nil
}
