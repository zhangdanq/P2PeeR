package control

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

type SignalConn interface {
	ReadJSON(v any) error
	Close() error
}

type HeartbeatRequest struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Runtime string `json:"runtime"`
}

type websocketDialer interface {
	DialContext(ctx context.Context, urlStr string, requestHeader http.Header) (*websocket.Conn, *http.Response, error)
}

type Client struct {
	baseURL    string
	httpClient *http.Client
	wsDialer   websocketDialer
}

func NewClient(baseURL string, httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 5 * time.Second}
	}

	return &Client{
		baseURL:    strings.TrimRight(baseURL, "/"),
		httpClient: httpClient,
		wsDialer:   websocket.DefaultDialer,
	}
}

func (c *Client) Heartbeat(ctx context.Context, req HeartbeatRequest) error {
	endpoint, err := c.resolveURL("/v1/nodes/heartbeat")
	if err != nil {
		return err
	}

	body, err := json.Marshal(req)
	if err != nil {
		return fmt.Errorf("marshal heartbeat request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("build heartbeat request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return fmt.Errorf("send heartbeat request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("heartbeat rejected with status %d: %s", resp.StatusCode, strings.TrimSpace(string(respBody)))
	}

	return nil
}

func (c *Client) SignalURL(nodeID string) (string, error) {
	endpoint, err := c.resolveURL("/v1/signal")
	if err != nil {
		return "", err
	}

	u, err := url.Parse(endpoint)
	if err != nil {
		return "", fmt.Errorf("parse signal endpoint: %w", err)
	}

	switch u.Scheme {
	case "http":
		u.Scheme = "ws"
	case "https":
		u.Scheme = "wss"
	case "ws", "wss":
	default:
		return "", fmt.Errorf("unsupported control plane scheme %q", u.Scheme)
	}

	query := u.Query()
	query.Set("node_id", nodeID)
	u.RawQuery = query.Encode()
	return u.String(), nil
}

func (c *Client) DialSignal(ctx context.Context, nodeID string, header http.Header) (*websocket.Conn, *http.Response, error) {
	wsURL, err := c.SignalURL(nodeID)
	if err != nil {
		return nil, nil, err
	}

	conn, resp, err := c.wsDialer.DialContext(ctx, wsURL, header)
	if err != nil {
		return nil, resp, fmt.Errorf("dial control signal channel: %w", err)
	}

	return conn, resp, nil
}

func (c *Client) OpenControlChannel(ctx context.Context, nodeID string) (SignalConn, error) {
	conn, _, err := c.DialSignal(ctx, nodeID, nil)
	if err != nil {
		return nil, err
	}
	return conn, nil
}

func (c *Client) resolveURL(path string) (string, error) {
	base, err := url.Parse(c.baseURL)
	if err != nil {
		return "", fmt.Errorf("parse control plane base url: %w", err)
	}

	if base.Scheme == "" || base.Host == "" {
		return "", fmt.Errorf("control plane base url must include scheme and host")
	}

	relative, err := url.Parse(path)
	if err != nil {
		return "", fmt.Errorf("parse relative path: %w", err)
	}

	return base.ResolveReference(relative).String(), nil
}
