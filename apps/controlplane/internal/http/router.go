package http

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/zth/p2peer/apps/controlplane/internal/auth"
	"github.com/zth/p2peer/apps/controlplane/internal/nodes"
	"github.com/zth/p2peer/apps/controlplane/internal/obs"
	"github.com/zth/p2peer/apps/controlplane/internal/signaling"
)

func NewRouter(authHandler auth.Handler, nodeHandler nodes.Handler, signalHandler signaling.Handler) http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(middleware.RealIP)
	r.Use(obs.RequestLogger)
	r.Get("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	r.Post("/v1/auth/register", authHandler.Register)
	r.Post("/v1/auth/login", authHandler.Login)
	r.Post("/v1/nodes/heartbeat", nodeHandler.Heartbeat)
	r.Get("/v1/nodes", nodeHandler.List)
	r.Get("/v1/signal", signalHandler.ServeWS)
	return r
}
