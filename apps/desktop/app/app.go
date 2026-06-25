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
)

const defaultPeerID = "desktop-app"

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
	NodeID  string `json:"node_id"`
	Status  string `json:"status"`
	Message string `json:"message"`
}

type ControlPlaneClient interface {
	Login(ctx context.Context, username, password string) (string, error)
	Nodes(ctx context.Context, token string) ([]Node, error)
	ConnectNode(ctx context.Context, token, nodeID string) (*ConnectResult, error)
}

type App struct {
	ctx    context.Context
	client ControlPlaneClient

	mu    sync.RWMutex
	token string
}

func New(client ControlPlaneClient) *App {
	return &App{
		client: client,
		ctx:    context.Background(),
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

	return a.client.ConnectNode(a.context(), token, nodeID)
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
		peerID: defaultPeerID,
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
	wsURL, err := websocketURL(c.baseURL, c.peerID)
	if err != nil {
		return nil, err
	}

	headers := http.Header{}
	if token != "" {
		headers.Set("Authorization", "Bearer "+token)
	}

	conn, _, err := c.dialer.DialContext(ctx, wsURL, headers)
	if err != nil {
		return nil, err
	}
	defer conn.Close()

	payload := struct {
		NodeID string `json:"node_id"`
		Type   string `json:"type"`
		Body   string `json:"body"`
	}{
		NodeID: nodeID,
		Type:   "offer",
		Body:   `{"kind":"desktop-placeholder"}`,
	}
	if err := conn.WriteJSON(payload); err != nil {
		return nil, err
	}

	return &ConnectResult{
		NodeID:  nodeID,
		Status:  "pending",
		Message: "placeholder signaling offer sent",
	}, nil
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
