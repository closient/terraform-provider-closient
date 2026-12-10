# Terraform provider for Closient.
#
# Set GO to point at your installation if `go` is not on PATH
# (e.g. GO=$HOME/.local/go/bin/go).
GO ?= go
BINARY := terraform-provider-closient
VERSION ?= dev

.PHONY: help build install test testacc lint fmt vet docs clean

help:
	@echo "build     compile the plugin binary"
	@echo "install   build into GOBIN for a dev_overrides workflow"
	@echo "test      unit tests (no credentials, no network)"
	@echo "testacc   acceptance tests (needs TF_ACC + CLOSIENT_* env, see README)"
	@echo "lint      gofmt check + go vet"
	@echo "fmt       rewrite files with gofmt"
	@echo "docs      regenerate docs/ with tfplugindocs"

build:
	$(GO) build -ldflags "-X main.version=$(VERSION)" -o $(BINARY) .

install:
	$(GO) install -ldflags "-X main.version=$(VERSION)" .

test:
	$(GO) test ./... -timeout 120s

# TF_ACC gates these; without it every acceptance test skips. -count=1 defeats
# the test cache, which must never serve a stale result for a suite that talks
# to a live API.
testacc:
	TF_ACC=1 $(GO) test ./internal/provider/ -v -count=1 -run '^TestAcc' -timeout 30m

lint: vet
	@unformatted=$$(gofmt -l .); \
	if [ -n "$$unformatted" ]; then \
		echo "gofmt needed on:"; echo "$$unformatted"; exit 1; \
	fi

fmt:
	gofmt -w .

vet:
	$(GO) vet ./...

# Regenerates docs/ from the schema plus examples/.
#
# tfplugindocs is pinned as a Go tool dependency (see the `tool` directive in
# go.mod) rather than fetched with @latest, so a new upstream release cannot
# silently change the generated output and turn the CI drift check red.
# Requires a `terraform` binary on PATH — tfplugindocs shells out to it for the
# schema dump.
docs:
	$(GO) tool tfplugindocs generate --provider-name closient

clean:
	rm -f $(BINARY)
