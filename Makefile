.PHONY: build run test test-int lint fmt install dist-linux
PREFIX ?= /usr/local
BINDIR ?= $(PREFIX)/bin
RELEASE ?= 0.2.0

build:
	go build -ldflags="-X github.com/kaset-player/kaset-server/internal/version.Number=$(RELEASE)" -o bin/kaset-server ./cmd/kaset-server

run:
	go run -ldflags="-X github.com/kaset-player/kaset-server/internal/version.Number=$(RELEASE)" ./cmd/kaset-server

test:
	go test ./... -race

test-int:
	go test -tags=integration ./...

lint:
	golangci-lint run

fmt:
	gofumpt -w .
	goimports -w .

install:
	@test -x bin/kaset-server || $(MAKE) build
	install -Dm755 bin/kaset-server "$(DESTDIR)$(BINDIR)/kaset-server"

dist-linux:
	bash packaging/dist-linux.sh "$(RELEASE)"
