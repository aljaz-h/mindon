# Mindon build tasks. `make` builds everything; `make demo` runs the UI with fake data.
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X github.com/aljaz-h/mindon/internal/version.Version=$(VERSION)
GO_PKGS := ./cmd/... ./internal/... ./deploy ./web

.PHONY: all web build hub agent test test-go test-web e2e lint demo dev docker docker-agent clean

all: build

web/node_modules: web/package-lock.json
	cd web && npm ci --no-audit --no-fund
	@touch $@

web: web/node_modules
	cd web && npm run build

build: web hub agent

hub:
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/mindon ./cmd/hub

agent:
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/mindon-agent ./cmd/agent

test: test-go test-web

test-go:
	go test -race $(GO_PKGS)

test-web: web/node_modules
	cd web && npm run typecheck && npm test

e2e: web
	./scripts/e2e.sh

lint:
	@test -z "$$(gofmt -l cmd internal deploy web/embed.go)" || (gofmt -l cmd internal deploy web/embed.go; exit 1)
	go vet $(GO_PKGS)

# Hub with fake servers, containers and history.
# Sign in with demo@mindon.local / mindon-demo.
demo: web hub
	MINDON_DATA=./data-demo ./bin/mindon --demo

# Frontend dev server with hot reload, proxying to a hub on :8090 (run `make demo` alongside).
dev: web/node_modules
	cd web && npm run dev

docker:
	docker build -f deploy/Dockerfile --build-arg VERSION=$(VERSION) -t ghcr.io/aljaz-h/mindon:dev .

docker-agent:
	docker build -f deploy/agent.Dockerfile --build-arg VERSION=$(VERSION) -t ghcr.io/aljaz-h/mindon-agent:dev .

clean:
	rm -rf ./bin ./data ./data-demo ./web/test-results
	find ./web/dist -mindepth 1 ! -name .gitkeep -delete
