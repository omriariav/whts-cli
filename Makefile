# whts build and checks. CI runs `make ci`.

GO      ?= go
PKG     := ./...
LDFLAGS := -s -w
export CGO_ENABLED := 0

.PHONY: all build test race vet fmt-check lint tidy-check cross ci clean

all: build

build:
	$(GO) build -trimpath -ldflags '$(LDFLAGS)' -o bin/whts ./cmd/whts

test:
	$(GO) test $(PKG)

# The race detector needs cgo.
race:
	CGO_ENABLED=1 $(GO) test -race $(PKG)

vet:
	$(GO) vet $(PKG)
	$(GO) vet -tags whtstest $(PKG)

fmt-check:
	@out=$$(gofmt -l .); if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi

lint:
	golangci-lint run
	shellcheck scripts/*.sh

tidy-check:
	$(GO) mod tidy -diff
	$(GO) mod verify

cross:
	GOOS=darwin GOARCH=arm64 $(GO) build -trimpath -ldflags '$(LDFLAGS)' -o bin/whts-darwin-arm64 ./cmd/whts
	GOOS=darwin GOARCH=amd64 $(GO) build -trimpath -ldflags '$(LDFLAGS)' -o bin/whts-darwin-amd64 ./cmd/whts

ci: fmt-check vet tidy-check race lint cross

clean:
	rm -rf bin
