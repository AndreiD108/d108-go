CONTRACT ?= ../d108

.PHONY: test lint sync-contract

test:
	go test ./...

# Writes the format fixes, then lints.
lint:
	golangci-lint fmt --diff ./... ; golangci-lint fmt ./... && golangci-lint run ./...

# Copy the corpus and the schema from the contract repo.
sync-contract:
	cp $(CONTRACT)/golden/cases.json internal/golden/cases.json
	cp $(CONTRACT)/schema/log-line.schema.json internal/golden/log-line.schema.json
	cp $(CONTRACT)/golden/secrets.json secrets/testdata/secrets.json
