.PHONY: build run dev test clean

# Dev mode (hot reload)
dev:
	@~/go/bin/air

# Build
build:
	@echo "📦 Building api..."
	@mkdir -p bin
	@go build -o bin/api ./cmd/server/
	@echo "✅ Done: bin/api"

# Run
run:
	@go run ./cmd/server/

# Run tests
test:
	@go test -v ./...

# Clean
clean:
	@rm -rf bin/

