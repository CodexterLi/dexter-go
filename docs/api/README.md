# api · 接口文档

[`openapi.yaml`](openapi.yaml) 是 `api` 服务 HTTP 接口的**唯一事实来源**（OpenAPI 3.0.3），覆盖当前注册的全部路由。
接口的路径、参数、响应字段、错误 reason 都以它为准，代码与它不一致时 `make test` 失败。
handler 上不写 swag 注解，也没有第二份接口文档。服务间的 gRPC 接口不在这里，契约是 `pkg/proto/payment/v1/payment.proto`：`PaymentService` 的 `NotifyPayment`，`worker` 用它把链上的支付事件通知 `api`，见[支付事件](../features/链上监听/01-支付事件.md)。

[`contract.yaml`](contract.yaml) 把对外接口里必须稳定的部分写成机器能读的形式，`make test` 里的契约测试按它检查后端。
它是各后端脚手架（`dexter-full`、`dexter-go`、`dexter-python`）共同遵守的约定，前端脚手架 `dexter-vite`、`dexter-frontend` 按它对接；这五个仓库里的副本逐字节相同。 <!-- scaffold-only -->

- 增、改、删任何接口，都要在同一次改动里更新 `openapi.yaml`。改接口的顺序、同步测试查什么，见代码规范的 [6.4](../dev/01-代码规范/04-HTTP与API.md)。
- 字段只在 `openapi.yaml` 里有一份，这里不手写字段表。

## 通用约定

路径前缀、登录态、错误体和 reason 表、分页、限流、请求 ID 和链路追踪头，都写在 `openapi.yaml` 的 `info.description` 里。必须稳定的部分（包括只拿公钥验签的服务要检查什么）在 `contract.yaml`。这里不重复。

## 怎么看

- **VS Code**：装 _OpenAPI (Swagger) Editor_ 或 _Redocly_ 插件，直接打开 `openapi.yaml` 预览。
- **本地 Swagger UI**（不上传文件到外部网站）：

  ```bash
  docker run --rm -p 8081:8080 -e SWAGGER_JSON=/spec/openapi.yaml -v "$PWD/docs/api:/spec" swaggerapi/swagger-ui
  ```

  然后打开 <http://localhost:8081>。

## 接口一览

| 方法 | 路径 | 分组 | 说明 | 鉴权 |
| --- | --- | --- | --- | --- |
| GET | `/` | system | 服务名与版本 | 无 |
| GET | `/health` | system | PostgreSQL / Redis 探测，任一失败 503 | 无 |
| GET | `/.well-known/jwks.json` | auth | 验签用的公钥（JWK Set） | 无 |
| GET | `/ws/stats` | websocket | WebSocket 连接数 | 无 |
| GET | `/ws?user_id=` | websocket | 通知推送（WebSocket 升级） | 无（待补） |
| POST | `/api/v1/auth/wallet/nonce` | auth | 取钱包登录要签名的消息（Sign-In with Ethereum） | 无 |
| POST | `/api/v1/auth/wallet/login` | auth | 钱包登录，Cookie 下发 token；首次登录自动注册 | 无 |
| POST | `/api/v1/auth/passkey/options` | auth | 取 passkey 登录用的参数 | 无 |
| POST | `/api/v1/auth/passkey/login` | auth | passkey 登录，Cookie 下发 token | 无 |
| POST | `/api/v1/auth/logout` | auth | 结束当前会话并清除认证 Cookie | 无 |
| POST | `/api/v1/auth/logout-all` | auth | 结束当前用户的全部会话 | 登录 |
| POST | `/api/v1/auth/refresh` | auth | 用 `refresh_token` Cookie 换新 token（旧的作废） | Cookie |
| GET | `/api/v1/auth/me` | auth | 当前用户 | 登录 |
| GET | `/api/v1/users/me` | users | 当前用户 | 登录 |
| GET | `/api/v1/users/{id}` | users | 按 ID 查用户 | 登录 |
| POST | `/api/v1/api-keys` | api-keys | 创建 API Key（`secret` 只返回这一次） | 登录 |
| GET | `/api/v1/api-keys` | api-keys | 列出自己的 API Key | 登录 |
| PUT | `/api/v1/api-keys/{id}/revoke` | api-keys | 吊销 | 登录 |
| DELETE | `/api/v1/api-keys/{id}` | api-keys | 删除 | 登录 |
| POST | `/api/v1/passkeys/registration/options` | passkeys | 取创建 passkey 用的参数 | 登录 |
| POST | `/api/v1/passkeys` | passkeys | 注册 passkey | 登录 |
| GET | `/api/v1/passkeys` | passkeys | 列出当前用户的 passkey | 登录 |
| DELETE | `/api/v1/passkeys/{id}` | passkeys | 删除 passkey | 登录 |
| POST | `/mcp` | mcp | 给 AI agent 的 MCP 接口（`mcp.enabled` 打开时才有） | API Key 或 OAuth 令牌 |
| GET | `/.well-known/oauth-protected-resource`（及 `…/mcp`） | mcp | `/mcp` 的资源元数据：令牌由谁签发 | 公开 |
| GET | `/.well-known/oauth-authorization-server` | mcp | 授权服务器元数据 | 公开 |
| GET / POST | `/oauth/authorize` | mcp | 授权端点：同意页与用户的决定（HTML，不是 JSON 接口） | 登录（Cookie） |
| POST | `/oauth/token` | mcp | 令牌端点：授权码或 refresh token 换令牌（表单，错误体按 RFC 6749） | 公开客户端 |

「登录」指 `access_token` Cookie（优先）或 `Authorization: Bearer <access_token>`。

## 已知的缺口

`openapi.yaml` 按代码的实际行为描述，包括还没做完的地方。两处已知的缺口记在 [todo](../todo/README.md) 的搁置里：[合约钱包登录](../todo/01-合约钱包登录.md)、[WebSocket 身份校验](../todo/02-WebSocket身份校验.md)。
