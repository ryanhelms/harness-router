GO ?= go
PYTHON ?= python3
export GOWORK := off

.PHONY: build test bench release dist thin check-release
build:
	CGO_ENABLED=0 $(GO) build -mod=readonly -trimpath -buildvcs=false -ldflags="-s -w" -o bin/harness-router ./cmd/harness-router

CODEGEN_FLAGS := -schema sdk/schema -conformance sdk/conformance -out sdk/go

test:
	$(GO) run -mod=readonly ./sdk/tools/codegen $(CODEGEN_FLAGS) -check
	$(GO) test -mod=readonly -race ./...
	$(GO) vet -mod=readonly -tags no_images ./...
	$(GO) test -mod=readonly -race -tags no_images ./cmd/harness-router
	cd sdk/go && $(GO) test -mod=readonly -race ./...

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
	$(GO) test -mod=readonly -count=1 -run '^TestRevocationListValid$$' -v ./internal/kernel/revocation
