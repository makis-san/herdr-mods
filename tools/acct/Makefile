PREFIX ?= $(HOME)/.local
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

HERDR_APP_HOME ?= $(HOME)/.config/herdr-app

.PHONY: build test install install-herdr dist clean

build:
	go build -ldflags '$(LDFLAGS)' -o bin/acct ./cmd/acct

test: build
	go vet ./...
	go test ./...
	test/e2e.sh bin/acct

# Installs the binary and the herdr helper. Shims link to the installed
# binary, so reinstalling keeps them working; rerun `acct shims install` if
# PREFIX changes.
install: build
	install -Dm755 bin/acct $(PREFIX)/bin/acct
	install -Dm755 contrib/acct-herdr-job $(PREFIX)/bin/acct-herdr-job
	@echo "installed $(PREFIX)/bin/acct; run 'acct init' if this is the first install"

# The herdr-app panel: command palette → "Accounts".
install-herdr:
	herdr-app check ../../mods/acct
	mkdir -p $(HERDR_APP_HOME)/mods/acct
	cp ../../mods/acct/mod.json ../../mods/acct/main.js $(HERDR_APP_HOME)/mods/acct/
	@echo "installed the Accounts panel; open it from the command palette"

dist:
	GOOS=linux GOARCH=amd64 go build -ldflags '$(LDFLAGS)' -o dist/acct-linux-amd64 ./cmd/acct
	GOOS=linux GOARCH=arm64 go build -ldflags '$(LDFLAGS)' -o dist/acct-linux-arm64 ./cmd/acct
	GOOS=darwin GOARCH=arm64 go build -ldflags '$(LDFLAGS)' -o dist/acct-darwin-arm64 ./cmd/acct
	GOOS=darwin GOARCH=amd64 go build -ldflags '$(LDFLAGS)' -o dist/acct-darwin-amd64 ./cmd/acct

clean:
	rm -rf bin dist
