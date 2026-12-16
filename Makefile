# FlowShelf – developer tasks. Run `make help` for an overview.
BINARY  := bin/flowshelf
PKG     := github.com/xypep/flowshelf
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X $(PKG)/internal/version.Version=$(VERSION)

.PHONY: help generate build test lint run clean

help: ## Show available targets
	@grep -E '^[a-z]+:.*##' $(MAKEFILE_LIST) | awk -F ':.*## ' '{printf "  %-10s %s\n", $$1, $$2}'

generate: ## Regenerate templ and sqlc code (generated files are committed)
	@if ls web/templates/*.templ >/dev/null 2>&1; then templ generate; fi
	@if [ -f sqlc.yaml ]; then sqlc generate; fi

build: ## Build the server binary into bin/
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o $(BINARY) ./cmd/flowshelf

test: ## Run all tests
	go test ./...

lint: ## Static checks: go vet and gofmt
	go vet ./...
	@unformatted="$$(gofmt -l .)"; if [ -n "$$unformatted" ]; then echo "gofmt needed:"; echo "$$unformatted"; exit 1; fi

run: build ## Build and start the server
	./$(BINARY)

clean: ## Remove build output
	rm -f $(BINARY)
