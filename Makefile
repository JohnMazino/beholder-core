BIN_DIR := bin
BIN     := $(BIN_DIR)/beholder
PKG     := ./beholder
VERSION := $(shell git describe --tags --dirty 2>/dev/null || echo 0.3.0)
LDFLAGS := -s -w

.PHONY: build test vet fmt cross packages install uninstall clean

build:
	mkdir -p $(BIN_DIR)
	go build -trimpath -ldflags "$(LDFLAGS) -X beholder-core/beholder/internal/buildinfo.Version=$(VERSION)" -o $(BIN) $(PKG)

test:
	go test ./...

vet:
	go vet ./...

fmt:
	gofmt -w beholder

cross:
	mkdir -p dist
	GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS) -X beholder-core/beholder/internal/buildinfo.Version=$(VERSION)" -o dist/beholder-linux-amd64 $(PKG)
	GOOS=linux GOARCH=arm64 go build -trimpath -ldflags "$(LDFLAGS) -X beholder-core/beholder/internal/buildinfo.Version=$(VERSION)" -o dist/beholder-linux-arm64 $(PKG)

packages: cross
	mkdir -p dist
	VERSION=$(VERSION) nfpm package -f packaging/nfpm.yaml -p deb -t dist/
	VERSION=$(VERSION) nfpm package -f packaging/nfpm.yaml -p rpm -t dist/

install: build
	sudo ./scripts/install.sh

uninstall:
	sudo ./scripts/uninstall.sh

clean:
	rm -rf dist $(BIN_DIR)
