package http

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/zth/p2peer/apps/controlplane/internal/auth"
	"github.com/zth/p2peer/apps/controlplane/internal/nodes"
	"github.com/zth/p2peer/apps/controlplane/internal/session"
	"github.com/zth/p2peer/apps/controlplane/internal/signaling"
)

func TestRouter_Health(t *testing.T) {
	router := newTestRouter()
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()

	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if rec.Body.String() != "ok" {
		t.Fatalf("body = %q", rec.Body.String())
	}
}

func TestRouter_RegisterAndLogin(t *testing.T) {
	router := newTestRouter()

	registerReq := httptest.NewRequest(
		http.MethodPost,
		"/v1/auth/register",
		strings.NewReader(`{"username":"alice","password":"passw0rd"}`),
	)
	registerRec := httptest.NewRecorder()
	router.ServeHTTP(registerRec, registerReq)

	if registerRec.Code != http.StatusCreated {
		t.Fatalf("register status = %d, body = %q", registerRec.Code, registerRec.Body.String())
	}

	loginReq := httptest.NewRequest(
		http.MethodPost,
		"/v1/auth/login",
		strings.NewReader(`{"username":"alice","password":"passw0rd"}`),
	)
	loginRec := httptest.NewRecorder()
	router.ServeHTTP(loginRec, loginReq)

	if loginRec.Code != http.StatusOK {
		t.Fatalf("login status = %d, body = %q", loginRec.Code, loginRec.Body.String())
	}

	var resp struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(loginRec.Body).Decode(&resp); err != nil {
		t.Fatalf("decode login response: %v", err)
	}
	if resp.AccessToken == "" {
		t.Fatal("expected non-empty access token")
	}
}

func TestRouter_NodeHeartbeatAndList(t *testing.T) {
	router := newTestRouter()

	heartbeatReq := httptest.NewRequest(
		http.MethodPost,
		"/v1/nodes/heartbeat",
		strings.NewReader(`{"id":"node-1","name":"home-node","runtime":"wsl"}`),
	)
	heartbeatRec := httptest.NewRecorder()
	router.ServeHTTP(heartbeatRec, heartbeatReq)

	if heartbeatRec.Code != http.StatusAccepted {
		t.Fatalf("heartbeat status = %d, body = %q", heartbeatRec.Code, heartbeatRec.Body.String())
	}

	listReq := httptest.NewRequest(http.MethodGet, "/v1/nodes", nil)
	listRec := httptest.NewRecorder()
	router.ServeHTTP(listRec, listReq)

	if listRec.Code != http.StatusOK {
		t.Fatalf("list status = %d, body = %q", listRec.Code, listRec.Body.String())
	}

	var resp []nodes.Node
	if err := json.NewDecoder(listRec.Body).Decode(&resp); err != nil {
		t.Fatalf("decode nodes response: %v", err)
	}
	if len(resp) != 1 {
		t.Fatalf("len(nodes) = %d", len(resp))
	}
	if resp[0].ID != "node-1" {
		t.Fatalf("node id = %s", resp[0].ID)
	}
	if resp[0].Status != nodes.StatusOnline {
		t.Fatalf("status = %s", resp[0].Status)
	}
}

func TestRouter_SignalRouteRequiresPeerIdentifier(t *testing.T) {
	router := newTestRouter()
	req := httptest.NewRequest(http.MethodGet, "/v1/signal", nil)
	rec := httptest.NewRecorder()

	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body = %q", rec.Code, rec.Body.String())
	}
}

func TestRouter_SignalRouteUpgradesWebSocket(t *testing.T) {
	server := httptest.NewServer(newTestRouter())
	defer server.Close()

	wsURL := "ws" + strings.TrimPrefix(server.URL, "http") + "/v1/signal?peer_id=desktop-test"
	conn, response, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if response != nil {
		defer response.Body.Close()
	}
	if err != nil {
		t.Fatalf("dial signaling websocket: %v", err)
	}
	defer conn.Close()
}

func newTestRouter() http.Handler {
	hub := signaling.NewHub()
	broker := session.NewBroker("dev-secret")

	return NewRouter(
		auth.Handler{Service: auth.NewService("dev-secret")},
		nodes.Handler{Service: nodes.NewService(2 * time.Minute)},
		signaling.Handler{Hub: hub, Broker: broker},
	)
}
