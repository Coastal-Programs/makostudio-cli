BINARY    := mako
CMD       := ./cmd/mako
BUILD_DIR := ./build
VERSION   ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo "dev")
LDFLAGS   := -ldflags "-s -w -X main.version=$(VERSION)"

# Run through `go run` so the linter is built with the Go version in go.mod;
# an older installed copy refuses to lint newer Go code.
GOLANGCI  := go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0

.PHONY: help build install run tidy fmt vet lint test check package clean

## help: Show available make targets
help:
	@echo "Usage: make <target>"
	@sed -n 's/^## //p' $(MAKEFILE_LIST) | column -t -s ':' | sed -e 's/^/ /'

## build: Build binary to ./build/mako
build:
	@mkdir -p $(BUILD_DIR)
	go build $(LDFLAGS) -o $(BUILD_DIR)/$(BINARY) $(CMD)

## install: Install binary to GOPATH/bin
install:
	go install $(LDFLAGS) $(CMD)

## run: Run without installing (ARGS="..." to pass arguments)
run:
	go run $(LDFLAGS) $(CMD) $(ARGS)

## tidy: Tidy and verify go modules
tidy:
	go mod tidy
	go mod verify

## fmt: Format all Go source files
fmt:
	go fmt ./...

## vet: Run go vet
vet:
	go vet ./...

## lint: Run golangci-lint
lint:
	$(GOLANGCI) run ./...

## test: Run all tests with the race detector and coverage
test:
	go test -race -coverprofile=coverage.out ./...

## check: Run fmt, vet, lint and tests
check: fmt vet lint test

## package: Build the release files and try the npm package (VERSION=0.0.0-dev)
package: VERSION := $(if $(filter command line,$(origin VERSION)),$(VERSION),0.0.0-dev)
package:
	scripts/build-release.sh $(VERSION)
	scripts/test-package.sh $(VERSION)

## clean: Remove build artifacts
clean:
	rm -rf $(BUILD_DIR) dist coverage.out
