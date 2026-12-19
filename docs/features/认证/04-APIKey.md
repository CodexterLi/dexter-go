# 04 · APIKey

> 状态：✅ 已上线
>
> 一句话：用户给自己的程序用的长期凭证：一把 key 配一个只返回一次的 secret，程序凭它以该用户的身份调用 `/mcp`。

## 1. 现在长什么样

API Key 由登录用户管理，程序拿它以该用户的身份发请求。管理接口只认会话令牌（见[会话与令牌](01-会话与令牌.md)），API Key 自己不能用来管理 API Key。

### 创建与管理

1. 用户调 `POST /api/v1/api-keys`，给一个 `name`（必填，1 到 50 个字符，可以重名）和可选的 `expires_in`（秒）。
2. 服务端生成 key（`dk_` 加 40 位十六进制）和 secret（64 位十六进制，来自 32 个随机字节），secret 做 bcrypt 哈希后入库，key 原样入库。
3. 响应 `201`，带 key 和明文 secret。secret 只出现在这一次响应里，服务端之后给不出来，丢了只能删掉重建。

| 操作 | 接口 | 行为 |
| --- | --- | --- |
| 列表 | `GET /api/v1/api-keys` | 当前用户的全部 key，新的在前，包括已吊销的（`is_active` 为 false）。不分页，没有 key 时是 `[]`，不含 secret |
| 吊销 | `PUT /api/v1/api-keys/{id}/revoke` | `is_active` 变为 false，记录留在列表里，成功答 `204`。重复吊销仍是 `204`，没有恢复的接口 |
| 删除 | `DELETE /api/v1/api-keys/{id}` | 记录从库里删掉，成功答 `204` |

吊销和删除只对自己的 key 生效：id 不存在或属于别人，都答 `404`、reason `NOT_FOUND`。id 不是 UUID、请求体不合法答 `400`、reason `INVALID_REQUEST`。数据库故障答 `500`，不会被说成 key 不存在。

几处边界：

- 不传 `expires_in` 表示永不过期。它没有下限校验，传 0 或负数会建出一把已经过期的 key，响应仍是 `201`。
- 每个用户能建多少把 key 没有上限。
- 用户记录被删除时，他的 key 由外键级联删除。

### 用它认证

目前接受 API Key 的接口只有 `POST /mcp`，`/api/v1` 下的接口都不接受。`mcp.enabled` 关闭时没有 `/mcp`，key 仍然可以管理，但没有接口用得上。

请求带两个头：`X-Api-Key` 和 `X-Api-Secret`。带了 `X-Api-Key` 的请求只按这把 key 判断，不会退回去看 `Authorization`；没带 `X-Api-Key` 的请求不按 API Key 处理：`mcp.oauth.enabled` 打开时按 [OAuth 授权](../MCP/02-OAuth授权.md)的令牌判，关闭时直接答 `401`。

1. 服务端按 key 查未吊销的记录。
2. key 有过期时间且已过期，拒绝。
3. 服务端用 bcrypt 比对 secret。每次请求都比对一次，没有缓存。
4. 服务端从 PostgreSQL 读 key 所属的用户，要求存在且未停用。
5. 通过后，`last_used_at` 在后台更新，不阻塞请求。更新最多等 5 秒；失败或超时不影响这次认证，记一条 WARN。

| 情况 | HTTP | reason | `message` |
| --- | --- | --- | --- |
| 带了 `X-Api-Key`，没带 `X-Api-Secret` | 401 | `UNAUTHENTICATED` | `missing X-Api-Key or X-Api-Secret` |
| key 不存在、已吊销、已过期，或 secret 不对 | 401 | `UNAUTHENTICATED` | `invalid api credentials` |
| 所属用户不存在 | 401 | `UNAUTHENTICATED` | `user not found` |
| 所属用户已停用 | 401 | `UNAUTHENTICATED` | `user is inactive` |
| 数据库故障 | 500 | `INTERNAL_ERROR` | 不带底层原因 |

第二行的四种情况对外是同一个回答，分不出 key 是不存在、被吊销、过期，还是 secret 不对。API Key 的 `401` 不带 `WWW-Authenticate` 头。

通过认证的请求以 key 所属用户的身份执行，key 本身不带权限范围：它能做的就是 `/mcp` 的工具能做的（见[工具接口](../MCP/01-工具接口.md)，其中 `list_api_keys` 也能列出当前用户的 key，不含 secret）。

管理接口和 `/mcp` 都只计入 `api` 这一条限流规则，见[按 IP 限流](../限流/01-按IP限流.md)。

## 2. 数据模型与代码入口

| 表 / 模块 | 位置 | 说明 |
| --- | --- | --- |
| 表 `api_keys` | `migrations/003_api_keys.sql` | `key` 唯一、明文；`secret_hash` 是 bcrypt 哈希；`user_id` 外键，级联删除；`is_active`；`expires_at`（NULL 表示永不过期）；`last_used_at`。`key` 上有一个只含未吊销记录的部分索引 |
| 查询 | `services/api/internal/infrastructure/persistence/sqlc/queries/apikey.sql` | 按 key 查时带 `is_active = true`；吊销和删除都带 `user_id` 条件 |
| 实体、仓储接口、哨兵错误 | `services/api/internal/domain/apikey/` | |
| 应用服务 | `services/api/internal/application/apikey/service.go` | 生成、哈希、认证 |
| 仓储实现 | `services/api/internal/infrastructure/persistence/postgres/apikey_repository.go` | |
| 认证中间件 | `services/api/internal/transport/http/middleware/apikey.go`、`mcp_auth.go` | 后一个决定一个请求按 key 判还是按令牌判 |
| 管理接口 | `services/api/internal/transport/http/handler/apikey_handler.go`、`router/apikey_routes.go`、`dto/apikey/` | |
| 错误映射 | `services/api/internal/transport/http/middleware/error_handler.go` | 仓储的「不存在」翻译成 `404` |
| 接到 `/mcp` | `services/api/internal/bootstrap/oauth.go` | |

Redis 里没有 API Key 的数据，它也没有自己的配置段。

接口（字段见 [openapi.yaml](../../api/openapi.yaml)）：

- `POST /api/v1/api-keys`
- `GET /api/v1/api-keys`
- `PUT /api/v1/api-keys/{id}/revoke`
- `DELETE /api/v1/api-keys/{id}`

## 3. 待办与进度

| 事项 | 状态 | 说明 |
| --- | --- | --- |

目前没有排期中的事项。

## 4. 关键决策

| 日期 | 决定 | 为什么，以及为什么不选另一种 |
| --- | --- | --- |
| 未记录（2026-04-08 首次提交时已如此） | secret 只存 bcrypt 哈希，明文只在创建时返回一次；key 明文存储 | 理由未记录。效果是库里没有可用的 secret，key 用来查找记录 |
| 2026-11-24 | 带了 `X-Api-Key` 的请求只按 key 判断，不退回 Bearer 令牌 | 填错的 key 应当报错。退回令牌会让请求悄悄换成另一个身份执行 |
| 2026-11-24 | 认证只把凭证问题答成 401，数据库故障答 500 | 全部答 401 时，一次故障会让每个客户端都以为自己的 key 失效了 |
| 2026-11-23 | 吊销和删除只把「不存在」答成 404，其余错误答 500 | 把所有错误都答成 404，数据库故障看起来就像 key 不存在 |

## 5. 变更史

| 日期 | 语义上变了什么 |
| --- | --- |
| 2026-11-25 | 后台更新最后使用时间有了 5 秒的上限，失败会记日志；之前没有上限，失败不留痕迹 |
| 2026-11-24 | API Key 开始能认证请求：接到新增的 `/mcp`（此前认证中间件没有挂在任何路由上）；认证时的数据库故障由 401 改为 500 |
| 2026-11-24 | 没有 key 时列表由 `null` 改为 `[]` |
| 2026-11-23 | 吊销和删除遇到「不存在」以外的错误，由 404 改为 500 |
| 2026-11-23 | key 的 ID 和所属用户 ID 由雪花整数改为 UUIDv7 |
