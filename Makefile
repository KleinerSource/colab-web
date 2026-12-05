PYTHON ?= python3

.PHONY: all build build-web build-worker build-go test dev-backend dev-frontend clean bump-patch bump-minor version-sync version-check

all: build

build-web:
	pnpm --dir web install
	pnpm --dir web run build

build-worker:
	go generate ./internal/workerbin

build-go: build-worker
	go build -ldflags="-s -w" -o jasna-studio ./cmd/jasna-studio

build: build-web build-go

test:
	go test -v ./...

dev-backend:
	go run ./cmd/jasna-studio --addr 127.0.0.1:8787

dev-frontend:
	pnpm --dir web dev

clean:
	rm -f jasna-studio jasna-studio.exe colab-web colab-web.exe
	rm -rf internal/webui/dist/*

bump-patch:
	$(PYTHON) scripts/bump_version.py patch --init-changelog

bump-minor:
	$(PYTHON) scripts/bump_version.py minor --init-changelog

version-sync:
	$(PYTHON) scripts/bump_version.py --sync

version-check:
	$(PYTHON) scripts/bump_version.py --check
