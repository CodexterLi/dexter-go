#!/bin/bash

# Usage: make test-db
#
# Runs the tests that need a real PostgreSQL (the repositories, the
# transaction manager) against a throwaway container and removes it
# afterwards. Nothing outside the container is touched.
#
# To run them against a server of your own instead, skip this script:
#   TEST_DATABASE_URL=postgres://user:pass@host:5432/postgres make test
# Each test creates a database with a random name there and drops it again.

set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
IMAGE="${TEST_POSTGRES_IMAGE:-postgres:latest}"
NAME="dexter-test-db-$$"
PASSWORD="$(openssl rand -hex 16)"

cleanup() {
    docker rm -f "$NAME" >/dev/null 2>&1 || true
}
trap cleanup EXIT

echo "🐘 Starting a throwaway PostgreSQL ($IMAGE)..."
# Port 0: Docker picks a free one, bound to this machine only.
docker run -d --name "$NAME" -e POSTGRES_PASSWORD="$PASSWORD" -p 127.0.0.1:0:5432 "$IMAGE" >/dev/null

# Ready means the final server answers on TCP: the image first runs a
# temporary one for initialization, which only listens on its socket.
ready=false
for _ in $(seq 1 120); do
    if docker exec "$NAME" pg_isready -h 127.0.0.1 -U postgres -q 2>/dev/null; then
        ready=true
        break
    fi
    sleep 0.5
done
if [ "$ready" != true ]; then
    echo "❌ PostgreSQL did not become ready"
    docker logs "$NAME" 2>&1 | tail -n 20
    exit 1
fi

PORT="$(docker port "$NAME" 5432/tcp | head -n 1 | sed 's/.*://')"
export TEST_DATABASE_URL="postgres://postgres:${PASSWORD}@127.0.0.1:${PORT}/postgres?sslmode=disable"

echo "🧪 Running the database tests..."
cd "$ROOT_DIR"
status=0
for dir in pkg services/*/; do
    [ -f "$dir/go.mod" ] || continue
    # Only the packages that ask for a database (they import dbtest).
    packages="$(cd "$dir" && grep -rl --include='*_test.go' 'infra/database/dbtest"' . | xargs -n 1 dirname | sort -u | sed 's|^\./||; s|^|./|' || true)"
    [ -n "$packages" ] || continue
    echo "  → ${dir%/}"
    # shellcheck disable=SC2086
    (cd "$dir" && go test -count=1 $packages) || status=1
done

if [ "$status" -eq 0 ]; then
    echo "✅ Database tests passed"
else
    echo "❌ Database tests failed"
fi
exit "$status"
