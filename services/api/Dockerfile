# Build stage
FROM golang:1.27-alpine AS builder

WORKDIR /build

# The image build copies only this service and shared packages; no workspace.
ENV GOWORK=off

# Copy shared packages
COPY pkg ./pkg

# Copy service code
COPY services/api ./services/api

WORKDIR /build/services/api

# Download dependencies
RUN go mod download

# Build
RUN CGO_ENABLED=0 GOOS=linux go build -o api ./cmd/server/

# Runtime stage
FROM alpine:3.24

WORKDIR /app

# Install timezone data
RUN apk --no-cache add ca-certificates tzdata

# Copy the binary from builder
COPY --from=builder /build/services/api/api .

# Create config directory (config files are mounted via docker-compose volumes)
RUN mkdir -p ./config

EXPOSE 8080 50051

CMD ["./api"]
