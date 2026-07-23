package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/zth/p2peer/apps/shared/protocol"
	"github.com/zth/p2peer/apps/shared/webrtcconfig"
)

const defaultPeerID = "desktop-app"
const catalogRequestTimeout = 10 * time.Second

var errUnauthenticated = errors.New("not logged in")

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

type App struct {
	ctx    context.Context
	client ControlPlaneClient

	mu            sync.RWMutex
	token         string
	webrtc        WebRTCSessionStarter
	webrtcFactory func() WebRTCSessionStarter
}

func New(client ControlPlaneClient, opts ...AppOption) *App {
	app := &App{
		client: client,
		ctx:    context.Background(),
	}

	if signalOpener, ok := client.(signalChannelOpener); ok {
		app.webrtcFactory = func() WebRTCSessionStarter {
			return NewWebRTCClient(defaultPeerID, signalOpener)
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
			a.webrtcFactory = factory
		}
	}
}

func WithWebRTCICEServers(urls []string) AppOption {
	return WithWebRTCConfiguration(defaultPeerID, webrtcconfig.ICEConfig{ICEServers: urls})
}

// WithWebRTCConfiguration keeps platform clients on a stable App API while
// the core owns all Pion and ICE/TURN implementation details.
func WithWebRTCConfiguration(peerID string, config webrtcconfig.ICEConfig) AppOption {
	return func(a *App) {
		signalOpener, ok := a.client.(signalChannelOpener)
		if !ok {
			return
		}
		peerID = strings.TrimSpace(peerID)
		if peerID == "" {
			peerID = defaultPeerID
		}
		a.webrtcFactory = func() WebRTCSessionStarter {
			return NewWebRTCClient(peerID, signalOpener, WithICEConfig(config))
		}
	}
}

func (a *App) Startup(ctx context.Context) {
	a.ctx = ctx
}

func (a *App) Login(username, password string) (*LoginResult, error) {
	token, err := a.client.Login(a.context(), username, password)
	if err != nil {
		return nil, err
	}

	a.mu.Lock()
	a.token = token
	a.mu.Unlock()

	return &LoginResult{Token: token}, nil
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

	result, err := sessionStarter.StartSession(a.context(), token, nodeID)
	if err != nil {
		return nil, err
	}

	a.mu.Lock()
	a.webrtc = sessionStarter
	a.mu.Unlock()

	requestCtx, cancel := context.WithTimeout(a.context(), catalogRequestTimeout)
	defer cancel()

	items, err := sessionStarter.RequestCatalog(requestCtx, "/")
	if err != nil {
		return nil, err
	}

	result.Status = sessionStarter.State()
	result.CatalogItems = items
	result.Message = buildCatalogReadyMessage(items)

	return result, nil
}

func (a *App) currentToken() (string, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()

	if a.token == "" {
		return "", errUnauthenticated
	}

	return a.token, nil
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
	return NewHTTPControlPlaneClientWithPeerID(baseURL, defaultPeerID)
}

func NewHTTPControlPlaneClientWithPeerID(baseURL, peerID string) *HTTPControlPlaneClient {
	peerID = strings.TrimSpace(peerID)
	if peerID == "" {
		peerID = defaultPeerID
	}
	return &HTTPControlPlaneClient{
		baseURL: strings.TrimRight(baseURL, "/"),
		httpClient: &http.Client{
			Timeout: 5 * time.Second,
		},
		dialer: websocket.DefaultDialer,
		peerID: peerID,
	}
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
