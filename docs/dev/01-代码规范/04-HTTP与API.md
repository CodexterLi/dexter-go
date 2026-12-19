# 代码规范：HTTP 与 API

> [代码规范](README.md)的第 6 章。

## 6. HTTP 与 API 规范

### 6.1 URL 设计

资源导向 URL + 查询参数过滤分页：

```text
GET    /api/v1/resources
GET    /api/v1/resources/:id
POST   /api/v1/resources
PUT    /api/v1/resources/:id
PATCH  /api/v1/resources/:id
DELETE /api/v1/resources/:id
GET    /api/v1/resources?status=active&sort=created_at&page=1&page_size=20
```

- 分页列表：查询参数是 `page`（从 1 开始）和 `page_size`（默认 20），用 `dto/common.PageRequest` 接收；响应用 `dto/common.PageResponse` 包一层（`list` / `total` / `page` / `page_size`）。不分页的列表直接返回数组。两种情况下没有数据都是 `[]`，不是 `null`。
- 请求没通过校验（请求体、查询参数、路径参数）一律答 `400`、reason `INVALID_REQUEST`：`response.BadRequest(c, validator.FormatValidationError(err))`，`message` 里用客户端发来的字段名（`wallet_address is required`，不是 Go 字段名）。字段名来自 `validator.Init()` 注册的 json / form / uri 标签，`router.Setup` 会调用它（回归测试见 `pkg/core/validator/validator_test.go`）。

### 6.2 统一响应

统一使用 `dexter/pkg/http/response`，遵循 Google API 风格。成功响应直接返回数据对象（不包 `data` 字段）：

```go
response.OK(c, resp)
response.Created(c, resp)
response.NoContent(c)
```

错误响应按 Google 的 API 错误模型（AIP-193）：`code` 是 HTTP 状态码，`status` 是规范状态名（google.rpc.Code，和 gRPC 的状态码同一套），`details` 里总有一个 `ErrorInfo`，它的 `reason` 是具体原因的稳定名字、客户端翻译表的 key。错误集中定义在 `pkg/core/errors/codes.go`（`apperrors.New(reason, status, message)`，HTTP 状态码由 `status` 决定）；非应用错误一律答成 `INTERNAL` / `INTERNAL_ERROR`，不带底层原因：

```json
{
  "error": {
    "code": 404,
    "message": "user not found",
    "status": "NOT_FOUND",
    "details": [
      { "@type": "type.googleapis.com/google.rpc.ErrorInfo", "reason": "USER_NOT_FOUND", "domain": "dexter" }
    ]
  }
}
```

禁止：`gin.H` 手写响应；绕过响应包直接 `c.JSON()`；临时自定义错误格式。

响应文案与多语言：

- API 响应中所有人类可读文案（错误 `message`、提示信息、校验错误）**一律英文**；`message` 面向开发者，不是终端用户展示文案，可以按场合写得更具体（`WithMessage`），但不能当 key 用。
- 多语言遵循行业通行做法：服务端返回稳定的 `reason`，翻译发生在展示层（客户端按 `reason` 查翻译表）；`reason` 必须稳定、集中定义（`pkg/core/errors/codes.go`），用 UPPER_SNAKE_CASE，一经发布不改名、不复用。不要再引入数字业务码。
- 如确需服务端本地化：`Accept-Language` 协商 + transport 层以 `reason` 为 key 查消息目录（`golang.org/x/text` 或自定义 `Localizer` 接口），查不到回退英文。禁止把英文 message 当翻译 key，禁止在 application/domain 层做翻译。

### 6.3 中间件

会话与令牌、登录挑战、限流、请求 ID、链路追踪各自怎么工作，写在 `docs/features/` 下对应的那一篇里，每条后面给了链接；这里只留写代码时要守的规则。

- 认证中间件校验 token/API key，把用户 ID、角色等**最小上下文**写入 Gin context（key 定义在 `internal/constants`）。
- 中间件链（RequestID → Trace → Recovery → Logger → ErrorHandler → CORS → CSRF）在 `router.Setup` 里用 `r.Use` **全局注册**，不要改回逐路由追加：CORS 预检（OPTIONS）不匹配任何路由，逐路由挂的中间件不会执行，预检会得到 404（回归测试见 `router/router_test.go`）。
- 请求 ID：application 层要在日志里带上它时从 `ctx` 取（`httputil.RequestIDFromContext(ctx)`），不要从 Gin context 传参。
  新增要给前端读的响应头时，加进 `middleware/cors.go` 的 `exposedHeaders`：没列进去的响应头，跨源的前端读不到。机制见[可观测性/01-链路追踪与指标](../../features/可观测性/01-链路追踪与指标.md)。
- 链路追踪：`bootstrap/server.go` 用 `middleware.TraceHandler` 包住 Gin 引擎，链里的 `middleware.Trace` 紧跟在 RequestID 之后，把 span 命名为「方法 + 路由模板」，两处都要有。
  PostgreSQL、Redis、gRPC 的 span 和调用下游时的 `traceparent` 由插桩负责，不用手工传；后台任务自己发起流程时用 `otel.Tracer(...).Start(ctx, ...)` 开一个 span。机制见[可观测性/01-链路追踪与指标](../../features/可观测性/01-链路追踪与指标.md)。
- 日志中间件记录 `request_id`、`trace_id`、`method`、`path`、`status`、`latency`、`client_ip`；**禁止记录请求体**（可能含密码、签名等敏感载荷）。
- panic 恢复：`recover()` 必须由 defer 的函数**直接**调用，包进辅助函数里它永远返回 nil、panic 会继续向上传播。`middleware.Recovery` 自己 recover，
  再交给 `httputil.LogPanic` 记录（带 `request_id`、`trace_id` 和堆栈），响应是不带细节的 500（回归测试见 `middleware/recovery_test.go`）。
- 横切逻辑放 `internal/transport/http/middleware/`（Gin 适配）或 `pkg/http/httputil`（框架无关核心）。
- 认证中间件依赖 application 层能力（如 `session.Service.Authenticate`），不直接注入 Repository 查库。
- 令牌：签名与验签只走 `pkg/auth/jwt` 的 `Signer` / `Verifier`，不要在别处直接调 JWT 库；用户身份取 `sub`（用户 ID），自己多带的 claim（如 `wallet_address`）只作附加信息。
  密钥从哪来是装配问题，放在 `services/api/internal/bootstrap/tokens.go`：release 模式没有合法密钥就拒绝启动，绝不自动生成。
  只验签的 service 不需要私钥：配置 `jwt.issuer` 和 `jwt.trusted_public_keys`，用 `pkgjwt.NewVerifier` 构造验签器。机制见[认证/01-会话与令牌](../../features/认证/01-会话与令牌.md)。
- 会话：登录态是 Redis 里的会话（`domain/auth.SessionStore`），不是一张自己说了算的令牌。登出必须结束会话（只清 Cookie 不算登出）。
  会话存储不可用时返回普通错误（500），不能返回 `ErrInvalidToken`（401）。机制见[认证/01-会话与令牌](../../features/认证/01-会话与令牌.md)。
- 会话内核与登录方式分开：`application/session` 是唯一开会话、签令牌、验令牌的地方，每种登录方式是一个独立的包（`application/wallet`、`application/passkey`、`application/oauth`），
  只负责证明「这是谁」，然后调 `session.Service.Start`，保证得到的会话没有差别。新增登录方式就是新建一个包，依赖本包定义的 `SessionStarter` 窄接口。
  它的 handler 用 `handler.AuthCookies` 的 `Set` 写 Cookie，读配置、做校验的构造写成 `bootstrap/auth.go` 里的 `Provide*`；照 `application/wallet`、`application/passkey` 写。
  登录成功后通过本包定义的 `LoginRecorder` 窄接口调 `user.Service.RecordLogin`，不要直接调 repository 的 `UpdateLastLogin`：前者同时清掉用户的缓存（回归测试见 `application/user/service_test.go`）。
- 一种令牌用途对应一种 `session.Kind`（令牌类型 + 可选的 `aud`）和一个 `session.Service` 实例，共用同一个 `SessionStore`：不同 `Kind` 的令牌互不通用，`RevokeAll` 一次结束全部。
- 需要客户端「先取一个值、再带着它回来」的流程（钱包登录的消息、passkey 的 challenge）把这个值存进 `domain/auth.ChallengeStore`：
  有过期时间，`Take` 取出即删除，一次机会，失败了也不能再用。不要自己写「先 GET 再 DEL」，那样两个并发请求都能通过。机制见[认证/02-钱包登录](../../features/认证/02-钱包登录.md)、[认证/03-Passkey](../../features/认证/03-Passkey.md)。
- 限流用 `middleware.RateLimit`，计数在 Redis 里原子地自增并设过期（一个 Lua 脚本），不要用进程内计数（多副本下各算各的）。
  发放令牌的接口挂更严的 `auth` 规则。限流器出错时放行，不要让它成为新的故障点。机制见[限流/01-按IP限流](../../features/限流/01-按IP限流.md)。
- 可观测性：span 和指标只通过 `pkg/core/telemetry` 装好的全局 provider 产生；HTTP、gRPC、PostgreSQL、Redis 已有现成的插桩，不要再手写。
  自己开 span（新的入站适配器、后台任务的一次运行）用 `otel.Tracer(...).Start(ctx, ...)` 并 `defer span.End()`；span 的属性里不放凭证、请求体和用户输入的原文。
  SQL 的值一律用占位符（语句文本会被导出）。有 `ctx` 的地方打日志用 `logger.Ctx(ctx)`。
  otelpgx 和 redisotel 会把驱动的错误文本写进 span 状态，这是库的行为。哪些内容不上 span 见[可观测性/01-链路追踪与指标](../../features/可观测性/01-链路追踪与指标.md)。
- `transport/mcp` 是和 `transport/http` 同级的入站适配器：工具里不写业务规则，调用者身份只来自认证过的请求，不来自工具参数。写法和加工具的步骤见 [3.6](02-分层架构.md)。
- `/mcp` 只认 API Key 和 OAuth 授权的令牌（`middleware.MCPAuth`），不认浏览器会话；授权的令牌是单独的 `token_type`，普通接口不认它。
- OAuth 端点是统一响应格式的例外：令牌端点的错误体按 RFC 6749，授权端点返回服务端渲染的 HTML。其它接口不要照此办理。
- 向不受信任的地址发请求（如抓取 OAuth 客户端的元数据文档）必须防 SSRF：只连公网地址、在建立连接时检查解析结果、不跟随重定向、不走代理、限制大小和时间。参考 `infrastructure/external/clientmetadata`。
- 认证中间件只把凭证问题（token 无效或过期、用户不存在、用户已禁用）答成 401；其余错误（如数据库不可用）用 `_ = c.Error(err)` 交给 ErrorHandler 返回 500，否则客户端会在后端故障期间把有效会话当成过期而登出（回归测试见 `middleware/auth_test.go`）。
- Cookie 会话的 CSRF 防护由 `middleware.CrossOriginProtection`（基于标准库 `net/http.CrossOriginProtection`）统一处理：浏览器发起的跨源写请求只有来源在 `cors.allowed_origins` 中才放行，`*` 不授予跨源写权限；不带 `Sec-Fetch-Site`/`Origin` 的非浏览器客户端不受影响。该中间件排在 CORS 之后，保证被拒绝的响应仍带 CORS 头。
- Gin `ClientIP()` 依赖可信代理配置：默认 `server.trusted_proxies: []`；部署到反向代理/CDN 后显式配置代理 IP/CIDR 或 `trusted_platform`。配错的后果见[限流/01-按IP限流](../../features/限流/01-按IP限流.md)。

### 6.4 接口文档（OpenAPI）与共享契约

`docs/api/openapi.yaml` 是 api 服务 HTTP 接口的**唯一事实来源**，代码与它不一致时测试失败：

| 检查 | 位置 | 何时跑 |
| --- | --- | --- |
| 规范同步测试 | `services/api/internal/transport/http/router/openapi_test.go` | `make test` |
| 共享契约测试 | `services/api/internal/transport/http/router/contract_test.go` | `make test` |
| 契约副本一致 | `make contract-check` | 改了 `contract.yaml` 之后 <!-- scaffold-only --> |

规范同步测试检查：

- Gin 注册的每条路由（加上 bootstrap 里挂在 `ServeMux` 上的 `/ws`）都在 `paths` 里，`paths` 里也没有不存在的路由；
- 每个请求 / 响应 DTO 的 JSON 字段与对应 schema 的 `properties` 一致，嵌套结构逐层比较；
- `required`：响应字段没有 `omitempty` / `omitzero` 就必须列为 required；请求字段带 `binding:"required"` 才列为 required；
- 路径里的 `{参数}` 都声明成了必填的 path 参数；
- 所有 `$ref` 都能解析。

共享契约测试检查：`contract.yaml` 里的路径都在 `openapi.yaml` 里；同名 schema（`ErrorResponse`、`ErrorDetail`、`HealthResponse`、`PageResponse`、`JWKSResponse`、`JWK`）结构一致；
错误模型（`ErrorInfo` 的类型与 domain、共用 reason 对应的 status 和 HTTP 状态码）、Cookie 名、请求 ID 头、链路追踪头与代码里的常量一致；业务路由都在 `/api/v1` 下；
校验失败答 400 / `INVALID_REQUEST`；分页参数与外壳一致；可选功能（API Key）要么整组提供且路径一致，要么完全没有；
令牌的算法、claim 名（含 `sid`、`jti`）、令牌类型与代码里的常量一致，并且能验过契约里几种实现各自签出的测试令牌（换一个签发方或换一把公钥则必须拒绝）；
用契约里的字段生成的钱包登录消息与契约里的消息逐字节相同，契约里的签名能验过、改一个字符就验不过；
可选功能 passkey、MCP 和 API Key 一样，要么整组提供且路径一致，要么完全没有。MCP 这一组包含它的 OAuth 端点；
授权用到的名字（scope `mcp`、令牌类型、登录页的 `return_to` 参数、PKCE 测试向量）在契约的 `x-contract.mcp-oauth`。

契约副本一致：`docs/api/contract.yaml` 与同级目录下 `dexter-full`、`dexter-python`、`dexter-vite`、`dexter-frontend` 的副本逐字节相同。 <!-- scaffold-only -->

`openapi.yaml` 和 `contract.yaml` 在仓库根目录，不在任何一个 Go 模块里，Go 的测试缓存不跟踪它们。
`make test` 因此关掉了缓存（`-count=1`）；直接跑 `go test` 时，只改了 YAML 就要自己加 `-count=1`，否则看到的是缓存里的旧结果。

改接口的顺序：

1. 改 `docs/api/openapi.yaml`（路由、参数、schema、reason 表）。
2. 改路由 / DTO，跑 `make test` 直到同步测试通过。新增的导出 DTO 登记到 `openapi_test.go` 的 `responses` / `requests` 表；响应类型未导出时登记到 `TestOpenAPI_UnexportedResponsesMatch`。
3. 动到了必须稳定的部分（错误体、健康检查、共用的错误 reason、Cookie 名、请求 ID 头、链路追踪头、校验失败的回答方式、限流的回答方式、分页参数与外壳、可选功能（API Key、passkey、MCP）的路径、共有的认证路径、令牌的签名方式与字段、会话与登出、钱包登录的消息格式）时，同一次改动里改 `docs/api/contract.yaml`，让契约测试通过。
   把它原样拷到另外四个仓库（其它后端脚手架和 `dexter-vite`、`dexter-frontend`），跑 `make contract-check`，并让每个仓库的测试通过。 <!-- scaffold-only -->

规则：

- 响应字段没有 `omitempty` / `omitzero` 就必须列进 schema 的 `required`；请求字段带 `binding:"required"` 才列为 `required`。
- 响应里没有值的字段不出现，不返回 `null`：指针类型的响应字段必须带 `omitempty`（同步测试会报「nil would be sent as null」）；切片先 `make([]T, 0, n)` 再填，`NewPageResponse` 会把 nil 换成空切片。
- 规范按代码的**实际行为**写，包括占位实现和已知问题；修代码时同步改规范。
- 测试不检查说明文字、示例、枚举值和状态码，这些靠评审。
- handler 上不写 swag 注解，也不保留生成的 `swagger.json`。服务间的 gRPC 接口不在这里，契约是 `pkg/proto`。

查看方式和接口一览见 [`docs/api/README.md`](../../api/README.md)。
