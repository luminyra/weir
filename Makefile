GO ?= go
# An application: what is left uncovered is mostly process-level failure
# paths. Coverage counts the integration tests, which need Docker or
# WEIR_TEST_DATABASE_URL.
COVER_MIN ?= 87
SDK_COVER_MIN ?= 95
COUNT ?= 10
# The modules beside weir's own: the SDK, the meter it gives till/sdk/usage,
# and a test of the SDK under the model vendors' SDKs. ../go.work lists the
# first two; the last requires the SDK beside it and is not released.
SDK_MODULES := sdk sdk/meter
SDK_TESTS := sdk/integration

# Inside the Luminyra workspace, build against the local libraries in
# ../go.work; a standalone checkout uses the versions in go.mod.
WORKSPACE := $(abspath $(dir $(lastword $(MAKEFILE_LIST)))../go.work)
export GOWORK ?= $(if $(wildcard $(WORKSPACE)),$(WORKSPACE),off)

.DEFAULT_GOAL := help
.PHONY: help fmt fmt-check tidy vet fix test sdk-cover integration cover check vuln bench build run image web web-check catalog

help: ## List targets
	@awk 'BEGIN { FS = ":.*## " } /^[a-z-]+:.*## / { printf "  %-12s %s\n", $$1, $$2 }' $(MAKEFILE_LIST)

fmt: ## Format Go files
	gofmt -w .

fmt-check: ## Check formatting
	@test -z "$$(gofmt -l .)"

TIDY = GOWORK=off $(GO) mod tidy -diff

tidy: ## Verify module metadata against the selected dependencies
	@set -e; for dir in . $(SDK_MODULES) $(SDK_TESTS); do (cd "$$dir" && $(TIDY)); done

vet: ## Run static analysis, integration tests included
	$(GO) vet ./...
	$(GO) vet -tags=integration ./...
	@set -e; for dir in $(SDK_MODULES); do (cd "$$dir" && $(GO) vet ./...); done
	cd $(SDK_TESTS) && GOWORK=off $(GO) vet ./...

fix: ## Fail if go fix would change a file in any module (the CI gate)
	@status=0; for mod in $$(find . -name go.mod -not -path './.git/*' | sort); do \
		dir=$$(dirname "$$mod"); work="$$GOWORK"; [ "$$dir" != ./$(SDK_TESTS) ] || work=off; \
		out=$$(cd "$$dir" && GOWORK="$$work" $(GO) fix -diff ./...); \
		if [ -n "$$out" ]; then printf '%s\n' "$$out"; status=1; fi; \
	done; exit $$status

test: ## Run the unit tests of every module
	$(GO) test -count=1 ./...
	@set -e; for dir in $(SDK_MODULES); do (cd "$$dir" && $(GO) test -count=1 ./...); done
	cd $(SDK_TESTS) && GOWORK=off $(GO) test -count=1 ./...

sdk-cover: ## Test the SDK modules with the race detector and check their coverage
	@set -eu; tmp=$$(mktemp -d); trap 'rm -r "$$tmp"' EXIT; \
	for dir in $(SDK_MODULES); do \
		(cd "$$dir"; $(GO) test -race -shuffle=on -count=1 -coverprofile="$$tmp/cover" ./...; \
		$(GO) tool cover -func="$$tmp/cover" | awk -v dir="$$dir" -v min="$(SDK_COVER_MIN)" '/^total:/ { print dir " coverage: " $$NF " (minimum " min "%)"; found = 1; pass = $$NF+0 >= min } END { exit !(found && pass) }'); \
	done
	cd $(SDK_TESTS) && GOWORK=off $(GO) test -race -count=1 ./...

integration: ## Run unit and integration tests against a disposable PostgreSQL
	./scripts/integration.sh "$(GO)"

cover: ## Verify coverage of unit and integration tests with the race detector
	@set -eu; tmp=$$(mktemp -d); trap 'rm -r "$$tmp"' EXIT; \
	./scripts/integration.sh "$(GO)" -shuffle=on -coverpkg=./... -coverprofile="$$tmp/cover"; \
	$(GO) tool cover -func="$$tmp/cover" | awk -v min="$(COVER_MIN)" '/^total:/ { print; exit ($$NF+0 < min) }'

vuln: ## Scan for reachable vulnerabilities
	govulncheck ./...
	@set -e; for dir in $(SDK_MODULES); do (cd "$$dir" && govulncheck ./...); done
	cd $(SDK_TESTS) && GOWORK=off govulncheck -test ./...

check: fmt-check tidy vet fix sdk-cover cover ## Run the repository checks

catalog: ## Regenerate the built-in model presets from LiteLLM and models.dev; review the diff
	GOWORK=off $(GO) run scripts/catalog.go

bench: ## Benchmark the hot paths
	$(GO) test -run='^$$' -bench=. -benchmem -count=$(COUNT) ./internal/...

web: ## Build the web console into web/dist, a static site deployed apart from weir
	cd web && pnpm install --frozen-lockfile && pnpm build

web-check: ## Lint, type check, test and build the web console
	cd web && pnpm install --frozen-lockfile && pnpm lint && pnpm types:check && pnpm test && pnpm build

build: ## Build bin/weir
	CGO_ENABLED=0 $(GO) build -trimpath -o bin/weir ./cmd/weir

run: ## Run weir with the configuration file CONFIG, examples/weir.toml by default
	$(GO) run ./cmd/weir serve -config $(or $(CONFIG),examples/weir.toml)

image: ## Build the weir image from the workspace root, using go.work
	docker build --build-arg GOPROXY="$$($(GO) env GOPROXY)" -f Dockerfile -t weir:dev ..
