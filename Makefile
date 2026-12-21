BINARY  := mattermost-mcp
BIN_DIR := bin
VERSION ?= 0.1.0
IMAGE   ?= mattermost-mcp:$(VERSION)
LDFLAGS := -s -w -X main.version=$(VERSION)
GO      ?= go

.PHONY: build test vet race run check fmt clean install docker-build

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

docker-build:
	docker build --build-arg VERSION=$(VERSION) -t $(IMAGE) .

clean:
	rm -rf $(BIN_DIR) dist
