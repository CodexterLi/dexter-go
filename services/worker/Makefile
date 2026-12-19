.PHONY: build run dev test clean

# Dev mode (hot reload)
dev:
	@~/go/bin/air

# Build
build:
	@echo "📦 Building worker..."
	@mkdir -p bin
	@go build -o bin/worker ./cmd/worker/
	@echo "✅ Done: bin/worker"

# Run
run:
	@go run ./cmd/worker/

# Run tests
test:
	@go test -v ./...

# Clean
clean:
	@rm -rf bin/
