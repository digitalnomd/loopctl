.PHONY: build test lint run-fake reset-demo clean

BINARY := bin/loopctl

build:
	go build -o $(BINARY) ./cmd/loopctl

test:
	go test -race ./...

lint:
	@if command -v golangci-lint >/dev/null 2>&1; then \
		golangci-lint run ./...; \
	else \
		echo "golangci-lint not found, falling back to go vet"; \
		go vet ./...; \
	fi

run-fake:
	go run ./cmd/loopctl run --fake

reset-demo:
	./scripts/seed-demo-repo.sh reset

clean:
	rm -rf bin
