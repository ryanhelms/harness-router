GO ?= go
PYTHON ?= python3
export GOWORK := off

.PHONY: build test bench release dist thin check-release
build:
	CGO_ENABLED=0 $(GO) build -mod=readonly -trimpath -buildvcs=false -ldflags="-s -w" -o bin/harness-router ./cmd/harness-router

test:
	$(GO) test -mod=readonly -race ./...

bench:
	$(GO) test -mod=readonly -bench=. ./...

release:
	$(PYTHON) scripts/release.py build

dist: release
	$(PYTHON) scripts/release.py bundle
	$(PYTHON) scripts/release.py thin --base-url "$(BASE_URL)"

thin:
	$(PYTHON) scripts/release.py thin --base-url "$(BASE_URL)"

check-release:
	HARNESS_ROUTER_TEST_DIST="$(CURDIR)/dist" $(GO) test -mod=readonly -count=1 -run TestReleaseArchives -v ./packaging
