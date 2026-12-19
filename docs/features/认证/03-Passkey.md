# 03 · Passkey

> 状态：✅ 已上线
>
> 一句话：已有账号的用户可以注册 passkey（WebAuthn 凭证），之后不用钱包签名、也不用输入账号，直接用它登录。

## 1. 现在长什么样

Passkey 是附加的登录方式：账号由[钱包登录](02-钱包登录.md)创建，注册 passkey 要先有登录会话。注册和登录各是一次 WebAuthn 仪式，都分两个请求：第一个请求取参数（里面有服务端生成的 challenge），浏览器拿参数去调认证器，第二个请求把认证器的结果交回来。

两种仪式的 challenge 都存在服务端，`passkey.challenge_ttl` 之后过期。第二个请求到达时，服务端按 challenge 取出仪式状态并同时删除，然后才做校验。所以一个 challenge 只能应答一次：校验没过，或者重放一次已经成功的应答，都要从取参数重新开始。

### 注册（需要登录）

1. 客户端调 `POST /api/v1/passkeys/registration/options`。服务端返回创建参数：要求可发现凭证，排除列表里是这个用户已有的 passkey，用户句柄是用户 ID，展示给用户的账号名是钱包地址。
2. 浏览器用这些参数调 `navigator.credentials.create()`。
3. 客户端把结果和一个可选的名称提交给 `POST /api/v1/passkeys`。服务端确认 challenge 是发给这个用户的、来源页面在 `passkey.origins` 里、凭证绑定的是 `passkey.rp_id`，然后保存，返回 201。

名称去掉首尾空白后保存，留空时存成 `Passkey`，最长 50 个字符。一个用户能注册多个 passkey，没有数量上限。同一个凭证只能注册一次，不论是注册在谁名下。

### 登录（公开）

1. 客户端调 `POST /api/v1/auth/passkey/options`。请求不带任何账号信息，返回的参数也不指定凭证。
2. 浏览器调 `navigator.credentials.get()`，列出设备上属于本站的 passkey，由用户选一个。
3. 客户端把断言提交给 `POST /api/v1/auth/passkey/login`。服务端按断言里的凭证 ID 找到 passkey 和它的用户，核对用户句柄，用保存的公钥验签，并检查 challenge、来源页面和 `passkey.rp_id`。
4. 通过后，服务端更新保存的凭证记录（签名计数器、备份状态）和最近使用时间，再开会话、下发令牌。

开会话、签令牌、写 Cookie 的部分见 [会话与令牌](01-会话与令牌.md)。passkey 登录得到的是普通会话，照常续期和登出。

认证器每次签名带一个计数器。断言里的计数器没有比上次保存的大，并且两者不全是 0 时，服务端认为这把密钥可能有两份拷贝，拒绝这次登录并记一条告警日志。被拒绝的这一次不改动保存的记录，passkey 也不会被停用或删除。计数器一直是 0 的认证器不受这项检查影响。

### 列表和删除

`GET /api/v1/passkeys` 返回当前用户的全部 passkey，新的在前，不分页，没有时是 `[]`。每一项只有 ID、名称、创建时间和最近使用时间，不含公钥等凭证内容。

`DELETE /api/v1/passkeys/{id}` 删除自己的一个 passkey。用它登录产生的会话继续有效，要结束它们调 `POST /api/v1/auth/logout-all`。没有改名的接口。

### 失败时的回答

状态码和 reason 逐项列在 [openapi.yaml](../../api/openapi.yaml)，这里只记不明显的：

- 同样的问题，注册时是 `400` / `INVALID_REQUEST`，登录时是 `401` / `INVALID_CREDENTIALS`：challenge 过期或已应答过、来源页面不对、应答验不过。登录还包括凭证没注册过或已删除、计数器检查没过。
- 校验为什么没过只写进日志，响应的 `message` 只说是哪一类。
- 凭证已经注册过是 `409`。删除不存在的 passkey 和删除别人的一样，都是 `404`。
- 登录的两个接口计入更严的 `auth` 限流规则，见 [按 IP 限流](../限流/01-按IP限流.md)。

### 配置

`passkey` 段没有内置默认值，下表是示例配置里的值。

| key | 示例值 | 要求 |
| --- | --- | --- |
| `passkey.rp_id` | `localhost` | passkey 绑定的域名，不带协议和端口；必填 |
| `passkey.rp_name` | `Dexter` | 创建 passkey 时浏览器展示的站点名；必填 |
| `passkey.origins` | `["http://localhost:5173"]` | 允许发起两种仪式的页面；至少一个 |
| `passkey.challenge_ttl` | `5m` | 用户完成一次仪式的时限；必须是正数 |

任何一项不合要求，`api` 启动时报错退出。

`passkey.rp_id` 在有用户注册之后不能改。passkey 创建时就绑定了当时的 `rp_id`：浏览器只在同一个 `rp_id` 的请求里提供它，服务端也按配置的 `rp_id` 检查每一次断言。改了之后，已注册的 passkey 全部登录不了，用户要用钱包登录后重新注册。

## 2. 数据模型与代码入口

| 表 / 模块 | 位置 | 说明 |
| --- | --- | --- |
| `passkeys` 表 | `migrations/002_passkeys.sql`；已部署的库用 `migrations/upgrades/20261124_add_passkeys.sql` | 一行一个凭证。`credential_id`（唯一）是登录时的查找键；`credential`（JSONB）是 WebAuthn 库的凭证记录：公钥、签名计数器、标志位；`user_id` 随用户级联删除 |
| 仪式状态（Redis） | key `auth:challenge:passkey_register:<challenge>` 和 `auth:challenge:passkey_login:<challenge>`；格式串在 `services/api/internal/domain/auth/cache.go`，两个种类名在 `services/api/internal/domain/passkey/cache.go` | 值是 WebAuthn 库的仪式状态（JSON），TTL 是 `passkey.challenge_ttl`，用 `GETDEL` 取出即删。和钱包登录的消息共用一套一次性存储 |
| 领域模型 | `services/api/internal/domain/passkey/` | 实体、仓储接口、哨兵错误。领域层不解析凭证记录 |
| 两种仪式、列表、删除 | `services/api/internal/application/passkey/` | 调 WebAuthn 库校验，最后交给会话内核 |
| 仓储实现和查询 | `services/api/internal/infrastructure/persistence/postgres/passkey_repository.go`、`services/api/internal/infrastructure/persistence/sqlc/queries/passkey.sql` | 删除带归属条件，只删得掉自己的 |
| HTTP | `services/api/internal/transport/http/handler/passkey_handler.go`、`services/api/internal/transport/http/router/passkey_routes.go`、`services/api/internal/transport/http/dto/passkey/` | |
| 组装 | `services/api/internal/bootstrap/auth.go` | 读 `passkey` 配置，配置不合要求时启动报错 |
| 配置 | `services/api/internal/config/config.go`（`passkey` 段）、`services/api/config/config.yaml` | |

接口（字段见 [openapi.yaml](../../api/openapi.yaml)）：

- `POST /api/v1/passkeys/registration/options`
- `POST /api/v1/passkeys`
- `GET /api/v1/passkeys`
- `DELETE /api/v1/passkeys/{id}`
- `POST /api/v1/auth/passkey/options`
- `POST /api/v1/auth/passkey/login`

## 3. 待办与进度

目前没有排期中的事项。

## 4. 关键决策

| 日期 | 决定 | 为什么，以及为什么不选另一种 |
| --- | --- | --- |
| 2026-11-24 | passkey 只能加在已有账号上，不能用它注册新账号 | 理由未记录。现有的约束：账号以钱包地址为标识，`users.wallet_address` 非空且唯一 |
| 2026-11-24 | 注册时要求可发现凭证，用户句柄存用户 ID | 登录时不用先输入账号：认证器列出本站的 passkey，选中的那个指明了用户。不要求可发现凭证，登录就得先问用户是谁 |
| 2026-11-24 | 凭证记录整体存成一段 JSON，领域层不解析 | 记录的格式属于做校验的 WebAuthn 库，每次登录后都会变。领域层只管存取，不依赖库的类型 |
| 2026-11-24 | 计数器检查没过就拒绝登录，不只是记日志 | 计数器没有前进，说明同一把密钥可能存在两份拷贝 |
| 2026-11-24 | 查 passkey 时的存储故障答 500，不并进「校验不通过」的 401 | 数据库故障不是调用方的凭证问题，答 401 会让客户端以为 passkey 无效 |
| 2026-11-24 | 删除 passkey 不结束它开过的会话 | 去掉一种登录方式不等于登出。要结束会话有 `logout-all` |

## 5. 变更史

| 日期 | 语义上变了什么 |
| --- | --- |
| 2026-11-24 | 新增 passkey：注册、登录、列表、删除 |
