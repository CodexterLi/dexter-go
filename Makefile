.PHONY: help build build-all test clean mod fmt lint \
        proto sqlc install-tools \
        deps-check deps-upgrade deps-upgrade-patch \
        new-service new-domain init-sql jwt-key run docs-check test-db
.PHONY: contract-check style-check new-project check-new-project standalone-service standalone-package  # scaffold-only

# Auto-discover all service directories under services/ and workspace module directories
SERVICES := $(shell find ./services -maxdepth 1 -mindepth 1 -type d | sed 's|./services/||' | sort)
MODULE_DIRS := ./pkg ./pkg/proto/gen $(shell find ./services -maxdepth 1 -mindepth 1 -type d | sort)

# Default target - show help
help:
	@echo "━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━"
	@echo "  Dexter Microservices Project Commands"
	@echo "━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━"
	@echo ""
	@echo "🚀 Service development:"
	@echo "  make run <service>    - Run a service (hot reload)"
	@echo "  Available services: $(SERVICES)"
	@echo ""
	@echo "🏗️  Build:"
	@echo "  make build-all        - Build all services"
	@echo "  make build SERVICE=<name> - Build a specific service"
	@echo ""
	@echo "🧪 Testing and tools:"
	@echo "  make test             - Run all tests"
	@echo "  make test-db          - Run the tests that need PostgreSQL against a throwaway container"
	@echo "  make proto            - Generate Protobuf code"
	@echo "  make sqlc             - Generate sqlc data access code"
	@echo "  make install-tools    - Install dev tools (air, buf, sqlc, golangci-lint)"
	@echo "  make fmt              - Format code"
	@echo "  make lint             - Lint code"
	@echo "  make contract-check   - Compare docs/api/contract.yaml with sibling scaffold checkouts"  # scaffold-only
	@echo "  make style-check      - Compare the code-standard chapters shared with dexter-full"  # scaffold-only
	@echo "  make docs-check       - Check docs/ against the code (uses the dx-docs skill; skipped without it)"
	@echo "  make clean            - Clean build artifacts"
	@echo "  make init-sql         - Run migrations/*.sql to initialize the database"
	@echo "  make jwt-key          - Print a new token signing key (Ed25519) with its public key and single-line form"
	@echo ""
	@echo "📦 Dependency management:"
	@echo "  make deps-check       - Check for available updates"
	@echo "  make deps-upgrade     - Upgrade all dependencies"
	@echo ""
	@echo "🆕 Create a service:"
	@echo "  make new-service <name>    - Add a new service to this project"
	@echo "  make new-domain <name> [plural] - Generate a business domain in the api service (e.g. make new-domain order)"
	@echo "  make new-project NAME=shop DIR=../shop [MODULE=github.com/you/shop] - Create a new project from this scaffold"  # scaffold-only
	@echo "  make check-new-project     - Create a project in a temporary directory and check it carries no trace of the scaffold"  # scaffold-only
	@echo "  make standalone-service NAME=indexer DIR=../other/services/indexer - Create a service that carries its shared packages, for another repository"  # scaffold-only
	@echo "  make standalone-package DIR=../other/services/indexer WITH=infra/database - Add shared packages to such a service"  # scaffold-only
	@echo ""

#━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━
# Service development
#━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━

run:
	@service="$(filter-out $@,$(MAKECMDGOALS))"; \
	if [ -z "$$service" ]; then \
		echo "❌ Please specify a service name"; \
		echo "Usage: make run <service>"; \
		echo "Available services: $(SERVICES)"; \
		exit 1; \
	fi; \
	if [ ! -d "services/$$service" ]; then \
		echo "❌ Service not found: $$service"; \
		echo "Available services: $(SERVICES)"; \
		exit 1; \
	fi; \
	echo "🚀 Starting $$service..."; \
	cd "services/$$service" && ~/go/bin/air

#━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━
# Build
#━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━

build-all:
	@echo "📦 Building all services..."
	@for svc in $(SERVICES); do \
		echo "  → $$svc"; \
		$(MAKE) -C services/$$svc build; \
	done
	@echo "✅ All services built"

build:
ifdef SERVICE
	@cd services/$(SERVICE) && make build
else
	@echo "Usage: make build SERVICE=api"
endif

#━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━
# Testing and tools
#━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━

proto:
	@echo "📝 Generating Protobuf code..."
	@cd pkg/proto && buf generate
	@echo "✅ Protobuf code generated"

sqlc:
	@echo "🗄️  Generating sqlc data access code..."
	@~/go/bin/sqlc generate
	@echo "✅ sqlc code generated"

install-tools:
	@echo "📦 Installing dev tools..."
	@go install github.com/air-verse/air@latest
	@go install github.com/bufbuild/buf/cmd/buf@latest
	@go install github.com/sqlc-dev/sqlc/cmd/sqlc@latest
	@go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@latest
	@echo "✅ Tools installed"

# -count=1 turns the test cache off. The cache only notices changes to files inside
# the module being tested, and the API spec and the shared contract (docs/api/*.yaml)
# live outside every module: with the cache on, editing only those files would leave
# the tests that compare them with the code reporting a stale "ok".
test:
	@echo "🧪 Running tests..."
	@for mod in $(MODULE_DIRS); do \
		echo "  → $$mod"; \
		(cd $$mod && go test -count=1 -v ./...) || exit 1; \
	done
	@echo "✅ Tests finished"

# The repositories and the transaction manager are tested against a real
# PostgreSQL: a throwaway container, removed afterwards. `make test` skips
# these tests unless TEST_DATABASE_URL points at a server.
test-db:
	@./scripts/test-db.sh

fmt:
	@echo "📝 Formatting code..."
	@for mod in $(MODULE_DIRS); do \
		echo "  → $$mod"; \
		(cd $$mod && go fmt ./... && ~/go/bin/golangci-lint fmt ./...); \
	done
	@echo "✅ Formatting finished"

lint:
	@echo "🔍 Linting code..."
	@for mod in $(MODULE_DIRS); do \
		echo "  → $$mod"; \
		(cd $$mod && ~/go/bin/golangci-lint fmt --diff ./... && ~/go/bin/golangci-lint run ./...) || exit 1; \
	done
	@$(MAKE) --no-print-directory docs-check
	@$(MAKE) --no-print-directory check-new-project  # scaffold-only
	@$(MAKE) --no-print-directory style-check  # scaffold-only
	@echo "✅ Linting finished"

clean:
	@echo "🧹 Cleaning build artifacts..."
	@for svc in $(SERVICES); do \
		rm -rf services/$$svc/bin/ services/$$svc/tmp/; \
	done
	@echo "✅ Clean finished"

init-sql:
	@python3 scripts/init_sql.py

# Prints a new Ed25519 token signing key (PEM on stdout; public key, key ID and the
# single-line form for JWT_PRIVATE_KEY on stderr). Write to a file instead:
#   cd services/api && go run ./cmd/jwtkey -out <file>
jwt-key:
	@cd services/api && go run ./cmd/jwtkey -one-line

#━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━
# Dependency management
#━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━

mod:
	@echo "🔄 Syncing dependencies..."
	@for mod in $(MODULE_DIRS); do \
		echo "  → $$mod"; \
		(cd $$mod && go mod tidy); \
	done
	@go work sync
	@echo "✅ Dependencies synced"

deps-check:
	@echo "🔍 Checking for available dependency updates..."
	@for mod in $(MODULE_DIRS); do \
		echo "  → $$mod"; \
		(cd $$mod && go list -m -u all | grep '\[' || true); \
	done

deps-upgrade:
	@echo "⬆️  Upgrading all dependencies..."
	@for mod in $(MODULE_DIRS); do \
		echo "  → $$mod"; \
		(cd $$mod && go get -u ./... && go mod tidy); \
	done
	@go work sync
	@echo "✅ Dependencies upgraded"

deps-upgrade-patch:
	@echo "⬆️  Upgrading dependencies (patch versions only)..."
	@for mod in $(MODULE_DIRS); do \
		echo "  → $$mod"; \
		(cd $$mod && go get -u=patch ./... && go mod tidy); \
	done
	@go work sync
	@echo "✅ Dependencies upgraded"

#━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━
# Create a service
#━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━

new-service:
	@./scripts/new-service.sh $(filter-out $@,$(MAKECMDGOALS))

# Generates a business domain in the api service: migration, sqlc queries,
# repository, application service, DTOs, handler, routes, tests and the
# OpenAPI entries (services/api/cmd/newdomain).
new-domain:
	@go run ./services/api/cmd/newdomain $(filter-out $@,$(MAKECMDGOALS))

# scaffold-only:begin
# Creates a new project from this scaffold in DIR: a copy of the working tree
# (nothing git ignores), renamed throughout, with a fresh git repository.
#   make new-project NAME=shop DIR=../shop [MODULE=github.com/you/shop] [TITLE="Shop"]
new-project:
	@test -f scripts/new_project.py || { echo "new-project runs in the scaffold; this project was created from it"; exit 1; }
	@python3 scripts/new_project.py --name "$(NAME)" --dir "$(DIR)" $(if $(MODULE),--module "$(MODULE)") $(if $(TITLE),--title "$(TITLE)")

# Creates a project in a temporary directory and fails if anything of the
# scaffold is left in it (scripts/new_project.py --check).
check-new-project:
	@python3 scripts/new_project.py --check

# Creates the skeleton of `make new-service` as a Go module of its own in DIR,
# carrying a copy of the shared packages it uses: for a repository that is not
# this one. WITH names more packages under pkg/ to carry.
#   make standalone-service NAME=indexer DIR=../other/services/indexer [MODULE=github.com/you/other/services/indexer] [WITH="infra/database"]
standalone-service:
	@test -f scripts/standalone_service.py || { echo "standalone-service runs in the scaffold; this project was created from it"; exit 1; }
	@python3 scripts/standalone_service.py new --name "$(NAME)" --dir "$(DIR)" $(if $(MODULE),--module "$(MODULE)") --with "$(WITH)"

# Adds shared packages (and what they need) to a service made by standalone-service.
#   make standalone-package DIR=../other/services/indexer WITH="infra/database auth/jwt"
standalone-package:
	@test -f scripts/standalone_service.py || { echo "standalone-package runs in the scaffold; this project was created from it"; exit 1; }
	@python3 scripts/standalone_service.py add --dir "$(DIR)" --with "$(WITH)"
# scaffold-only:end

# Catch-all for extra arguments
%:
	@:

# Checks docs/ against the code: the layout, paths that no longer exist, routes
# and business domains that have no document. It uses the checker of the
# dx-docs skill when that is installed for one of the agents, and is skipped
# otherwise, so a machine without the skill is not blocked.
DOCS_PY := $(firstword $(wildcard \
	$(HOME)/.claude/skills/dx-docs/scripts/docs.py \
	$(HOME)/.agents/skills/dx-docs/scripts/docs.py \
	$(HOME)/.gemini/config/skills/dx-docs/scripts/docs.py))

docs-check:
	@if [ -n "$(DOCS_PY)" ]; then python3 "$(DOCS_PY)" check --strict; \
	else echo "docs-check skipped: the dx-docs skill is not installed"; fi

# scaffold-only:begin
# Compares the code-standard chapters that the Go scaffolds share byte for byte (dexter-go holds
# the master, dexter-full a copy); absent siblings are skipped. make lint runs it too.
STYLE_SHARED := docs/dev/01-代码规范/03-命名与代码风格.md docs/dev/01-代码规范/06-注释测试与性能.md
style-check:
	@status=0; for repo in dexter-go dexter-full; do \
		[ -d "../$$repo/docs" ] || continue; \
		for f in $(STYLE_SHARED); do \
			cmp -s "$$f" "../$$repo/$$f" || { echo "❌ $$f differs from ../$$repo/$$f"; status=1; }; \
		done; \
	done; [ $$status -eq 0 ] && echo "✅ shared code-standard chapters match"; exit $$status
# scaffold-only:end

# scaffold-only:begin
# Compares docs/api/contract.yaml with the copies in sibling scaffold checkouts.
# The file must be byte-identical in every backend scaffold; absent siblings are skipped.
contract-check:
	@status=0; for repo in dexter-full dexter-go dexter-python dexter-vite dexter-frontend; do \
		f=../$$repo/docs/api/contract.yaml; \
		[ -f "$$f" ] || continue; \
		if cmp -s docs/api/contract.yaml "$$f"; then echo "✅ same as $$repo"; \
		else echo "❌ differs from $$f"; status=1; fi; \
	done; exit $$status
# scaffold-only:end
