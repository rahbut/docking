.PHONY: all build build-web build-go dev dev-backend dev-web test check clean

BINARY := bin/docking
VERSION ?= v$(shell date -u +'%Y.%m.%d')-$(shell git rev-parse --short HEAD 2>/dev/null || echo "dev")
BUILD_TIME ?= $(shell date -u +'%Y-%m-%dT%H:%M:%SZ')
LDFLAGS := -s -w -X main.Version=$(VERSION) -X main.BuildTime=$(BUILD_TIME)

all: build

build: build-web build-go

build-web:
	cd web && npm ci --no-audit --no-fund && npm run build

build-go:
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o $(BINARY) ./cmd/docking

dev:
	@echo "Starting Docking backend (http://localhost:5002) and Vite dev server (http://localhost:5173)..."
	@trap 'kill 0' INT TERM; \
	(DOCKING_DEV=1 DOCKING_PORT=5002 go run ./cmd/docking) & \
	(cd web && npm run dev) & \
	wait

dev-backend:
	DOCKING_DEV=1 DOCKING_PORT=5002 go run ./cmd/docking

dev-web:
	cd web && npm run dev

test:
	go test -race ./...

check:
	go vet ./...
	cd web && npm run check

clean:
	rm -rf bin/ web/dist/*
	touch web/dist/.gitkeep
