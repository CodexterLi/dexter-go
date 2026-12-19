# AGENTS.md

本文件用于指导 AI 编码助手（Claude Code、Codex 等）在本仓库中工作。这里只放每次都要知道的事实和规则；解释、例子和各功能的机制在 `docs/`，入口见「去哪看」。完整代码规范见 `docs/dev/01-代码规范/`。`CLAUDE.md` 只有一行 `@AGENTS.md`，导入本文件：规则只写在这里，不在 `CLAUDE.md` 里另写一份。

## 项目概览

这是 Go 后端脚手架：起新项目用的模板（`make new-project`）。 <!-- scaffold-only -->
Dexter 是一个 Go 后端，默认采用 `api + worker` 两个运行单元，基于 DDD 分层架构，支持 gRPC 服务间通信、钱包登录、JWT 认证、WebSocket 实时通信和区块链事件监听。未来业务边界变清晰后，再通过 `make new-service <service-name>` 新增独立 service。

当前仓库提供：

- `api`：对外 API 入口，包含 HTTP、WebSocket、gRPC server、用户、认证、API Key 和通知能力。
- `worker`：后台进程示例，当前用于区块链事件监听，并通过 gRPC 通知 `api`。
- `pkg`：跨服务共享基础能力，例如配置、日志、错误、HTTP 响应、数据库、Redis、JWT、钱包签名验证。
- `pkg/proto/gen`：Protobuf 生成代码模块。

技术栈：Go workspace（go.work 与各模块统一 go 1.27.4）、Gin、gRPC、Protobuf/buf、PostgreSQL/pgx/sqlc、Redis、go-ethereum、Zap、Viper、OpenTelemetry。依赖组装是手写的（`internal/bootstrap/assemble.go`），不用依赖注入框架。

**语言约定：代码注释默认使用英文**（GoDoc、行内注释、TODO、proto/SQL/Makefile/YAML/shell 注释）；**所有 `.md` 文档和 `docs/api/*.yaml` 里的说明文字使用中文**。

脚手架本身的注释一律英文，已经确定：在这里改代码不用问。 <!-- scaffold-only -->
<!-- project-only: **新写的注释用什么语言要先问，当前状态：未确认**。AI 编码助手第一次在本项目写业务代码前，先问开发者以后新写的注释用英文还是中文；确认后把这里的状态改成结果（如「已确认：中文」）并删掉这句要求，同时改掉 `docs/dev/01-代码规范/README.md` 里的同一条（两处一致），之后不再问。选定的语言只用在之后新写的功能和业务代码里；项目建出来时带的英文注释一直保持英文，不翻译，改到那些代码时也不换语言。未确认前按英文写。 -->

## 去哪看

`docs/` 不会自动读入。动某一块之前，先读对应的那一篇：

| 要了解 | 读 |
| --- | --- |
| 系统怎么搭：运行单元、目录、分层、外部依赖、架构决策 | `docs/architecture.md` |
| 结构、pkg 准入 | `docs/dev/01-代码规范/01-项目结构与包拆分.md` |
| 分层、Application 双形态 | `docs/dev/01-代码规范/02-分层架构.md` |
| 命名、尺寸、错误处理、禁止事项、并发 | `docs/dev/01-代码规范/03-命名与代码风格.md` |
| URL、统一响应、中间件、OpenAPI 与共享契约 | `docs/dev/01-代码规范/04-HTTP与API.md` |
| 数据库、缓存、后台任务、日志、配置 | `docs/dev/01-代码规范/05-数据日志与配置.md` |
| 注释、测试、性能 | `docs/dev/01-代码规范/06-注释测试与性能.md` |
| 工具链（`new-domain`、`new-service` 等生成命令） | `docs/dev/01-代码规范/07-工具链.md` |
| 本地怎么装、怎么跑、怎么测 | `docs/dev/02-本地开发.md` |
| 登录内核：会话与令牌、钱包登录、Passkey、API Key | `docs/features/认证/` |
| MCP 工具和它的 OAuth 授权；加工具；接客户端与排查 | `docs/features/MCP/`；规范 3.6；`docs/dev/03-MCP接入与排查.md` |
| 限流、链路追踪与指标 | `docs/features/限流/`、`docs/features/可观测性/` |
| 用户、通知、链上监听 | `docs/features/` 下对应的目录 |
| HTTP 接口（唯一事实来源）、对外接口里必须稳定的部分 | `docs/api/openapi.yaml`、`docs/api/contract.yaml` |
| 文档怎么分类、改了代码该改哪一篇 | `docs/README.md` |

## 文档

文档在 `docs/`，分类和写法见 `docs/README.md`。改了代码，同一次改动里更新文档，不留到以后：

- 行为变了：改 `docs/features/` 下对应的那一篇。加了新的业务域：新建一篇。
- 接口增、改、删：更新 `docs/api/`（先改 `openapi.yaml`，见「必须守住的规则」）。
- 有下游看得见的变化：在 `docs/changelog/` 这个月的文件里加一行。
- 收尾前跑 `make docs-check`（`make lint` 也会跑它），它不过就不算做完。

## 常用命令

| 命令 | 用途 |
| --- | --- |
| `make help` | 查看所有命令 |
| `make install-tools` | 安装 air、buf、sqlc、golangci-lint |
| `make mod` | 同步 workspace 和所有模块依赖 |
| `make run api` / `make run worker` | 热重载启动指定服务 |
| `make proto` | 在 `pkg/proto` 下生成 Protobuf 代码 |
| `make sqlc` | 根据 `sqlc.yaml` 生成类型安全的数据访问代码 |
| `make fmt` | 对 `pkg`、`pkg/proto/gen` 和所有服务运行 `go fmt` 和 `golangci-lint fmt`（按规范 5.2 排 import 分组，配置在 `.golangci.yml`） |
| `make lint` | 对 `pkg`、`pkg/proto/gen` 和所有服务运行 `golangci-lint` |
| `make test` | 运行共享包和所有服务测试（含接口规范与共享契约的同步测试）；需要真实数据库的测试在没有 `TEST_DATABASE_URL` 时跳过 |
| `make test-db` | 起一个一次性的 PostgreSQL 容器，跑需要真实数据库的测试（repository、事务、组装的启动测试），跑完删除 |
| `make contract-check` | 比较 `docs/api/contract.yaml` 与同级目录下另外四个仓库（其它后端脚手架和 `dexter-vite`、`dexter-frontend`）的副本 <!-- scaffold-only --> |
| `make style-check` | 比较和 `dexter-full` 共用的两篇代码规范，母本在这里（`make lint` 也会跑） <!-- scaffold-only --> |
| `make docs-check` | 对照代码检查 `docs/`：分类、过期的路径、没写文档的接口和业务域。用的是 dx-docs skill 的检查，没装时跳过 |
| `make build-all` | 编译所有服务 |
| `make build SERVICE=api` | 编译指定服务 |
| `make clean` | 清理各服务的 `bin/` 和 `tmp/` |
| `make init-sql` | 按文件名顺序执行 `migrations/*.sql` 初始化外部 PostgreSQL（每个文件自带事务、可重复执行；已部署库的结构变更走 `migrations/upgrades/`） |
| `make jwt-key` | 生成一把令牌签名密钥（Ed25519），连同公钥、密钥 ID 和单行形式一起打印（`services/api/cmd/jwtkey`） |
| `make new-service payment-service` | 给这个工作区加一个服务：精简骨架（分层、手写组装、中间件链、健康检查、测试） |
| `make new-domain order` | 按 `migrations/` 里的建表语句，在 api 服务里生成一个业务域（sqlc、repository、service、DTO、handler、路由、测试、OpenAPI）；还没有表时先写一份起始迁移脚本 |
| `make new-project NAME=shop DIR=../shop` | 从这个脚手架创建一个新项目：拷贝、改名、`git init`（可选 `MODULE=`、`TITLE=`） <!-- scaffold-only --> |
| `make check-new-project` | 在临时目录里建一个新项目，检查里面没有脚手架的痕迹（`make lint` 也会跑） <!-- scaffold-only --> |
| `make standalone-service NAME=indexer DIR=../other/services/indexer` | 在别的仓库里建一个自带依赖的独立服务（可选 `MODULE=`、`WITH="infra/database"`） <!-- scaffold-only --> |
| `make standalone-package DIR=../other/services/indexer WITH=infra/database` | 给这样的服务后补 `pkg/` 基础包 <!-- scaffold-only --> |
| `make deps-check` / `make deps-upgrade` / `make deps-upgrade-patch` | 检查/升级各模块依赖 |
| `cd deploy/<unit> && docker compose up -d` | 单机部署某个运行单元（`traefik`/`api`/`worker`/`postgres`/`redis`，见 `deploy/`） |

开发工具默认从 `~/go/bin` 调用，例如 `~/go/bin/air`、`~/go/bin/sqlc`、`~/go/bin/golangci-lint`。升级 Go 版本后需重新执行 `make install-tools`：golangci-lint 这类做类型检查的工具必须用不低于模块 `go` 指令的工具链编译，否则无法加载代码。

## 架构与分层

两个运行单元：`api`（HTTP、WebSocket、gRPC server；认证、用户、API Key、通知、MCP）和 `worker`（链上事件监听，经 gRPC 通知 `api`）。扁平 mono-repo，每个模块独立 `go.mod`，根目录 `go.work` 聚合：`pkg`（`dexter/pkg`）、`pkg/proto/gen`（`dexter/pkg/proto`）、`services/api`、`services/worker`。

服务内部按职责依赖，禁止向上或跨层：

| 层 | 职责 | 允许依赖 | 禁止依赖 |
| --- | --- | --- | --- |
| Transport（`internal/transport`） | 请求解析、响应组装、错误映射、DTO | Application、Domain | Infrastructure |
| Application（`internal/application`） | 业务规则、跨领域编排、事务边界 | Domain、共享基础工具 | Transport、Infrastructure 的具体类型 |
| Domain（`internal/domain`） | Entity、Value Object、Repository 接口、领域错误 | 标准库、共享基础工具 | 任何其他层 |
| Infrastructure（`internal/infrastructure`） | 实现 Domain 接口：数据库、缓存、外部服务 | Domain、`pkg/infra` | 上层代码 |
| Bootstrap（`internal/bootstrap`） | 加载配置、手写组装 | 以上全部 | 业务规则 |

- 默认不因为一个新模块就拆 service：业务还在同一个部署单元内时，在 `api/internal` 里按 application / domain 分包。
- Application 有两种形态，不设独立的 `service` 目录层：单领域用 `Service`（接口 + 未导出实现 + `NewService`）；跨领域或要事务用 `{Business}UseCase` + `txManager.WithTx`。Service 形态不注入别的 application Service；UseCase 依赖别的 application 包时，在自己包里定义窄接口，由 bootstrap 注入。
- 组装是手写的：新组件在 `bootstrap/assemble.go` 的 `InitializeApp` 里、它依赖的东西之后构造，不引入依赖注入框架；加了组件就在 `bootstrap/assemble_test.go` 里加一个会经过它的请求。
- 进 `pkg` 要三条同时满足：至少 2 个 service 实际在用、行为必须跨服务逐字节一致、不带任何 service 的业务状态。`pkg` 下不放 `main` 包。

## 必须守住的规则

每条后面的原因、例子和回归测试在「去哪看」列的文档里。

### HTTP

- 响应只用 `dexter/pkg/http/response`：成功直接返回对象，不包 `data`；不用 `gin.H`，不直接 `c.JSON()`，不在 handler 里手拼错误体。
- Handler 只做参数解析、调用 application、错误映射和响应。业务和基础设施错误用 `_ = c.Error(err)` 交给 ErrorHandler，不要把任意错误都答成 404。
- 新增领域哨兵错误要在 `middleware/error_handler.go` 的 `toAppError` 登记，否则客户端收到的是 500。
- 错误的 `reason` 集中定义在 `pkg/core/errors/codes.go`，UPPER_SNAKE_CASE，发布后不改名、不复用；响应里的文案一律英文，不引入数字业务码。
- 校验失败一律答 400 / `INVALID_REQUEST`：`response.BadRequest(c, validator.FormatValidationError(err))`。
- 列表没有数据返回 `[]`，不是 `null`；指针类型的响应字段带 `omitempty`；分页用 `dto/common.PageRequest` 和 `PageResponse`。
- 改接口的顺序：先改 `docs/api/openapi.yaml`，再改路由和 DTO，最后 `make test`。新 DTO 登记到 `router/openapi_test.go`。直接跑 `go test` 时加 `-count=1`，测试缓存看不到 YAML 的改动。
- `docs/api/contract.yaml` 是对外接口里必须稳定的部分，契约测试按它检查：改它就是改对外约定，先想清楚调用方。
- `docs/api/contract.yaml` 在各脚手架仓库里逐字节相同：改一份，拷到其它仓库，`make contract-check`。 <!-- scaffold-only -->
- `GET /health` 的响应结构是和前端、网关共用的约定：新增依赖在 `bootstrap.ProvideHealthHandler` 里加探针，不改结构。

### 中间件与认证

- 中间件链在 `router.Setup` 里用 `r.Use` 全局注册，不改回逐路由追加（CORS 预检会得到 404）。新增要给前端读的响应头，加进 `middleware/cors.go` 的 `exposedHeaders`。
- `recover()` 必须由 defer 的函数直接调用，包进辅助函数里它永远返回 nil。
- 认证中间件（令牌、API Key、MCP）只把凭证问题答成 401；其余错误（数据库、会话存储故障）交给 ErrorHandler 答 500，否则后端故障时客户端会把有效会话当成过期而登出。
- 所有登录方式都通过 `application/session` 的 `Start` 开会话：不自己签令牌，不碰 `SessionStore`。新增登录方式是一个新的 application 包，依赖本包定义的 `SessionStarter` 窄接口。登录成功后经本包定义的 `LoginRecorder` 窄接口调 `user.Service.RecordLogin`，不直接调 repository 的 `UpdateLastLogin`。
- 令牌的签名和验签只走 `pkg/auth/jwt`，不在别处直接调 JWT 库。轮换密钥时把旧公钥放进 `jwt.previous_public_keys`，不要放进 `jwt.trusted_public_keys`。
- 一种令牌用途对应一种 `session.Kind`，不同 Kind 的令牌互不通用；新增用途另起一种。
- 钱包登录的消息由服务端生成，一条只能试一次：不让客户端决定用户签什么，不放宽「一次性」。
- `passkey.rp_id` 一旦有用户注册就不能改。
- `/mcp` 只认 API Key 和用户通过 OAuth 授权的令牌，**不接受浏览器的会话令牌**，不要加回去。工具永远以通过认证的用户身份执行，不接受参数指定用户；工具名不改；加工具按规范 3.6，加第一个会改数据的工具前先定授权范围。
- MCP 的 OAuth：确认 `client_id` 存在、`redirect_uri` 是它登记过的之前，不向 `redirect_uri` 跳转；待同意的请求和授权码取出即删；不为开发方便放宽抓取客户端元数据时的地址检查。
- 限流器出错或超时时放行并记日志。部署在反向代理后必须配 `server.trusted_proxies`。新增发放令牌的接口，在路由上加 `limited`。
- 新的入站适配器自己开 span。span 上不放请求头、查询串、请求体和参数值，所以 SQL 里的值全部用占位符。业务代码打日志用 `logger.Ctx(ctx)`。

### 数据与运行时

- 默认 pgx + sqlc + 显式 SQL，不引入 ORM。查询写在 `sqlc/queries/*.sql`，改完 `make sqlc`。
- 主键是应用层生成的 UUIDv7，由 repository 在 Create 时赋值。
- Repository 只做数据访问，把数据库错误翻译成领域哨兵错误；application 和 handler 不依赖 sqlc 生成的类型。事务边界在 UseCase，repository 用 `database.GetQuerier(ctx, pool)`。
- Repository 和事务管理器的测试对着真实的 PostgreSQL（`dbtest.New`，`make test-db`），不 mock pgx。
- 建表脚本一张表一个文件；已部署库的结构变更走 `migrations/upgrades/`。
- Redis key 集中定义在 domain 的 `cache.go`，不在业务流程里拼字面量；不缓存密钥、完整 token 的明文。
- 后台 goroutine 要有关闭路径，错误不静默丢弃。「DB 认领前已有不可逆外部副作用」的任务单副本部署。
- 配置走 `pkg/core/config` 的 `Load`。任何字段都可以用环境变量设（`database.password` → `DATABASE_PASSWORD`），密码不进配置文件。新增配置同步示例配置、部署配置和文档。

### 生成器

- 新增业务域：先在 `migrations/` 写建表脚本，再 `make new-domain <名字>`。不要删除或移动 `// +scaffold:` 标记，生成器靠它们找位置。
- 表要符合的形状和生成的范围，见 `docs/dev/01-代码规范/07-工具链.md`。
- `make new-project` 建出的项目里不留脚手架的任何痕迹：只属于脚手架的行或段落加 `scaffold-only` 标记，新项目里要换一种说法的写成 `<!-- project-only: … -->`，规则见同一篇第 13 章；改完脚手架的文档或注释跑 `make check-new-project`。 <!-- scaffold-only -->

## 代码风格与测试

完整规范在 `docs/dev/01-代码规范/`，这里是最常用到的：

- 规范的第 4、5 章（`03-命名与代码风格.md`）和第 10–12 章（`06-注释测试与性能.md`）与 `dexter-full` 逐字节相同，母本在这里：改这两篇时先改这边，原样拷过去，跑 `make style-check`。 <!-- scaffold-only -->

- 尺寸参考值：函数 50 行、文件 500 行、行宽 120、参数 5 个、嵌套 4 层。是提醒不是硬限制，不为凑行数把线性的流程切碎。
- 命名：包名小写并与目录一致；`Service` 接口 + 未导出 `service` + `NewService`，或 `{Business}UseCase`；`{Domain}Handler`；未导出 `{domain}Repository`（构造函数返回 domain 接口）；bootstrap 里读配置、做校验的构造函数用 `Provide` 前缀。
- 错误：检查紧跟调用，用 `fmt.Errorf("context: %w", err)` 包装；匹配用 `errors.Is` 和 `errors.AsType[T]`，不用 `==` 或类型断言。
- 不用 `init()`（注册驱动除外）、`panic`（不可恢复的初始化除外）、全局可变变量、裸 `return`；不硬编码环境相关的配置、密钥和地址；日志不带密码、令牌、私钥、完整 API key。
- import 分三组：标准库、本项目、第三方。注释精简，导出符号写 GoDoc，复杂流程用步骤编号。
- 测试命名 `Test + 函数名/类型_方法名 + 场景`，优先表驱动，按 Arrange / Act / Assert 写；不依赖执行顺序，不共享可变状态。
- 不用 `time.Sleep` 等异步流程：用 `testing/synctest`；HTTP / WebSocket 端到端用 `httptest.NewTestServer`。
- 不做真实的外部调用，数据访问层除外；多个测试包共用的内存实现放 `internal/testkit/`。
- 覆盖率目标：Domain 90%、Application 80%、Handler 70%。

## 开发约定

- 每次修改 Go 代码后运行 `make fmt` 和 `make lint`；通常先 `make fmt`，再 `make lint`。
- 涉及业务逻辑、接口行为、数据模型、消息、链监听、安全认证或共享包的改动，应运行 `make test`。
- 新增或修改 sqlc 查询后必须运行 `make sqlc`，再运行 `make fmt`、`make lint`、`make test`。
- 如果因为环境或依赖问题无法运行命令，需要在回复中明确说明原因。
- 新增公共逻辑前先查现有实现，优先复用本仓库已有模式，不要引入重复工具函数。
- 不为了「未来可能需要」提前创建抽象。只有出现实际复用、边界隔离或复杂度下降时才抽象。
- 复杂业务涉及多个业务模块、外部系统、状态流转或多步骤事务时，可以引入合适的设计模式，例如 Facade、Strategy、Factory、State Machine、Unit of Work、Domain Event、Saga/Process Manager。
- 使用设计模式必须服务当前复杂度，需要能说明它解决了什么问题，例如隔离变化、减少分支、统一事务边界、降低耦合或提升可测试性。
- 跨多个 service 或业务模块的业务流程应有明确编排层，不要让 HTTP 路由直接串联多个 repository 或外部调用。
- 固定协议值、错误 reason、Redis key 前缀、权限名等稳定常量应集中定义在对应模块，不要散落在业务流程中。
- 异步或并发代码中不要调用不受控的阻塞 I/O；外部调用应设置超时、取消和错误处理。

## 边界

- 提交代码前必须先询问用户是否需要 commit；用户明确要求 commit 后，默认同时允许 push，无需再次询问。
- 在默认分支上先开分支，除非用户明确要求直接在当前分支提交。
- 提交信息使用 Conventional Commit 前缀 + 中文说明，前缀必须是 `feat:`、`fix:`、`docs:`、`refactor:`、`chore:` 等类型之一。
- 简单改动可用单行提交信息，例如 `fix: 修复B端错误响应中文化`。
- 非平凡改动使用多行格式：第一行 `type: 中文标题`，空一行后用中文 `- ` bullet 列出关键改动点，文件或模块名用反引号标注。
- 从 GitHub issue 开始定位并修复的问题，修复验证通过后要在 GitHub 关闭对应 issue，并在关闭备注里写明修复提交与验证命令。
- 服务间同步调用优先使用 gRPC；异步调用走事件；不拿共享数据库当服务间通信通道，独立服务有明确表权限与边界。
- 服务间 gRPC 的认证、加密和链路传递统一用 `pkg/grpc/grpcutil`：server 用 `ServerOptions`（每次调用一个 server span，再过拦截器链：panic 恢复 → 服务令牌校验，一元和流式都有），client 用 `DialOptions`（每次调用一个 client span，自动带上 `authorization: Bearer <token>` 和 `traceparent`）。不要直接写 `grpc.NewServer()` 或 `insecure.NewCredentials()`。`grpc.auth_token` 是调用方和被调方共享的令牌：release 模式下 `api` 没有至少 32 位的令牌就拒绝启动（`bootstrap.ProvideGRPCServer`），`worker` 配同一个值。`grpc.tls` 可选：不开时令牌是明文传输，只适合私有网络；server 配了 `ca_file` 就是双向 TLS。
- 修改架构说明、命令、目录或服务边界时，同步更新本文件（`CLAUDE.md` 只导入本文件，不用改）；涉及代码规范的改动同步更新 `docs/dev/01-代码规范/`。
- 往本文件加内容前先想它是不是每个会话都要知道：是规则就写一句并指向 `docs/`，解释、例子和机制写进 `docs/`。本文件保持在 200 行以内。
