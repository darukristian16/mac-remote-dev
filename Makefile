# Build the Console: the page first (it is embedded), then the one executable.
# Tools come from mise.toml: run `mise install` once, then `make`.
VERSION ?= $(shell git describe --always --dirty 2>/dev/null || echo dev)
BIN     := bin/console
DEV_PORT ?= 47700

.PHONY: all build web go test e2e dev fakes clean
all: build

build: web go

web: web/node_modules
	cd web && npm run build

web/node_modules: web/package.json web/package-lock.json
	cd web && npm ci && touch node_modules

go:
	go build -ldflags "-X main.version=$(VERSION)" -o $(BIN) ./cmd/console

fakes:
	go build -o bin/fakeprog ./cmd/fakeprog

test:
	go vet ./...
	go test ./...
	cd web && npm run typecheck

# Playwright against the built executable, with fakes in place of the Host's programs.
e2e: build fakes
	cd web && npx playwright test

# Loopback-only Console with fakes; pair with `cd web && npm run dev` for live reload.
dev: build fakes
	./web/e2e/fakes.sh bin/fakeprog .dev/fakes
	$(BIN) --dev-listen 127.0.0.1:$(DEV_PORT) --dev-device laptop --allow laptop --bin-dir .dev/fakes --config .dev/config.json

clean:
	rm -rf bin .dev web/test-results web/playwright-report
	find web/dist -mindepth 1 ! -name .keep -delete
