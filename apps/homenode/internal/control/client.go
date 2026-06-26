package control

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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
	WriteJSON(v any) error
	Close() error
}

const (
	MessageTypeOffer        = "webrtc.offer"
	MessageTypeAnswer       = "webrtc.answer"
	MessageTypeICECandidate = "webrtc.ice_candidate"
	MessageTypeError        = "webrtc.error"
)

type SignalMessage struct {
	Type      string `json:"type"`
	SessionID string `json:"session_id"`
	NodeID    string `json:"node_id"`
	PeerID    string `json:"peer_id"`
	Body      string `json:"body"`
}

type SessionDescriptionBody struct {
	Type string `json:"type,omitempty"`
	SDP  string `json:"sdp"`
}

type ICECandidateBody struct {
	Candidate        string  `json:"candidate"`
	SDPMid           *string `json:"sdpMid,omitempty"`
	SDPMLineIndex    *uint16 `json:"sdpMLineIndex,omitempty"`
	UsernameFragment *string `json:"usernameFragment,omitempty"`
}

func NewSignalMessage(messageType, sessionID, nodeID, peerID string, body any) (SignalMessage, error) {
	if strings.TrimSpace(messageType) == "" {
		return SignalMessage{}, errors.New("signal message type is required")
	}

	rawBody := ""
	if body != nil {
		payload, err := json.Marshal(body)
		if err != nil {
			return SignalMessage{}, fmt.Errorf("marshal signal body: %w", err)
		}
		rawBody = string(payload)
	}

	return SignalMessage{
		Type:      messageType,
		SessionID: sessionID,
		NodeID:    nodeID,
		PeerID:    peerID,
		Body:      rawBody,
	}, nil
}

func (m SignalMessage) DecodeBody(target any) error {
	if target == nil {
		return errors.New("signal body target is required")
	}
	if strings.TrimSpace(m.Body) == "" {
		return errors.New("signal body is empty")
	}
	if err := json.Unmarshal([]byte(m.Body), target); err != nil {
		return fmt.Errorf("unmarshal signal body: %w", err)
	}
	return nil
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
