.PHONY: test smoke integration frontend-build controlplane homenode desktop

test:
	go test ./...

smoke:
	go test ./tests/e2e -count=1 -v

integration:
	go test ./tests/integration -count=1 -v

frontend-build:
	cd apps/desktop/frontend && npm run build

controlplane:
	go run ./apps/controlplane/cmd/p2peer-control -config ./configs/control-plane.dev.yaml

homenode:
	go run ./apps/homenode/cmd/p2peer-node -config ./configs/home-node.dev.yaml

desktop:
	cd apps/desktop && wails dev
