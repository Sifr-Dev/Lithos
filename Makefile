.PHONY: all build test race bench bench-go run fmt vet clean help

BIN_DIR ?= bin
ADDR ?= 127.0.0.1:27017
DATA ?= ./lithos-data
VERSION ?= 0.2.1
LDFLAGS ?= -s -w -X main.version=$(VERSION)

all: build

build:
	CGO_ENABLED=0 go build -trimpath -ldflags '$(LDFLAGS)' -o $(BIN_DIR)/lithosd ./cmd/lithosd
	CGO_ENABLED=0 go build -trimpath -ldflags '$(LDFLAGS)' -o $(BIN_DIR)/lithos ./cmd/lithos
	CGO_ENABLED=0 go build -trimpath -ldflags '$(LDFLAGS)' -o $(BIN_DIR)/lithos-bench ./cmd/lithos-bench

test:
	go test ./...

race:
	go test -race ./...

bench: build
	./$(BIN_DIR)/lithos-bench -docs 20000 -queries 300 -updates 2000 -deletes 2000 -sync always \
		-out benchmarks/results-always.md -json-out benchmarks/results.json

bench-go:
	go test ./internal/engine/ ./internal/bson/ -run XXX -bench . -benchtime=1000x -benchmem

run: build
	./$(BIN_DIR)/lithosd -dir $(DATA) -addr $(ADDR) -sync always

fmt:
	gofmt -w $$(find . -name '*.go' -not -path './.git/*')

vet:
	go vet ./...

clean:
	rm -rf $(BIN_DIR)

help:
	@echo "make build      build binaries"
	@echo "make test       run unit/integration tests"
	@echo "make race       run tests with the race detector"
	@echo "make bench      run the end-to-end benchmark"
	@echo "make bench-go   run Go microbenchmarks"
	@echo "make run        start lithosd on $(ADDR)"
