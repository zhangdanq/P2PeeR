.PHONY: test smoke integration frontend-build controlplane homenode desktop desktop-build release release-server release-node release-desktop clean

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
	cd apps/desktop && CGO_LDFLAGS="-framework UniformTypeIdentifiers" wails dev

desktop-build:
	bash apps/desktop/scripts/build-darwin.sh

# ─── Release targets ───────────────────────────────────────

# 一键构建所有发行包
release:
	bash scripts/build-release.sh

# 仅构建服务器端发行包（控制面 + STUN + TURN）
release-server:
	bash scripts/build-release.sh server-only

# 仅构建家庭节点发行包
release-node:
	bash scripts/build-release.sh node-only

# 仅构建桌面客户端发行包
release-desktop:
	bash scripts/build-release.sh desktop-only

clean:
	rm -rf dist/
