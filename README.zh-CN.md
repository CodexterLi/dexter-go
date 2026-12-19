# Dexter

[English](README.md) | 简体中文

一个 Go 后端脚手架，起新项目用的模板。 <!-- scaffold-only -->
Go 后端，默认采用 **api + worker** 两个运行单元，适合从单 API 服务和少量后台任务起步；未来业务边界变清晰后，再通过 `make new-service <service-name>` 新增独立 service。

> [docs/](docs/README.md) 下的项目文档用中文，`docs/api/*.yaml` 里的说明文字也是；代码和注释用英文。

## 项目结构

```text
dexter-go/
├── deploy/                      # 单机部署配置（traefik/api/worker/postgres/redis 各自独立 compose）
├── docs/                        # 项目文档，入口 docs/README.md；dev/01-代码规范/（代码规范）、api/（接口规范 openapi.yaml、共享契约 contract.yaml）
├── go.work                      # Go Workspace
├── Makefile                     # 顶层开发命令
├── migrations/                  # PostgreSQL 初始化 SQL
├── pkg/                         # 跨服务共享基础库
├── scripts/                     # 开发脚本
├── sqlc.yaml                    # sqlc 代码生成配置
└── services/
    ├── api/             # 对外 API：HTTP / WebSocket / gRPC
    └── worker/                  # 后台 Worker：链监听、异步任务等
```

文档按固定的分类放在 `docs/`，入口是 [docs/README.md](docs/README.md)。

## 运行单元

- `api`：默认对外入口，包含钱包登录、JWT、API Key、用户、通知、WebSocket 和 gRPC server。
- `worker`：后台进程示例，当前用于监听区块链事件，并通过 gRPC 通知 `api`。
- `pkg`：只放跨服务复用的基础能力，例如配置、日志、错误、HTTP 响应、PostgreSQL、Redis、Redis Streams、JWT 和钱包签名验证。

默认不要因为一个新模块就拆 service。业务仍在同一个部署单元内时，优先在 `api/internal` 内按 domain/service/application 分层；只有出现独立部署、独立扩缩容、独立权限边界或清晰的跨服务契约时，再新增 service。

## 常用命令

| 命令 | 用途 |
| --- | --- |
| `make help` | 查看所有命令 |
| `make install-tools` | 安装 air、buf、sqlc、golangci-lint |
| `make mod` | 同步 workspace 和所有模块依赖 |
| `make run api` | 热重载启动 `api` |
| `make run worker` | 热重载启动 `worker` |
| `make proto` | 生成 Protobuf 代码 |
| `make sqlc` | 生成 sqlc 数据访问代码 |
| `make fmt` | 格式化所有模块 |
| `make lint` | 运行 golangci-lint |
| `make test` | 运行所有测试 |
| `make test-db` | 起一个一次性的 PostgreSQL 容器，跑需要真实数据库的测试（repository、事务、组装的启动测试） |
| `make build-all` | 编译所有服务 |
| `make init-sql` | 执行 `migrations/*.sql` 初始化外部 PostgreSQL |
| `make jwt-key` | 生成一把令牌签名密钥（Ed25519），打印公钥、密钥 ID 和单行形式 |
| `make new-service payment-service` | 新增独立 service |
| `make new-domain order` | 按 `migrations/` 里的建表语句生成一个业务域：sqlc、repository、service、DTO、handler、路由、测试和 OpenAPI |
| `make new-project NAME=shop DIR=../shop` | 从这个脚手架创建一个新项目（拷贝、改名、`git init`） <!-- scaffold-only --> |
| `make check-new-project` | 检查建出来的新项目里没有脚手架的痕迹 <!-- scaffold-only --> |
| `make standalone-service NAME=indexer DIR=../other/services/indexer` | 在别的仓库里建一个自带依赖的独立服务 <!-- scaffold-only --> |

## 快速开始

```bash
make install-tools
make mod
make proto
make run api
```

`worker` 需要有效的链 RPC 和合约地址：

```bash
make run worker
```

## 部署

生产部署配置在 `deploy/`，按运行单元拆成独立 compose 项目，共用 Docker 网络 `dexter-network`：

| 目录 | 运行单元 | 说明 |
| --- | --- | --- |
| `deploy/traefik/` | 反向代理 | 80/443 入口、Let's Encrypt 证书；负责创建 `dexter-network` |
| `deploy/api/` | API | 从镜像仓库拉取镜像，挂载 `deploy/api/config.yaml` |
| `deploy/worker/` | Worker | 同上，挂载 `deploy/worker/config.yaml` |
| `deploy/postgres/` | 自建 PostgreSQL | 数据放命名卷，端口只绑定回环地址 |
| `deploy/redis/` | 自建 Redis | ACL 用户 + RDB/AOF，端口只绑定回环地址 |

`api`/`worker` 通过服务名 `postgres`、`redis` 访问自建基础设施。`.github/workflows/deploy.yml` 负责构建推送镜像、rsync `deploy/` 到服务器的 `/srv/dexter-go` 并按变更单元 `docker compose up -d`；`postgres/`、`redis/` 由人工启停，首次部署步骤见各目录内 README。

本地开发不使用 Compose，直接 `make run api` / `make run worker` 热重载启动，数据库和 Redis 地址配置在 `services/<service>/config/config.yaml`。

## 反向代理

Gin 默认如果信任所有代理，`ClientIP()` 可能被伪造的 `X-Forwarded-For` 影响。默认设置：

```yaml
server:
  trusted_proxies: []
  trusted_platform: ""
```

部署到 Nginx、Traefik、云负载均衡或 CDN 后，按实际网络填写可信代理 IP/CIDR；使用 Cloudflare、Fly.io、Google App Engine 时可设置 `trusted_platform`。

## 配置与环境变量

`api` 和 `worker` 各自读取 `services/<service>/config/config.yaml`（部署时是挂载进容器的 `deploy/<service>/config.yaml`）。
配置里的任意项都可以用环境变量设置，YAML 里写没写这个 key 都一样；变量名是 key 路径大写、`.` 换成 `_`：

```bash
JWT_PRIVATE_KEY=... DATABASE_PASSWORD=... REDIS_PASSWORD=... SERVER_PORT=18080 make run api
GRPC_API_SERVICE_ADDR=api:50051 make run worker
```

这样密钥不必写进提交的配置文件，甚至不必在文件里留一个空位。环境变量优先于 YAML；空的环境变量视为未设置。

## 令牌签名

令牌是 EdDSA（Ed25519）签名的 JWT，带 `iss`、`sub`（用户 ID）、`exp`、`iat`、`token_type`。只有 `api` 持有私钥；
其它服务用 `GET /.well-known/jwks.json` 里的公钥在本地验签，不共享密钥，也不用每个请求回调 `api`。

- 开发时不用准备：`api` 第一次启动会在 `services/api/config/jwt.dev.pem`（已 git-ignore）生成一把并一直复用。
- 生产环境（`server.mode: release`）没有合法密钥就拒绝启动：`make jwt-key` 生成一把，把打印出的单行形式放进 `JWT_PRIVATE_KEY`，
  或把 PEM 文件挂进容器并设置 `jwt.private_key_file`。`deploy/api/config.yaml` 里的 `change-me` 是占位，必须替换。
- 换密钥会让已签发的令牌失效；要平滑轮换，把旧公钥放进 `jwt.trusted_public_keys`，等旧令牌过期后再删。
- 新增的 service 只验签：配置同一个 `jwt.issuer`，把 `api` 的公钥放进 `jwt.trusted_public_keys`，用 `pkg/auth/jwt` 的 `NewVerifier` 验。

## 登录、会话与限流

- **会话**：每次登录是一个存在 Redis 里的会话，令牌用 `sid` 指向它。登出（`POST /api/v1/auth/logout`）、登出所有设备
  （`POST /api/v1/auth/logout-all`）之后令牌立即失效。refresh token 只能用一次，每次续期换新的；旧的再次出现会让整个会话作废。
  access token 默认 30 分钟有效：只拿公钥验签的其它服务看不到吊销，所以它不能长。
- **钱包登录**：Sign-In with Ethereum（EIP-4361）。服务端生成消息，前端原样交给钱包签名，每条消息只能用一次。
  `siwe.domain` / `siwe.uri` 要填前端的域名，钱包会拿它和发起签名的页面比对。
- **Passkey**：已有账号的附加登录方式（WebAuthn）。`passkey.rp_id` 填前端域名，一旦有人注册就不要再改。
- **限流**：按客户端 IP 计数（`rate_limit`），登录类接口另有更严的额度，超出返回 429。部署在反向代理后要配
  `server.trusted_proxies`，否则所有人共用代理的 IP。
- **可观测性**：OpenTelemetry。trace ID 总是生成、传递（HTTP 头、gRPC metadata、Stream 消息）并写进日志；
  `telemetry.enabled: true` 加上 `telemetry.endpoint`（collector 的 OTLP/HTTP 地址）后，HTTP、gRPC、PostgreSQL、Redis 的 span
  和请求耗时、连接池、runtime 指标会导出。本地看效果可以起一个带界面的 collector，例如
  `docker run --rm -p 3000:3000 -p 4318:4318 grafana/otel-lgtm`，再把 `endpoint` 设成 `http://localhost:4318`。
- **MCP**：`POST /mcp` 把服务能力作为工具提供给 AI agent（`mcp.enabled`），示例工具见
  `services/api/internal/transport/mcp/tools.go`。agent 有两种接入方式：用户自己的 API Key，或 OAuth 授权。
  本服务自己就是 `/mcp` 的 OAuth 2.1 授权服务器（`mcp.oauth`，按 MCP 授权规范 2026-07-28）：客户端从 `401` 响应发现它，
  把用户带到同意页，拿到只对 `/mcp` 有效的令牌。客户端要么在 `mcp.oauth.clients` 里预先登记，
  要么用 Client ID Metadata Document 表明身份；没有动态注册。浏览器的登录会话不能直接访问 `/mcp`。
- **服务间 gRPC**：`worker` 调 `api` 时带 `grpc.auth_token`（两边配同一个值，`openssl rand -hex 32` 生成）；release 模式下 `api`
  没有令牌就拒绝启动。跨主机部署时打开 `grpc.tls`。

## 数据库和缓存配置

数据库层默认使用 PostgreSQL + pgx + sqlc，不内置 ORM。SQL 写在服务自己的 `internal/infrastructure/persistence/sqlc/queries/*.sql` 中，`make sqlc` 会生成类型安全的数据访问代码到 `internal/infrastructure/persistence/sqlc/db/`。`postgres` repository 仍是 domain 和 sqlc 的 adapter，业务层不要直接依赖 sqlc 生成类型；只有项目需要模型关联、自动迁移或插件生态时，再引入 GORM/Ent 等 ORM。

PostgreSQL 可选配置：

```yaml
database:
  require_auth: "" # 生产环境可设为 "scram-sha-256"
```

Redis 可选配置：

```yaml
redis:
  protocol: 0          # 0=go-redis 默认值，2=RESP2，3=RESP3
  read_buffer: 0       # 0=go-redis 默认 32KiB
  write_buffer: 0      # 0=go-redis 默认 32KiB
  disable_identity: false
```

## 初始化数据库

`make init-sql` 会按文件名顺序执行 `migrations/*.sql`，需要本机安装 PostgreSQL client `psql`。

```bash
DATABASE_URL="postgres://postgres:password@localhost:5432/dexter_db?sslmode=disable" make init-sql
```

也可以使用 `DB_*` 环境变量：

```bash
DB_HOST=localhost DB_PORT=5432 DB_USER=postgres DB_PASSWORD=password DB_NAME=dexter_db make init-sql
```

## 服务间通信

```mermaid
flowchart LR
    clients["Clients"] -- "HTTP / WebSocket" --> api["api"]
    chain["Blockchain"] -- "events" --> worker["worker"]
    worker -- "gRPC" --> api
```

- 同步跨进程调用优先走 gRPC。
- 异步流程优先走 Redis Streams 或领域事件。
- 不使用共享数据库作为服务间通信通道。
- 独立 service 应有明确数据表权限和边界。

## 分层约定

```text
Transport      HTTP/gRPC/WebSocket handler、DTO、响应映射
Application    跨领域/跨 service 编排
Service        单领域业务逻辑
Domain         Entity、Value Object、Repository 接口
Infrastructure Repository 实现、数据库、缓存、外部服务
```

复杂业务如果需要组合多个 service，放在 `internal/application`；不要在 handler 中直接串联多个 repository 或外部调用。

<!-- scaffold-only:begin -->
## 用它起一个新项目

```bash
make new-project NAME=acme-shop DIR=~/code/acme-shop MODULE=github.com/acme/shop TITLE="Acme Shop"
```

`DIR` 里得到脚手架的一份拷贝（不含 git 忽略的本地配置、密钥和构建产物），改名、`git init`；脚手架本身不变。`MODULE` 默认用 `NAME`，`TITLE` 默认由 `NAME` 得到。
新项目里不留脚手架的任何痕迹：项目名、Go 模块路径、错误 `domain`、镜像和库名都换成新项目的，只属于脚手架的段落和命令不拷，`docs/changelog/` 和各篇 feature 文档的变更史从空的开始。规则和标记的写法见 [`docs/dev/01-代码规范/`](docs/dev/01-代码规范/07-工具链.md) 第 13 章；改了脚手架的文档或注释后跑 `make check-new-project`。然后在新项目里：

```bash
make install-tools && make proto && make test
```

还要自己看一遍的：配置和 `deploy/` 里的域名（已换成 `example.com`）、数据库名、CORS 来源、镜像仓库，并在 `README.md`、`AGENTS.md`、`docs/product/` 里写上这个项目是做什么的。
<!-- scaffold-only:end -->

## 新增业务域

先设计表，再生成：

```bash
$EDITOR migrations/004_orders.sql   # 建表：id、user_id、你的列、created_at、updated_at
make new-domain order               # 按这些列生成各层代码、测试和 OpenAPI
make fmt && make lint && make test && make test-db
```

生成的是一个归属于用户的资源（创建、分页列表、读取、修改、删除），字段来自表的列。支持的列类型、必填和可空的规则、哪些列不会生成，见 `docs/dev/01-代码规范/07-工具链.md`。还没有表时直接 `make new-domain order` 也行：它先写一份带占位列的起始迁移脚本。

<!-- scaffold-only:begin -->
## 在别的仓库里加一个服务

仓库不是从这个脚手架建出来的，但想在里面加一个按这套架构写的服务：

```bash
make standalone-service NAME=indexer DIR=~/code/exchange/services/indexer
```

得到一个自成一体的 Go 模块：`make new-service` 的那套精简骨架（分层、手写组装、中间件链、统一的错误格式、`/health`、测试），加上它用到的 `pkg/` 基础包的拷贝，以及它自己的 `go.mod`、`Dockerfile` 和讲规则的 `AGENTS.md`（`CLAUDE.md` 只导入它）。没有登录内核，也不动那个仓库的其它文件。

一开始就要数据库时加 `WITH="infra/database"`；以后再要：

```bash
make standalone-package DIR=~/code/exchange/services/indexer WITH="infra/database"
```
<!-- scaffold-only:end -->

## 新增服务

```bash
make new-service payment-service
make mod
```

新增 service 后，根据需要补充：

- `go.work`
- `deploy/<service>/`（独立 compose 与 `config.yaml`）
- `pkg/proto` 契约
- README 和 AGENTS.md

## 技术栈

| 组件 | 技术 |
| --- | --- |
| HTTP | Gin |
| RPC | gRPC |
| 契约 | Protobuf / buf |
| 数据库 | PostgreSQL + pgx + sqlc |
| 缓存/事件 | Redis / Redis Streams |
| 日志 | Zap |
| 配置 | Viper |
| 依赖组装 | 手写（`internal/bootstrap/assemble.go`），不用依赖注入框架 |
| WebSocket | coder/websocket |
| Web3 | go-ethereum |

## License

MIT
