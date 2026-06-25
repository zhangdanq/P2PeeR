package http

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/zth/p2peer/apps/controlplane/internal/auth"
)

func TestRouter_Health(t *testing.T) {
	router := NewRouter(auth.Handler{Service: auth.NewService("dev-secret")})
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
	router := NewRouter(auth.Handler{Service: auth.NewService("dev-secret")})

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
