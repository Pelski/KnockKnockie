# KnockKnockie server. `make help` lists the targets.

VERSION   ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
IMAGE     ?= knockknockie
GO        ?= go
LDFLAGS   := -s -w -X main.version=$(VERSION)
CGO       := 0

# Go before 1.23 produces macOS binaries without a build UUID that current macOS refuses to start or test; the system
# linker fixes that. Newer toolchains do not need it: this is only turned on for the old ones.
OLD_GO := $(shell $(GO) version | grep -Eq 'go1\.(1[0-9]|2[0-2])[. ]' && echo 1)
ifeq ($(shell uname -s),Darwin)
ifeq ($(OLD_GO),1)
LDFLAGS      += -linkmode=external
CGO          := 1
TEST_LDFLAGS := -ldflags=-linkmode=external
export E2E_LDFLAGS := -linkmode=external
endif
endif

.PHONY: help build test race vet fmt lint fuzz e2e e2e-caddy e2e-traefik e2e-nginx e2e-proxies image vectors clean

help:
	@echo "build         build bin/knockknockie"
	@echo "test          go test ./..."
	@echo "race          go test -race ./... (the full check)"
	@echo "vet           go vet ./..."
	@echo "lint          gofmt, go vet, staticcheck when installed"
	@echo "fuzz          fuzz the path normaliser for FUZZTIME (default 60s): no ambiguous path may be allowed"
	@echo "e2e           the end-to-end walk against the built binary, the test playing the proxy"
	@echo "e2e-caddy     the walk behind a real Caddy (CADDY=/path/to/caddy; default: caddy in PATH)"
	@echo "e2e-traefik   the walk behind a real Traefik v3 (TRAEFIK=...)"
	@echo "e2e-nginx     the walk behind a real nginx (NGINX_BIN=...)"
	@echo "image         docker build -t $(IMAGE) (tests run inside the build)"
	@echo "vectors       regenerate testdata/vectors.json (it is copied into both apps' tests: only on purpose)"

build:
	@mkdir -p bin
	CGO_ENABLED=$(CGO) $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o bin/knockknockie .
	@if [ "$$(uname -s)" = Darwin ]; then codesign -s - -f bin/knockknockie 2>/dev/null || true; fi

test:
	$(GO) test $(TEST_LDFLAGS) ./...

race:
	$(GO) vet ./...
	$(GO) vet -tags e2e ./...
	$(GO) test -race $(TEST_LDFLAGS) -count=1 ./...

vet:
	$(GO) vet ./...
	$(GO) vet -tags e2e ./...

fmt:
	gofmt -w .

lint: vet
	@test -z "$$(gofmt -l .)" || (echo "gofmt needed on:"; gofmt -l .; exit 1)
	@if command -v staticcheck >/dev/null 2>&1; then staticcheck ./...; else echo "staticcheck not installed: skipped"; fi

FUZZTIME ?= 60s
fuzz:
	$(GO) test $(TEST_LDFLAGS) -run XXX -fuzz FuzzNoAmbiguousPathIsAllowedOrNarrowed -fuzztime $(FUZZTIME) .

e2e:
	cd e2e && $(GO) test $(TEST_LDFLAGS) -tags e2e -count=1 -v .

e2e-caddy e2e-traefik e2e-nginx: e2e-%:
	E2E_GOFLAGS="$(TEST_LDFLAGS)" e2e/proxies/run.sh $*

e2e-proxies: e2e-caddy e2e-traefik e2e-nginx

image:
	docker build --build-arg VERSION=$(VERSION) -t $(IMAGE) .

vectors:
	KK_WRITE_VECTORS=1 $(GO) test $(TEST_LDFLAGS) -run TestWriteVectors .

clean:
	rm -rf bin coverage.out
