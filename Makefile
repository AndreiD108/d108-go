CONTRACT  ?= ../d108
GOTESTSUM := gotestsum --format pkgname-and-test-fails

.PHONY: help test test-integration test-race lint fmt tidy sync-contract

help: ## list the targets
	@awk -F':.*## ' '/^[a-z-]+:.*## /{printf "%-18s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

test: ## unit tests
	$(GOTESTSUM) ./...

test-integration: ## integration tests
	$(GOTESTSUM) -- -tags=integration ./...

test-race: ## tests with the race detector
	$(GOTESTSUM) -- -race -tags=integration ./...

lint: ## format, then lint
	golangci-lint fmt --diff ./... ; golangci-lint fmt ./... && golangci-lint run ./...

fmt: ## format
	golangci-lint fmt ./...

tidy: ## go mod tidy
	go mod tidy

sync-contract: ## copy the corpus, the schema and secrets.json from ../d108
	cp $(CONTRACT)/golden/cases.json internal/golden/cases.json
	cp $(CONTRACT)/schema/log-line.schema.json internal/golden/log-line.schema.json
	cp $(CONTRACT)/golden/secrets.json secrets/testdata/secrets.json
