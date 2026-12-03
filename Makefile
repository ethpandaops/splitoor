.DEFAULT_GOAL := help
.PHONY: help build image check lint fmt test vuln tidy-check clean

BIN_DIR ?= build/bin
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo none)
# GOWORK=off: never pick up a go.work from a parent directory.
GO := GOWORK=off go
LDFLAGS := -s -w -X github.com/ethpandaops/splitoor/cmd.Release=$(VERSION) -X github.com/ethpandaops/splitoor/cmd.GitCommit=$(COMMIT)

## help: list targets
help:
	@sed -n 's/^## //p' $(MAKEFILE_LIST)

## build: compile a static splitoor into build/bin
build:
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags="$(LDFLAGS)" -o $(BIN_DIR)/splitoor .

## image: build the splitoor:local container image
image:
	docker build -t splitoor:local --build-arg VERSION=$(VERSION) --build-arg COMMIT=$(COMMIT) .

## check: lint, tests, govulncheck and tidy check (what CI runs)
check: lint test vuln tidy-check

## lint: golangci-lint with .golangci.yml
lint:
	GOWORK=off golangci-lint run ./...

## fmt: gofumpt and goimports through golangci-lint
fmt:
	GOWORK=off golangci-lint fmt ./...

## test: Go tests with the race detector
test:
	$(GO) test -race ./...

## vuln: report known vulnerabilities reachable from the code
vuln:
	$(GO) tool govulncheck ./...

## tidy-check: fail if go.mod or go.sum would change under go mod tidy
tidy-check:
	$(GO) mod tidy -diff
	$(GO) mod verify

## clean: remove build output
clean:
	rm -rf build dist
