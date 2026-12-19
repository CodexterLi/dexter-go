# 系统架构

> 一句话：Dexter 是一个 Go 后端，由对外的 `api` 和后台的 `worker` 两个运行单元组成，共用 `pkg/` 下的基础库。

系统怎么搭的唯一一份说明。每个业务域的细节在 [features/](features/)，这里只留总览。写代码要守的规则在 [dev/01-代码规范/](dev/01-代码规范/README.md)。

## 1. 总览

```mermaid
flowchart LR
    client["浏览器 / App"]
    agent["AI agent"]
    chain["链节点"]

    subgraph dexter["Dexter"]
        api["api"]
        worker["worker"]
    end

    pg[("PostgreSQL")]
    redis[("Redis")]
    otel["OpenTelemetry collector"]

    client -- "HTTP、WebSocket" --> api
    agent -- "POST /mcp" --> api
    chain -- "WebSocket RPC" --> worker
    worker -- "gRPC（服务令牌，可选 TLS）" --> api
    api --> pg
    api --> redis
    api -. "OTLP/HTTP（可选）" .-> otel
    worker -. "OTLP/HTTP（可选）" .-> otel
```

- `api` 是唯一对外的入口，也是唯一连 PostgreSQL 和 Redis 的单元。
- `worker` 不连数据库和 Redis：它订阅链上事件，收到后通过 gRPC 调 `api`。
- `api` 在 `GET /.well-known/jwks.json` 公开验签用的公钥，以后新增的服务拿它在本地验令牌，不持有签名密钥。
- 生产环境里 traefik 在 `api` 前面做 80/443 入口和证书。

## 2. 运行单元

| 单元 | 职责 | 入口 | 怎么部署 |
| --- | --- | --- | --- |
| `api` | HTTP 接口（`/api/v1`、`/health`、OAuth 端点）、给 AI agent 的 `/mcp`、WebSocket `/ws`、gRPC server | `services/api/cmd/server` | `deploy/api/`：镜像加挂载的 `config.yaml`；HTTP 8080 由 traefik 反代，gRPC 50051 只在内部网络 |
| `worker` | 监听链上支付事件，经 gRPC 通知 `api` | `services/worker/cmd/worker` | `deploy/worker/`：镜像加挂载的 `config.yaml`，没有对外端口 |

`deploy/` 下是五个独立的 compose 项目（`traefik`、`api`、`worker`、`postgres`、`redis`），共用 traefik 创建的 Docker 网络 `dexter-network`。`.github/workflows/deploy.yml` 在推送到 `testnet` 分支或手动触发时运行：按改动构建 `api` / `worker` 的 `linux/arm64` 镜像并推到镜像仓库，把 `deploy/` rsync 到服务器，再对有变化的单元执行 `docker compose up -d`。`postgres/` 和 `redis/` 由人工启停，步骤在各自目录的 README 里。

本地开发不用 Compose：`make run api` / `make run worker` 热重载启动，见 [dev/](dev/)。

## 3. 目录与模块边界

```text
.
├── go.work                 # workspace：./pkg、./pkg/proto/gen、./services/*
├── Makefile                # 顶层开发、测试、构建命令
├── sqlc.yaml               # sqlc 生成配置（schema 指向 migrations/）
├── pkg/                    # 跨服务共享基础库（独立 go.mod）
│   └── proto/gen/          # Protobuf 生成代码（独立 go.mod）
├── services/               # 每个服务一个目录，各有自己的 go.mod
│   ├── api/
│   └── worker/
├── migrations/             # 建表 SQL，一张表一个文件；upgrades/ 放已部署库的升级脚本
├── deploy/                 # 生产部署配置
├── scripts/                # 开发脚本（new-service.sh、init_sql.py、test-db.sh）
│                           # 另有 new_project.py、standalone_service.py：起新项目、给别的仓库建服务（scaffold-only）
└── docs/                   # 项目文档，入口是 docs/README.md
```

| 模块 | module 名 |
| --- | --- |
| `pkg/` | `dexter/pkg` |
| `pkg/proto/gen/` | `dexter/pkg/proto` |
| `services/<name>/` | `dexter/services/<name>` |

`api` 服务内部：

```text
services/api/
├── cmd/
│   ├── server/             # 服务入口：读 -config，组装，运行
│   ├── jwtkey/             # make jwt-key：生成令牌签名密钥
│   └── newdomain/          # make new-domain：按建表语句生成一个业务域
├── config/config.yaml      # 运行时配置
└── internal/
    ├── bootstrap/          # 手写组装（assemble.go）和 App 的启动、关闭
    ├── config/             # 配置结构
    ├── constants/          # context key、header 等服务级常量
    ├── transport/
    │   ├── http/           # dto/、handler/、middleware/、router/
    │   ├── grpc/           # gRPC server 与 handler
    │   ├── mcp/            # 给 AI agent 的 MCP 工具
    │   └── websocket/      # WebSocket hub 与 handler
    ├── application/        # 业务入口：session（会话内核）、每种登录方式一个包、各业务域
    ├── domain/             # 实体、Repository 接口、领域错误、缓存 key
    ├── infrastructure/
    │   ├── persistence/
    │   │   ├── postgres/   # Repository 实现
    │   │   ├── redisstore/ # 会话、一次性 challenge、限流计数
    │   │   └── sqlc/       # queries/*.sql 和生成的 db/
    │   ├── messaging/      # Redis Streams 的发布与消费
    │   └── external/       # 别的系统的客户端
    └── testkit/            # 测试共用的内存实现
```

`worker` 是扁平的功能包：`cmd/worker` 加 `internal/` 下的 `blockchain`、`client`、`bootstrap`、`config`。

边界：

- `pkg/` 只收至少两个服务实际在用、行为必须逐字节一致、不带任何服务业务状态的代码。准入门槛和各子包的定位见代码规范的 [2 包拆分规范](dev/01-代码规范/01-项目结构与包拆分.md)。
- 新业务默认加在 `services/api/internal` 里，按域分包。什么时候才拆出新服务，见代码规范的 [1.3 何时新增服务](dev/01-代码规范/01-项目结构与包拆分.md)。
- 服务之间同步调用走 gRPC，契约是 `pkg/proto`；异步走 Redis Streams。服务之间不共享数据库。

## 4. 分层与依赖方向

服务内部分四层，`bootstrap` 负责把它们装起来。实线箭头是依赖方向，虚线是 `bootstrap` 在启动时把实现交给使用方：

```mermaid
flowchart TB
    transport["Transport"] --> application["Application"]
    application --> domain["Domain"]
    infra["Infrastructure"] -- "实现接口" --> domain
    bootstrap["Bootstrap"] -. "注入实现" .-> application
```

| 层 | 职责 | 允许依赖 | 禁止依赖 |
| --- | --- | --- | --- |
| Transport | 请求解析、响应组装、DTO | Application、Domain | Infrastructure |
| Application | 业务入口收口：业务规则、跨领域编排、事务边界 | Domain、共享基础工具 | Transport、Infrastructure 具体类型 |
| Domain | Entity、Value Object、Repository 接口、领域错误 | 标准库、共享基础工具 | 任何其他层 |
| Infrastructure | 实现 Domain 接口：数据库、缓存、外部服务 | Domain、共享基础设施（pkg/infra） | 上层代码 |
| Bootstrap | 加载配置，把各层装起来 | Config、Application、Domain、Infrastructure、Transport | 业务规则 |

组装按依赖顺序写在一个函数里：配置和可观测性、数据库和 Redis 连接、repository 和 store、application、transport、路由。入站适配器有四种，都只调 application：HTTP、MCP、gRPC、WebSocket。各层怎么写、application 的两种形态，见代码规范的 [3 分层架构](dev/01-代码规范/02-分层架构.md)。

## 5. 数据与外部依赖

| 依赖 | 用来做什么 | 谁在用 | 挂了会怎样 |
| --- | --- | --- | --- |
| PostgreSQL | `users`、`passkeys`、`api_keys` 三张表 | `api` | 启动时连不上，`api` 拒绝启动；运行中 `/health` 答 503 |
| Redis | 会话、一次性 challenge、限流计数、缓存、通知用的 Stream | `api` | 启动时连不上，`api` 拒绝启动；运行中 `/health` 答 503。认证和限流各自怎么应对见 [会话与令牌](features/认证/01-会话与令牌.md)、[按 IP 限流](features/限流/01-按IP限流.md) |
| 链节点（WebSocket RPC） | 订阅合约事件 | `worker` | 见 [支付事件](features/链上监听/01-支付事件.md) |
| `api` 的 gRPC | `worker` 上报链上事件 | `worker` 调 `api` | 同上 |
| OAuth 客户端的元数据文档（外部 HTTPS 地址） | MCP 授权时识别没有预先登记的客户端 | `api` | 见 [OAuth 授权](features/MCP/02-OAuth授权.md) |
| OpenTelemetry collector（可选，`telemetry.enabled`） | 接收 span 和指标 | `api`、`worker` | 不影响请求；`enabled: true` 而 `endpoint` 为空或格式不对时拒绝启动 |

主键是应用层生成的 UUIDv7。建表脚本在 `migrations/`，表的说明见 [migrations/README.md](../migrations/README.md)。

## 6. 关键流程

**一次带登录态的 HTTP 请求**

1. 请求先到 `http.Server` 上的 mux：`/ws` 直接交给 WebSocket handler，其余进 Gin 引擎，外面包一个 server span。
2. 全局中间件依次执行：RequestID、Trace、Recovery、Logger、ErrorHandler、CORS、CSRF。它们是全局注册的，所以不匹配任何路由的 CORS 预检也会被处理。
3. `/api/v1` 下的路由先过限流，需要登录的再过认证：从 Cookie 或 `Authorization: Bearer` 取令牌，验签并确认会话还在。
4. handler 解析参数后调 application；application 通过 domain 里的接口读写，repository 把它落到 PostgreSQL。
5. 出错时 handler 把错误交给 ErrorHandler，由它统一答成错误体；领域错误在那里翻译成带 reason 的应用错误。

**登录**：钱包、passkey、MCP 的 OAuth 授权各自证明「这是谁」，最后都由会话内核开会话、签令牌。见 [features/认证/](features/认证/) 和 [features/MCP/](features/MCP/)。

**链上事件**：`worker` 收到合约事件后调 `api` 的 gRPC。`api` 这一侧的处理目前是占位：记录日志并回成功。见 [features/链上监听/](features/链上监听/)。

**实时通知**：`api` 消费 Redis Stream 里的通知，由 WebSocket hub 推给连接。往这条 Stream 发布的代码已有，但还没有调用方。见 [features/通知/](features/通知/)。

## 7. 架构决策

系统级的取舍。一个域之内的取舍写在对应 feature 文档的第 4 节。

| 日期 | 决定 | 为什么，以及为什么不选另一种 |
| --- | --- | --- |
| 未记录 | 默认只有 `api` 和 `worker` 两个运行单元，不因为多了一个模块就拆服务 | 从一个 API 服务加少量后台任务起步，业务边界清楚之后再拆。拆的信号是独立部署、独立扩缩容、独立权限边界或清晰的跨服务契约 |
| 2026-11-25 | 依赖组装手写在 `bootstrap/assemble.go`，不用依赖注入框架 | 按依赖顺序逐个构造、显式传参，缺了依赖是编译错误，新增一个域只多几行，也不需要代码生成 |
| 未记录 | 数据访问用 pgx + sqlc + 显式 SQL，不默认引入 ORM | SQL 看得见，生成的代码有类型。只有确实需要模型关联、自动迁移或插件生态时才引入 ORM |
| 未记录 | 服务间同步走 gRPC、异步走 Redis Streams，不拿共享数据库通信 | 独立的服务要有明确的表权限和边界 |
| 2026-11-24 | 令牌用 Ed25519 私钥签名（EdDSA），不用共享密钥 | 只有 `api` 持有私钥，其它服务拿公钥在本地验签：不必把能签发令牌的密钥发给每个服务，也不用每个请求回调 `api` |
| 2026-11-23 | 主键用应用层生成的 UUIDv7，不用雪花 ID | 按时间有序、索引友好，多副本部署不用分配机器号 |
| 未记录 | HTTP 接口只有手写的 `docs/api/openapi.yaml` 一份定义，handler 上不写 swag 注解 | 测试逐项比对它和路由、DTO，对不上就失败。不用注解生成的理由未记录 |
| 未记录 | 后台任务优先「周期扫描数据库 + 幂等终态」，需要多消费者、背压或重放时才用 Redis Streams | 处理幂等且处理后记录离开「待处理」状态时，周期扫描本身就是至少一次的重试，不需要消息队列 |
