BINARY  := mattermost-mcp
BIN_DIR := bin
VERSION ?= 0.1.0
LDFLAGS := -s -w -X main.version=$(VERSION)
GO      ?= go

.PHONY: build test vet race run check fmt clean install

build:
	@mkdir -p $(BIN_DIR)
	$(GO) build -ldflags "$(LDFLAGS)" -o $(BIN_DIR)/$(BINARY) ./cmd/mattermost-mcp

test:
	$(GO) test ./... -count=1

vet:
	$(GO) vet ./...

race:
	$(GO) test -race ./... -count=1

run: build
	./$(BIN_DIR)/$(BINARY) serve

check: vet test build

fmt:
	gofmt -s -w cmd internal

install:
	$(GO) install -ldflags "$(LDFLAGS)" ./cmd/mattermost-mcp

clean:
	rm -rf $(BIN_DIR) dist
