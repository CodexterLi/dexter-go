# AGENTS.md

This file guides AI coding assistants (Claude Code, Codex and others) working in this repository. It holds only the facts and rules you need every time; explanations, examples and how each feature works are in `docs/`, starting from "Where to look". The full code standard is in `docs/dev/01-代码规范/`. `CLAUDE.md` is a single line, `@AGENTS.md`, that imports this file: the rules are written here only, never a second copy in `CLAUDE.md`.

## Overview

This is a Go backend scaffold: the template new projects start from (`make new-project`). <!-- scaffold-only -->
Dexter is a Go backend with two runtime units by default, `api + worker`, built on a DDD layered architecture, with gRPC between services, wallet sign-in, JWT authentication, WebSocket real-time messaging and blockchain event listening. Once business boundaries become clear, add standalone services with `make new-service <service-name>`.

This repository provides:

- `api`: the public API entry point, with HTTP, WebSocket, the gRPC server, users, authentication, API keys and notifications.
- `worker`: an example background process; it currently listens for blockchain events and notifies `api` over gRPC.
- `pkg`: base capabilities shared across services, such as configuration, logging, errors, HTTP responses, database, Redis, JWT and wallet signature verification.
- `pkg/proto/gen`: the module of generated Protobuf code.

Stack: Go workspace (go.work and every module on go 1.27.4), Gin, gRPC, Protobuf/buf, PostgreSQL/pgx/sqlc, Redis, go-ethereum, Zap, Viper, OpenTelemetry. Dependencies are wired by hand (`internal/bootstrap/assemble.go`), with no dependency injection framework.

**Language: documents under `docs/` are in Chinese** (the descriptions in `docs/api/*.yaml` included); **everything else is in English**: code comments (GoDoc, inline comments, TODOs, proto/SQL/Makefile/YAML/shell comments), scripts, configuration, `AGENTS.md`, READMEs outside `docs/`, and commit messages. `README.md` is in English and `README.zh-CN.md` is its Chinese mirror; keep the two in sync.

This is settled for the scaffold and for every project created from it: write in English, without asking. <!-- scaffold-only -->
<!-- project-only: This is settled: new code and comments are written in English too, without asking. -->

## Where to look

`docs/` is not loaded automatically. Before you touch an area, read the matching document:

| To understand | Read |
| --- | --- |
| How the system is built: runtime units, directories, layers, external dependencies, architecture decisions | `docs/architecture.md` |
| Structure, what may go into pkg | `docs/dev/01-代码规范/01-项目结构与包拆分.md` |
| Layers, the two forms of Application | `docs/dev/01-代码规范/02-分层架构.md` |
| Naming, size, error handling, what is forbidden, concurrency | `docs/dev/01-代码规范/03-命名与代码风格.md` |
| URLs, the unified response, middleware, OpenAPI and the shared contract | `docs/dev/01-代码规范/04-HTTP与API.md` |
| Database, cache, background jobs, logging, configuration | `docs/dev/01-代码规范/05-数据日志与配置.md` |
| Comments, tests, performance | `docs/dev/01-代码规范/06-注释测试与性能.md` |
| Tooling (generator commands such as `new-domain` and `new-service`) | `docs/dev/01-代码规范/07-工具链.md` |
| How to install, run and test locally | `docs/dev/02-本地开发.md` |
| The sign-in core: sessions and tokens, wallet sign-in, Passkey, API keys | `docs/features/认证/` |
| MCP tools and their OAuth authorization; adding a tool; connecting clients and troubleshooting | `docs/features/MCP/`; code standard 3.6; `docs/dev/03-MCP接入与排查.md` |
| Rate limiting, tracing and metrics | `docs/features/限流/`, `docs/features/可观测性/` |
| Users, notifications, on-chain listening | The matching directory under `docs/features/` |
| The HTTP API (single source of truth), the parts of the public API that must stay stable | `docs/api/openapi.yaml`, `docs/api/contract.yaml` |
| How docs are categorized, which document to update after a code change | `docs/README.md` |

## Docs

Docs live in `docs/`; how they are categorized and written is in `docs/README.md`. When you change code, update the docs in the same change, not later:

- Behavior changed: update the matching document under `docs/features/`. A new business domain: write a new one.
- An endpoint added, changed or removed: update `docs/api/` (change `openapi.yaml` first, see "Rules that must hold").
- A change visible downstream: add a line to this month's file in `docs/changelog/`.
- Before wrapping up, run `make docs-check` (`make lint` runs it too); the work isn't done until it passes.

Keep `README.md` (English) and `README.zh-CN.md` (Chinese) in sync: when commands, directories or public capabilities change, update both.

## Common commands

| Command | Purpose |
| --- | --- |
| `make help` | List all commands |
| `make install-tools` | Install air, buf, sqlc, golangci-lint |
| `make mod` | Sync the workspace and the dependencies of every module |
| `make run api` / `make run worker` | Start the given service with hot reload |
| `make proto` | Generate Protobuf code under `pkg/proto` |
| `make sqlc` | Generate type-safe data access code from `sqlc.yaml` |
| `make fmt` | Run `go fmt` and `golangci-lint fmt` on `pkg`, `pkg/proto/gen` and every service (import groups ordered per code standard 5.2, configured in `.golangci.yml`) |
| `make lint` | Run `golangci-lint` on `pkg`, `pkg/proto/gen` and every service |
| `make test` | Run the tests of the shared packages and every service (including the tests that keep the API spec and the shared contract in sync); tests that need a real database are skipped without `TEST_DATABASE_URL` |
| `make test-db` | Start a throwaway PostgreSQL container, run the tests that need a real database (repositories, transactions, the wiring startup test), then remove it |
| `make contract-check` | Compare `docs/api/contract.yaml` with the copies in the four other repositories in sibling directories (the other backend scaffolds, `dexter-vite` and `dexter-frontend`) <!-- scaffold-only --> |
| `make style-check` | Compare the two code-standard chapters shared with `dexter-full`, whose master copy is here (`make lint` runs it too) <!-- scaffold-only --> |
| `make docs-check` | Check `docs/` against the code: categories, stale paths, endpoints and business domains with no docs. Uses the dx-docs skill's check; skipped when it isn't installed |
| `make build-all` | Build every service |
| `make build SERVICE=api` | Build the given service |
| `make clean` | Remove each service's `bin/` and `tmp/` |
| `make init-sql` | Run `migrations/*.sql` in file-name order to initialize an external PostgreSQL (each file has its own transaction and can be rerun; schema changes to deployed databases go through `migrations/upgrades/`) |
| `make jwt-key` | Generate a token signing key (Ed25519) and print it with its public key, key ID and single-line form (`services/api/cmd/jwtkey`) |
| `make new-service payment-service` | Add a service to this workspace: a lean skeleton (layers, hand wiring, middleware chain, health check, tests) |
| `make new-domain order` | Generate a business domain in the api service from its `CREATE TABLE` in `migrations/` (sqlc, repository, service, DTO, handler, routes, tests, OpenAPI); when there is no table yet, write a starter migration first |
| `make new-project NAME=shop DIR=../shop` | Create a new project from this scaffold: copy, rename, `git init` (optional `MODULE=`, `TITLE=`) <!-- scaffold-only --> |
| `make check-new-project` | Create a new project in a temporary directory and check that no trace of the scaffold is left in it (`make lint` runs it too) <!-- scaffold-only --> |
| `make standalone-service NAME=indexer DIR=../other/services/indexer` | Create, in another repository, a standalone service that carries its own dependencies (optional `MODULE=`, `WITH="infra/database"`) <!-- scaffold-only --> |
| `make standalone-package DIR=../other/services/indexer WITH=infra/database` | Add `pkg/` base packages to such a service later <!-- scaffold-only --> |
| `make deps-check` / `make deps-upgrade` / `make deps-upgrade-patch` | Check/upgrade the dependencies of every module |
| `cd deploy/<unit> && docker compose up -d` | Deploy one runtime unit on a single host (`traefik`/`api`/`worker`/`postgres`/`redis`, see `deploy/`) |

Development tools are called from `~/go/bin` by default, e.g. `~/go/bin/air`, `~/go/bin/sqlc`, `~/go/bin/golangci-lint`. After upgrading Go, rerun `make install-tools`: type-checking tools such as golangci-lint must be built with a toolchain no older than the modules' `go` directive, or they can't load the code.

## Architecture and layers

Two runtime units: `api` (HTTP, WebSocket, gRPC server; authentication, users, API keys, notifications, MCP) and `worker` (listens for on-chain events and notifies `api` over gRPC). A flat mono-repo: each module has its own `go.mod`, aggregated by `go.work` at the root: `pkg` (`dexter/pkg`), `pkg/proto/gen` (`dexter/pkg/proto`), `services/api`, `services/worker`.

Inside a service, dependencies follow responsibility; never upward or across layers:

| Layer | Responsibility | May depend on | Must not depend on |
| --- | --- | --- | --- |
| Transport (`internal/transport`) | Request parsing, response building, error mapping, DTOs | Application, Domain | Infrastructure |
| Application (`internal/application`) | Business rules, cross-domain orchestration, transaction boundaries | Domain, shared base utilities | Concrete types of Transport and Infrastructure |
| Domain (`internal/domain`) | Entities, value objects, repository interfaces, domain errors | Standard library, shared base utilities | Any other layer |
| Infrastructure (`internal/infrastructure`) | Implements Domain interfaces: database, cache, external services | Domain, `pkg/infra` | Upper-layer code |
| Bootstrap (`internal/bootstrap`) | Loads configuration, wires by hand | All of the above | Business rules |

- By default, don't split off a service just for a new module: while the business still lives in one deployment unit, split packages by application / domain inside `api/internal`.
- Application has two forms, with no separate `service` directory layer: a single domain uses `Service` (interface + unexported implementation + `NewService`); work across domains or inside a transaction uses `{Business}UseCase` + `txManager.WithTx`. A Service doesn't get other application Services injected; when a UseCase depends on another application package, it defines a narrow interface in its own package, injected by bootstrap.
- Wiring is by hand: construct a new component in `InitializeApp` in `bootstrap/assemble.go`, after the things it depends on, without bringing in a dependency injection framework; when you add a component, add a request that goes through it to `bootstrap/assemble_test.go`.
- Code goes into `pkg` only when all three hold: at least 2 services actually use it, its behavior must be byte-for-byte identical across services, and it carries no service's business state. No `main` packages under `pkg`.

## Rules that must hold

The reasons, examples and regression tests behind each rule are in the documents listed under "Where to look".

### HTTP

- Responses go only through `dexter/pkg/http/response`: a success returns the object itself, not wrapped in `data`; no `gin.H`, no direct `c.JSON()`, no hand-built error bodies in handlers.
- Handlers only parse parameters, call application, map errors and respond. Hand business and infrastructure errors to the ErrorHandler with `_ = c.Error(err)`; don't answer every error with 404.
- Register a new domain sentinel error in `toAppError` in `middleware/error_handler.go`, or clients get a 500.
- Error `reason`s are defined in one place, `pkg/core/errors/codes.go`, in UPPER_SNAKE_CASE; once released they are never renamed or reused. All text in responses is in English; no numeric business codes.
- A validation failure is always 400 / `INVALID_REQUEST`: `response.BadRequest(c, validator.FormatValidationError(err))`.
- An empty list returns `[]`, not `null`; pointer fields in responses carry `omitempty`; pagination uses `dto/common.PageRequest` and `PageResponse`.
- Order for changing an endpoint: change `docs/api/openapi.yaml` first, then the routes and DTOs, then `make test`. Register new DTOs in `router/openapi_test.go`. When running `go test` directly, add `-count=1`: the test cache doesn't see YAML changes.
- `docs/api/contract.yaml` is the part of the public API that must stay stable, and the contract tests check against it: changing it changes the public agreement, so think about the callers first.
- `docs/api/contract.yaml` is byte-for-byte identical across the scaffold repositories: change one, copy it to the others, run `make contract-check`. <!-- scaffold-only -->
- The response shape of `GET /health` is an agreement shared with the frontend and the gateway: for a new dependency, add a probe in `bootstrap.ProvideHealthHandler`; don't change the shape.

### Middleware and authentication

- The middleware chain is registered globally with `r.Use` in `router.Setup`; don't go back to appending it per route (CORS preflights would get 404). For a new response header the frontend needs to read, add it to `exposedHeaders` in `middleware/cors.go`.
- `recover()` must be called directly by the deferred function; wrapped in a helper it always returns nil.
- Authentication middleware (token, API key, MCP) answers 401 only for credential problems; other errors (database, session store failures) go to the ErrorHandler as 500, or during a backend outage clients would treat valid sessions as expired and sign out.
- Every sign-in method opens its session through `Start` in `application/session`: it doesn't sign tokens itself or touch the `SessionStore`. A new sign-in method is a new application package that depends on the narrow `SessionStarter` interface defined in that package. After a successful sign-in, it calls `user.Service.RecordLogin` through the narrow `LoginRecorder` interface defined in that package, not the repository's `UpdateLastLogin` directly.
- Tokens are signed and verified only through `pkg/auth/jwt`; don't call a JWT library directly anywhere else. When rotating keys, put the old public key in `jwt.previous_public_keys`, not in `jwt.trusted_public_keys`.
- One token purpose maps to one `session.Kind`; tokens of different Kinds are not interchangeable. A new purpose gets a new Kind.
- The wallet sign-in message is generated by the server and can be tried only once: don't let the client decide what the user signs, and don't relax "single use".
- `passkey.rp_id` can't change once any user has registered.
- `/mcp` accepts only API keys and tokens the user granted through OAuth; **it does not accept browser session tokens**, don't add them back. Tools always run as the authenticated user and never take a parameter naming a user; tool names don't change; add tools per code standard 3.6, and settle the authorization scope before adding the first tool that changes data.
- MCP's OAuth: don't redirect to `redirect_uri` before confirming that `client_id` exists and that `redirect_uri` is one it registered; pending consent requests and authorization codes are deleted as they are taken; don't relax the address check when fetching client metadata for development convenience.
- When the rate limiter errors or times out, let the request through and log it. Behind a reverse proxy, `server.trusted_proxies` must be set. For a new endpoint that issues tokens, add `limited` on its route.
- A new inbound adapter opens its own span. Spans carry no request headers, query strings, request bodies or parameter values, so every value in SQL uses a placeholder. Business code logs with `logger.Ctx(ctx)`.

### Data and runtime

- Default to pgx + sqlc + explicit SQL; no ORM. Queries go in `sqlc/queries/*.sql`; run `make sqlc` after changing them.
- Primary keys are UUIDv7 generated in the application, assigned by the repository on Create.
- Repositories only access data and translate database errors into domain sentinel errors; application and handlers don't depend on sqlc-generated types. Transaction boundaries are in UseCases; repositories use `database.GetQuerier(ctx, pool)`.
- Repository and transaction manager tests run against a real PostgreSQL (`dbtest.New`, `make test-db`); don't mock pgx.
- One table per schema script; schema changes to deployed databases go through `migrations/upgrades/`.
- Redis keys are defined in one place, the domain's `cache.go`; don't build literals in business flows. Don't cache secrets or full tokens in plain text.
- Background goroutines need a shutdown path, and their errors are never silently dropped. Jobs with an irreversible external side effect before the DB claim are deployed as a single replica.
- Configuration goes through `Load` in `pkg/core/config`. Any field can be set by an environment variable (`database.password` → `DATABASE_PASSWORD`); passwords don't go into config files. For new configuration, update the example config, the deployment config and the docs too.

### Generators

- New business domain: write the `CREATE TABLE` script in `migrations/` first, then `make new-domain <name>`. Don't delete or move the `// +scaffold:` markers; the generator finds its insertion points by them.
- The shape a table must have and what gets generated: see `docs/dev/01-代码规范/07-工具链.md`.
- A project created by `make new-project` keeps no trace of the scaffold: lines or sections that belong only to the scaffold carry the `scaffold-only` marker, and wording a new project needs instead is written as `<!-- project-only: … -->`; the rules are in chapter 13 of the same document. After changing the scaffold's docs or comments, run `make check-new-project`. <!-- scaffold-only -->

## Code style and tests

The full standard is in `docs/dev/01-代码规范/`; here is what comes up most:

- Chapters 4 and 5 (`03-命名与代码风格.md`) and chapters 10–12 (`06-注释测试与性能.md`) of the standard are byte-for-byte identical with `dexter-full`, and the master copy is here: when changing either, change it here first, copy it over unchanged, and run `make style-check`. <!-- scaffold-only -->

- Size guidelines: functions 50 lines, files 500 lines, line width 120, 5 parameters, 4 levels of nesting. These are reminders, not hard limits; don't chop a linear flow apart to hit a line count.
- Naming: package names are lower case and match the directory; `Service` interface + unexported `service` + `NewService`, or `{Business}UseCase`; `{Domain}Handler`; unexported `{domain}Repository` (the constructor returns the domain interface); constructors in bootstrap that read and validate configuration take the `Provide` prefix.
- Errors: check right after the call, wrap with `fmt.Errorf("context: %w", err)`; match with `errors.Is` and `errors.AsType[T]`, not `==` or type assertions.
- No `init()` (except registering drivers), no `panic` (except unrecoverable initialization), no mutable globals, no naked `return`; no hard-coded environment-specific configuration, secrets or addresses; logs never carry passwords, tokens, private keys or full API keys.
- Imports in three groups: standard library, this project, third party. Keep comments brief, write GoDoc for exported symbols, number the steps of complex flows.
- Test names are `Test + function name/Type_Method + scenario`; prefer table-driven tests, written as Arrange / Act / Assert; don't depend on execution order or share mutable state.
- Don't wait for async flows with `time.Sleep` and the like: use `testing/synctest`; end-to-end HTTP / WebSocket tests use `httptest.NewTestServer`.
- No real external calls, except in the data access layer; in-memory implementations shared by several test packages go in `internal/testkit/`.
- Coverage targets: Domain 90%, Application 80%, Handler 70%.

## Development conventions

- After every Go change, run `make fmt` and `make lint`; usually `make fmt` first, then `make lint`.
- Changes touching business logic, API behavior, data models, messages, chain listening, security and authentication, or shared packages should run `make test`.
- After adding or changing sqlc queries, you must run `make sqlc`, then `make fmt`, `make lint` and `make test`.
- If a command can't be run because of the environment or dependencies, say why explicitly in your reply.
- Before adding shared logic, look for an existing implementation first; prefer reusing the patterns this repository already has, and don't introduce duplicate utility functions.
- Don't create abstractions in advance because they "might be needed later". Abstract only when there is real reuse, a boundary to isolate, or a drop in complexity.
- When complex business logic involves several business modules, external systems, state transitions or multi-step transactions, a suitable design pattern may be introduced, such as Facade, Strategy, Factory, State Machine, Unit of Work, Domain Event, Saga/Process Manager.
- A design pattern must serve the current complexity, and you must be able to say what problem it solves, e.g. isolating change, reducing branching, unifying transaction boundaries, lowering coupling or improving testability.
- Business flows that span several services or business modules should have a clear orchestration layer; don't let HTTP routes chain several repositories or external calls directly.
- Stable constants such as fixed protocol values, error reasons, Redis key prefixes and permission names should be defined in one place in the owning module, not scattered across business flows.
- Don't make uncontrolled blocking I/O calls in async or concurrent code; external calls need timeouts, cancellation and error handling.

## Boundaries

- Before committing, always ask the user whether they want a commit; once the user explicitly asks for a commit, pushing is allowed too by default, without asking again.
- On the default branch, create a branch first, unless the user explicitly asks to commit on the current branch.
- Commit messages use a Conventional Commit prefix + an English description; the prefix must be one of the types `feat:`, `fix:`, `docs:`, `refactor:`, `chore:` and so on.
- A simple change can use a one-line commit message, e.g. `fix: localize B-side error responses`.
- A non-trivial change uses the multi-line format: first line `type: English title`, then a blank line, then English `- ` bullets listing the key changes, with file or module names in backticks.
- For a problem located and fixed starting from a GitHub issue, close that issue on GitHub once the fix is verified, and note the fixing commit and the verification commands in the closing comment.
- Synchronous calls between services prefer gRPC; asynchronous calls go through events; a shared database is not a channel between services, and standalone services have clear table permissions and boundaries.
- gRPC between services gets authentication, encryption and trace propagation from `pkg/grpc/grpcutil`: servers use `ServerOptions` (one server span per call, then the interceptor chain: panic recovery → service token check, for both unary and streaming calls), clients use `DialOptions` (one client span per call, automatically carrying `authorization: Bearer <token>` and `traceparent`). Don't write `grpc.NewServer()` or `insecure.NewCredentials()` directly. `grpc.auth_token` is the token shared by caller and callee: in release mode `api` refuses to start without a token of at least 32 characters (`bootstrap.ProvideGRPCServer`), and `worker` is configured with the same value. `grpc.tls` is optional: without it the token travels in plain text, fit only for a private network; a server with `ca_file` configured uses mutual TLS.
- When changing the architecture description, commands, directories or service boundaries, update this file in the same change (`CLAUDE.md` only imports this file and needs no change); changes to the code standard also update `docs/dev/01-代码规范/`.
- Before adding to this file, ask whether every session needs to know it: if it's a rule, write one sentence and point to `docs/`; explanations, examples and mechanisms go in `docs/`. Keep this file under 200 lines.
