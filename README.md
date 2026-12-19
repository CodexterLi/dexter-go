# Dexter

English | [简体中文](README.zh-CN.md)

A Go backend scaffold: the template new projects start from. <!-- scaffold-only -->
A Go backend with two runtime units by default, **api + worker**: a good fit for starting out with a single API service and a few background jobs. Once business boundaries become clear, add standalone services with `make new-service <service-name>`.

> Project docs under [docs/](docs/README.md) are written in Chinese, and so are the descriptions in `docs/api/*.yaml`; code and comments are in English.

## Project Structure

```text
dexter-go/
├── deploy/                      # Single-host deployment config (traefik/api/worker/postgres/redis, each its own compose)
├── docs/                        # Project docs, entry point docs/README.md; dev/01-代码规范/ (code style guide), api/ (API spec openapi.yaml, shared contract contract.yaml)
├── go.work                      # Go Workspace
├── Makefile                     # Top-level dev commands
├── migrations/                  # PostgreSQL init SQL
├── pkg/                         # Base libraries shared across services
├── scripts/                     # Dev scripts
├── sqlc.yaml                    # sqlc code generation config
└── services/
    ├── api/             # Public API: HTTP / WebSocket / gRPC
    └── worker/                  # Background worker: chain listener, async jobs, etc.
```

Docs live in `docs/` under fixed categories; the entry point is [docs/README.md](docs/README.md).

## Runtime Units

- `api`: the default public entry point: wallet login, JWT, API keys, users, notifications, WebSocket and the gRPC server.
- `worker`: an example background process; it currently listens for blockchain events and notifies `api` over gRPC.
- `pkg`: only base capabilities reused across services, such as config, logging, errors, HTTP responses, PostgreSQL, Redis, Redis Streams, JWT and wallet signature verification.

By default, don't split off a service just for a new module. While the business still lives in one deployment unit, prefer layering it by domain/service/application inside `api/internal`; add a service only when you need independent deployment, independent scaling, a separate permission boundary, or a clear cross-service contract.

## Common Commands

| Command | Purpose |
| --- | --- |
| `make help` | List all commands |
| `make install-tools` | Install air, buf, sqlc, golangci-lint |
| `make mod` | Sync the workspace and the dependencies of every module |
| `make run api` | Start `api` with hot reload |
| `make run worker` | Start `worker` with hot reload |
| `make proto` | Generate Protobuf code |
| `make sqlc` | Generate sqlc data access code |
| `make fmt` | Format every module |
| `make lint` | Run golangci-lint |
| `make test` | Run all tests |
| `make test-db` | Start a throwaway PostgreSQL container and run the tests that need a real database (repositories, transactions, the startup test of the wiring) |
| `make build-all` | Build every service |
| `make init-sql` | Run `migrations/*.sql` to initialize an external PostgreSQL |
| `make jwt-key` | Generate a token signing key (Ed25519) and print its public key, key ID and single-line form |
| `make new-service payment-service` | Add a standalone service |
| `make new-domain order` | Generate a business domain from the table definitions in `migrations/`: sqlc, repository, service, DTO, handler, routes, tests and OpenAPI |
| `make new-project NAME=shop DIR=../shop` | Create a new project from this scaffold (copy, rename, `git init`) <!-- scaffold-only --> |
| `make check-new-project` | Check that a newly created project carries no trace of the scaffold <!-- scaffold-only --> |
| `make standalone-service NAME=indexer DIR=../other/services/indexer` | Create a standalone service that carries its own dependencies in another repository <!-- scaffold-only --> |

## Quick Start

```bash
make install-tools
make mod
make proto
make run api
```

`worker` needs a valid chain RPC endpoint and contract address:

```bash
make run worker
```

## Deployment

Production deployment config lives in `deploy/`, split into one compose project per runtime unit, all sharing the Docker network `dexter-network`:

| Directory | Runtime unit | Notes |
| --- | --- | --- |
| `deploy/traefik/` | Reverse proxy | Entry on 80/443, Let's Encrypt certificates; creates `dexter-network` |
| `deploy/api/` | API | Pulls the image from the registry, mounts `deploy/api/config.yaml` |
| `deploy/worker/` | Worker | Same as above, mounts `deploy/worker/config.yaml` |
| `deploy/postgres/` | Self-hosted PostgreSQL | Data in a named volume, port bound to loopback only |
| `deploy/redis/` | Self-hosted Redis | ACL user + RDB/AOF, port bound to loopback only |

`api`/`worker` reach the self-hosted infrastructure by the service names `postgres` and `redis`. `.github/workflows/deploy.yml` builds and pushes the images, rsyncs `deploy/` to `/srv/dexter-go` on the server, and runs `docker compose up -d` for each changed unit; `postgres/` and `redis/` are started and stopped by hand, and the first-deployment steps are in the README of each directory.

Local development doesn't use Compose: start with hot reload via `make run api` / `make run worker`; the database and Redis addresses are configured in `services/<service>/config/config.yaml`.

## Reverse Proxy

If Gin trusts every proxy, as it does by default, `ClientIP()` can be swayed by a forged `X-Forwarded-For`. The defaults:

```yaml
server:
  trusted_proxies: []
  trusted_platform: ""
```

When deployed behind Nginx, Traefik, a cloud load balancer or a CDN, fill in the trusted proxy IPs/CIDRs for your actual network; on Cloudflare, Fly.io or Google App Engine you can set `trusted_platform`.

## Configuration and Environment Variables

`api` and `worker` each read `services/<service>/config/config.yaml` (when deployed, `deploy/<service>/config.yaml` mounted into the container).
Any config item can be set with an environment variable, whether or not the key appears in the YAML; the variable name is the key path in upper case, with `.` replaced by `_`:

```bash
JWT_PRIVATE_KEY=... DATABASE_PASSWORD=... REDIS_PASSWORD=... SERVER_PORT=18080 make run api
GRPC_API_SERVICE_ADDR=api:50051 make run worker
```

That way secrets never have to go into a committed config file, not even as an empty placeholder. Environment variables take precedence over YAML; an empty environment variable counts as unset.

## Token Signing

Tokens are JWTs signed with EdDSA (Ed25519) and carry `iss`, `sub` (the user ID), `exp`, `iat` and `token_type`. Only `api` holds the private key;
other services verify signatures locally with the public keys from `GET /.well-known/jwks.json`: no shared secret, and no call back to `api` on every request.

- Development: nothing to set up. On its first start `api` generates a key at `services/api/config/jwt.dev.pem` (git-ignored) and reuses it from then on.
- Production (`server.mode: release`) refuses to start without a valid key: generate one with `make jwt-key` and put the printed single-line form in `JWT_PRIVATE_KEY`,
  or mount the PEM file into the container and set `jwt.private_key_file`. The `change-me` in `deploy/api/config.yaml` is a placeholder and must be replaced.
- Changing the key invalidates the tokens already issued; to rotate smoothly, put the old public key in `jwt.trusted_public_keys` and remove it once the old tokens have expired.
- A new service only verifies: configure the same `jwt.issuer`, put `api`'s public key in `jwt.trusted_public_keys`, and verify with `NewVerifier` from `pkg/auth/jwt`.

## Login, Sessions and Rate Limiting

- **Sessions**: every login is a session stored in Redis, and the tokens point to it with `sid`. After logout (`POST /api/v1/auth/logout`) or logout from all devices
  (`POST /api/v1/auth/logout-all`) the tokens stop working at once. A refresh token works only once, and each refresh hands out a new one; an old one that shows up again voids the whole session.
  An access token is valid for 30 minutes by default: other services that verify with the public key alone can't see revocations, so it can't live long.
- **Wallet login**: Sign-In with Ethereum (EIP-4361). The server builds the message, the frontend hands it to the wallet unchanged for signing, and each message works only once.
  Set `siwe.domain` / `siwe.uri` to the frontend's domain; the wallet compares it with the page that asked for the signature.
- **Passkeys**: an additional way to sign in to an existing account (WebAuthn). Set `passkey.rp_id` to the frontend's domain, and don't change it once anyone has registered.
- **Rate limiting**: counted per client IP (`rate_limit`), with a stricter limit on the login endpoints; over the limit the API answers 429. Behind a reverse proxy, configure
  `server.trusted_proxies`, or everyone shares the proxy's IP.
- **Observability**: OpenTelemetry. A trace ID is always generated, propagated (HTTP headers, gRPC metadata, Stream messages) and written to the logs;
  with `telemetry.enabled: true` plus `telemetry.endpoint` (the collector's OTLP/HTTP address), the spans of HTTP, gRPC, PostgreSQL and Redis
  and the metrics for request duration, connection pools and the runtime are exported. To see it locally, start a collector with a UI, for example
  `docker run --rm -p 3000:3000 -p 4318:4318 grafana/otel-lgtm`, and set `endpoint` to `http://localhost:4318`.
- **MCP**: `POST /mcp` offers the service's capabilities as tools to AI agents (`mcp.enabled`); see the example tools in
  `services/api/internal/transport/mcp/tools.go`. An agent connects in one of two ways: the user's own API key, or OAuth authorization.
  The service is itself the OAuth 2.1 authorization server for `/mcp` (`mcp.oauth`, following the MCP authorization spec 2026-07-28): a client discovers it from a `401` response,
  sends the user to a consent page, and gets tokens that are valid only for `/mcp`. A client is either pre-registered in `mcp.oauth.clients`
  or identifies itself with a Client ID Metadata Document; there is no dynamic registration. The browser's login session can't access `/mcp` directly.
- **Inter-service gRPC**: `worker` sends `grpc.auth_token` when it calls `api` (set the same value on both sides, generated with `openssl rand -hex 32`); in release mode `api`
  refuses to start without the token. Turn on `grpc.tls` when deploying across hosts.

## Database and Cache Configuration

The database layer uses PostgreSQL + pgx + sqlc by default, with no built-in ORM. SQL lives in each service's own `internal/infrastructure/persistence/sqlc/queries/*.sql`, and `make sqlc` generates type-safe data access code into `internal/infrastructure/persistence/sqlc/db/`. The `postgres` repository remains the adapter between the domain and sqlc, and the business layer must not depend on the types sqlc generates; bring in an ORM such as GORM/Ent only when the project needs model associations, automatic migrations or a plugin ecosystem.

Optional PostgreSQL settings:

```yaml
database:
  require_auth: "" # can be set to "scram-sha-256" in production
```

Optional Redis settings:

```yaml
redis:
  protocol: 0          # 0=go-redis default, 2=RESP2, 3=RESP3
  read_buffer: 0       # 0=go-redis default of 32KiB
  write_buffer: 0      # 0=go-redis default of 32KiB
  disable_identity: false
```

## Initializing the Database

`make init-sql` runs `migrations/*.sql` in file name order; it needs the PostgreSQL client `psql` installed locally.

```bash
DATABASE_URL="postgres://postgres:password@localhost:5432/dexter_db?sslmode=disable" make init-sql
```

You can also use the `DB_*` environment variables:

```bash
DB_HOST=localhost DB_PORT=5432 DB_USER=postgres DB_PASSWORD=password DB_NAME=dexter_db make init-sql
```

## Inter-Service Communication

```mermaid
flowchart LR
    clients["Clients"] -- "HTTP / WebSocket" --> api["api"]
    chain["Blockchain"] -- "events" --> worker["worker"]
    worker -- "gRPC" --> api
```

- Prefer gRPC for synchronous cross-process calls.
- Prefer Redis Streams or domain events for asynchronous flows.
- Don't use a shared database as a communication channel between services.
- A standalone service should have clear table permissions and boundaries.

## Layering Conventions

```text
Transport      HTTP/gRPC/WebSocket handlers, DTOs, response mapping
Application    Cross-domain/cross-service orchestration
Service        Single-domain business logic
Domain         Entities, Value Objects, Repository interfaces
Infrastructure Repository implementations, database, cache, external services
```

Complex business logic that combines several services goes in `internal/application`; don't chain several repositories or external calls directly in a handler.

<!-- scaffold-only:begin -->
## Starting a New Project from It

```bash
make new-project NAME=acme-shop DIR=~/code/acme-shop MODULE=github.com/acme/shop TITLE="Acme Shop"
```

`DIR` gets a copy of the scaffold (without the local config, keys and build output git ignores), renamed and with `git init` run; the scaffold itself is not touched. `MODULE` defaults to `NAME`, and `TITLE` is derived from `NAME`.
Nothing of the scaffold is left in the new project: the project name, Go module paths, the error `domain`, image and database names all become the new project's; the sections and commands that only the scaffold needs are not copied, and `docs/changelog/` and the change history of each feature document start empty. The rules and how to write the markers are in chapter 13 of [`docs/dev/01-代码规范/`](docs/dev/01-代码规范/07-工具链.md); after changing the scaffold's docs or comments, run `make check-new-project`. Then, in the new project:

```bash
make install-tools && make proto && make test
```

Still to review yourself: the domains in the config and in `deploy/` (now `example.com`), the database name, CORS origins and the image registry; and say what the project is for in `README.md`, `AGENTS.md` and `docs/product/`.
<!-- scaffold-only:end -->

## Adding a Business Domain

Design the table first, then generate:

```bash
$EDITOR migrations/004_orders.sql   # create the table: id, user_id, your columns, created_at, updated_at
make new-domain order               # generate every layer's code, tests and OpenAPI from those columns
make fmt && make lint && make test && make test-db
```

What it generates is a resource owned by a user (create, paginated list, read, update, delete), with fields taken from the table's columns. For the supported column types, the rules for required and nullable, and which columns are not generated, see `docs/dev/01-代码规范/07-工具链.md`. Running `make new-domain order` before there is a table works too: it first writes a starter migration with placeholder columns.

<!-- scaffold-only:begin -->
## Adding a Service to Another Repository

For a repository that was not created from this scaffold, but that should get a service written in this architecture:

```bash
make standalone-service NAME=indexer DIR=~/code/exchange/services/indexer
```

You get a self-contained Go module: the lean skeleton of `make new-service` (layers, hand-written wiring, middleware chain, the unified error format, `/health`, tests), plus copies of the `pkg/` base packages it uses, and its own `go.mod`, `Dockerfile` and an `AGENTS.md` with the rules (`CLAUDE.md` only imports it). There is no login core, and no other file of that repository is touched.

If you need a database from the start, add `WITH="infra/database"`; to add it later:

```bash
make standalone-package DIR=~/code/exchange/services/indexer WITH="infra/database"
```
<!-- scaffold-only:end -->

## Adding a Service

```bash
make new-service payment-service
make mod
```

After adding a service, fill in as needed:

- `go.work`
- `deploy/<service>/` (its own compose and `config.yaml`)
- `pkg/proto` contracts
- README and AGENTS.md

## Tech Stack

| Component | Technology |
| --- | --- |
| HTTP | Gin |
| RPC | gRPC |
| Contracts | Protobuf / buf |
| Database | PostgreSQL + pgx + sqlc |
| Cache/Events | Redis / Redis Streams |
| Logging | Zap |
| Configuration | Viper |
| Dependency wiring | Hand-written (`internal/bootstrap/assemble.go`), no dependency injection framework |
| WebSocket | coder/websocket |
| Web3 | go-ethereum |

## License

MIT
