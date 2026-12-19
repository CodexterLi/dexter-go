# 02 · OAuth授权

> 状态：✅ 已上线
>
> 一句话：本服务自己是 `/mcp` 的 OAuth 2.1 授权服务器：已登录的用户在同意页上把访问权授给一个 MCP 客户端，客户端用授权码加 PKCE 换到只对 `/mcp` 有效的令牌。

## 1. 现在长什么样

只服务公开客户端（没有 client secret），只有授权码流程加 PKCE（`S256`），scope 只有 `mcp`，没有动态注册端点。`mcp.enabled` 和 `mcp.oauth.enabled` 都打开时这六个端点才存在，否则是 `404`。各端点的参数、响应和错误码见 [openapi.yaml](../../api/openapi.yaml)，这里讲它怎么运转。

### 一次授权的经过

1. 客户端不带凭证访问 `/mcp`，得到 `401` 和 `WWW-Authenticate`（见[工具接口](01-工具接口.md)），顺着两份发现文档找到授权端点和令牌端点。
2. 客户端把用户的浏览器带到授权端点。浏览器里没有登录会话时，服务端把它带到 `mcp.oauth.login_url`，附 `return_to`，登录后回来。到这一步服务端还没有解析 `client_id`，也没有保存任何东西。登录页（在前端）登录成功后跳回 `return_to`，并且只在它以 `<mcp.oauth.issuer>/oauth/authorize?` 开头时跳，否则登录页就成了开放重定向。
3. 已登录时，服务端解析客户端、核对 `redirect_uri`、检查其余参数，把请求和当前用户一起记下，返回同意页。
4. 用户同意，浏览器带着授权码回到 `redirect_uri`；拒绝则带着 `access_denied` 回去。
5. 客户端在令牌端点用授权码和 `code_verifier` 换令牌，之后用 refresh token 续期。

### 只能用一次的两样东西

- 待同意的请求保存 10 分钟，授权码保存 60 秒，都是取出的同时删除。
- 同意页只能回答一次，而且只有它显示给的那个用户能回答；别的用户的一次提交也会把它用掉。
- 授权码一经取出就作废，无论这次换成功还是失败：第一次带了错的 `code_verifier`，之后带对的也换不到。取码之前就被拒绝的请求（缺参数、客户端不被认可）不消耗它。

### 客户端是谁

- 列在 `mcp.oauth.clients` 里的客户端以配置为准，优先于抓取。
- 否则，`mcp.oauth.client_metadata_documents` 打开且 `client_id` 是一个 https 地址时，服务端把它当成 Client ID Metadata Document 去抓。文档要自称同一个 `client_id`、不带任何密钥、至少有一个合规的 `redirect_uri`。
- 两种都对不上就是 `invalid_client`。

`client_id` 是陌生人给的地址，所以抓取受限：只连公网地址，检查发生在建立连接的那一刻（解析到内网的域名和 DNS 重绑定都被挡住）；不跟随重定向，不走代理；最多 5 秒、5 KB。校验通过的文档缓存在 Redis，5 分钟到 24 小时，失败不缓存。文档暂时取不到时，没有缓存的客户端暂时无法授权。

本机 DNS 把域名解析成保留地址（代理的 fake-IP），或者部署环境没有外网时，文档抓不到：把客户端登记进 `mcp.oauth.clients`，`client_id` 就写那个文档地址。

### `redirect_uri`

- 只能是 https，或者回环地址（`localhost`、`127.0.0.1`、`[::1]`）的 http；自定义协议不被接受。
- 与登记的某一个逐字符相同，不做归一化和模式匹配。只有回环地址不比较端口。
- 换令牌时提交的要与申请授权码时的相同。

### 令牌与会话

- 一次成功的换码为用户开一个会话，和浏览器登录的会话放在同一个存储里，规则也相同：refresh token 只能用一次，`logout-all` 连同授权一起结束（见[会话与令牌](../认证/01-会话与令牌.md)）。有效期沿用 `jwt` 段的两项配置。
- 令牌的 `token_type` 是 `mcp_access` / `mcp_refresh`，`aud` 是 `<issuer>/mcp`，带 `client_id` 和 `scope`。它只能打开 `/mcp`：普通接口不接受它，`/mcp` 也不接受浏览器会话的令牌。
- 这种令牌只认本服务自己的签名密钥，`jwt.trusted_public_keys` 对它无效。
- 令牌的 `iss` 取自 `jwt.issuer`；`mcp.oauth.issuer` 是另一个配置项，只用来拼 `aud` 和各端点的地址。
- 续期时先核对 refresh token 里的 `client_id` 与请求的一致，别的客户端提交它不会把它用掉。续期不重新解析客户端：一个客户端从配置里删掉后，它已有的授权仍能续期（是否有意为之未确认）。
- 授权在三种情况下结束：用户 `logout-all`、refresh token 被重放、超过 refresh token 的有效期没有续期。没有单独结束某一个授权的接口。用户被停用后，令牌在 `/mcp` 被拒绝，续期也被拒绝。

### 出错时

- 授权端点：客户端身份和 `redirect_uri` 得到确认之前，浏览器留在本服务的错误页上，不向 `redirect_uri` 跳转；之后的拒绝才带着 `error` 跳回客户端。
- 判断登录状态时会话存储出故障，答 `500`，不当成「没登录」。
- 令牌端点的错误体是 RFC 6749 的 `{"error", "error_description"}`，不是统一错误格式；服务自身的故障仍是统一格式的 `500`。
- 同意页和错误页是服务端渲染的 HTML，不加载外部资源，禁止脚本和被嵌入；客户端自称的名字转义后显示。

### 配置与限流

- `mcp.oauth` 的配置在启动时检查，不合格就拒绝启动：`issuer` 只有协议和主机，release 模式必须是 https；`login_url` 是绝对地址；登记的客户端要有 `client_id`、`name` 和至少一个合规的 `redirect_uri`。
- 发现文档和令牌端点只算 `api` 限流规则，授权端点另外再算 `auth` 规则（见[按 IP 限流](../限流/01-按IP限流.md)）。

## 2. 数据模型与代码入口

| 表 / 模块 | 位置 | 说明 |
| --- | --- | --- |
| 表与迁移 | 无 | 授权不落 PostgreSQL；用户来自用户域的表 |
| Redis：待同意的请求 | key `auth:challenge:oauth_request:<请求编号>` | 通过检查的授权请求（JSON），TTL 10 分钟，取出即删 |
| Redis：授权码 | key `auth:challenge:oauth_code:<授权码>` | 同一份请求（JSON），TTL 1 分钟，取出即删 |
| Redis：客户端文档缓存 | key `oauth:client:<client_id 的 SHA-256 十六进制>` | 校验通过的客户端（JSON），TTL 5 分钟到 24 小时，默认 1 小时 |
| Redis：授权的会话 | key `auth:session:<会话 ID>`、`auth:user_sessions:<用户 ID>` | 与浏览器会话共用，TTL 是 `jwt.refresh_token_expire`，见 [会话与令牌](../认证/01-会话与令牌.md) |
| 领域规则 | `services/api/internal/domain/oauth/` | 客户端、`redirect_uri`、PKCE、协议错误码、scope、有效期和缓存 key 的常量 |
| 流程 | `services/api/internal/application/oauth/usecase.go` | 校验授权请求、记录同意、换令牌和续期、给 `/mcp` 验令牌；授权这种会话的定义。测试 `usecase_test.go` |
| 会话内核 | `services/api/internal/application/session/` | 开会话、签令牌、验令牌、续期 |
| 客户端解析与抓取 | `services/api/internal/infrastructure/external/clientmetadata/` | `resolver.go`：登记的客户端、文档校验、缓存；`fetcher.go`：抓取的限制；`address.go`：公网地址判断；测试 `clientmetadata_test.go` |
| 一次性存储 | `services/api/internal/infrastructure/persistence/redisstore/challenge_store.go` | 待同意的请求和授权码；会话在同目录的 `session_store.go` |
| HTTP | `services/api/internal/transport/http/handler/oauth_handler.go`、`oauth_pages.go` | 两份发现文档、授权端点、令牌端点；同意页和错误页的模板与响应头；测试 `oauth_handler_test.go`。请求和响应的形状在 `services/api/internal/transport/http/dto/oauth/` |
| 路由与限流 | `services/api/internal/transport/http/router/router.go` | 六个端点的注册和各自的限流规则；`contract_test.go` 核对与共享契约一致的名字 |
| 组装 | `services/api/internal/bootstrap/oauth.go` | 启动时检查 `mcp.oauth`，把登记的客户端、抓取器、会话服务接起来 |
| 配置 | `services/api/config/config.yaml` 的 `mcp.oauth` 段 | `enabled`、`issuer`、`login_url`、`client_metadata_documents`、`clients`；结构在 `services/api/internal/config/config.go`，部署用的示例在 `deploy/api/config.yaml` |

接口（字段见 [openapi.yaml](../../api/openapi.yaml)，接口约定里的名字见 [contract.yaml](../../api/contract.yaml) 的 `x-contract.mcp-oauth`）：

- `GET /.well-known/oauth-protected-resource`、`GET /.well-known/oauth-protected-resource/mcp`
- `GET /.well-known/oauth-authorization-server`
- `GET /oauth/authorize`、`POST /oauth/authorize`
- `POST /oauth/token`

## 3. 待办与进度

| 事项 | 状态 | 说明 |
| --- | --- | --- |

目前没有排期中的事项。

## 4. 关键决策

| 日期 | 决定 | 为什么，以及为什么不选另一种 |
| --- | --- | --- |
| 2026-11-25 | 一次授权就是用户的一个会话，放在浏览器会话的同一个存储里 | refresh token 单次使用的规则直接适用，`logout-all` 一次收回用户的全部会话和授权。给授权另建一套存储，`logout-all` 就管不到它 |
| 2026-11-25 | 授权的令牌是单独的类型加 `aud`，带 `aud` 的令牌只认本服务自己的密钥 | 交给 agent 的令牌打不开普通接口，浏览器会话的令牌也打不开 `/mcp`。沿用会话令牌的类型，agent 拿到的就是整个 API 的权限 |
| 2026-11-25 | 确认 `client_id` 存在、`redirect_uri` 属于它之前不跳转；先看登录会话，再解析客户端 | 没验证过的 `redirect_uri` 可能是攻击者的地址。先要求登录，陌生人就不能让本服务去抓任意地址 |
| 2026-11-25 | 没有动态注册端点，客户端只能预先登记或用 Client ID Metadata Document | `CLAUDE.md` 和接口定义记的理由只有一条：MCP 授权规范（2026-07-28 版）已弃用动态注册。其它考虑未记录 |
| 2026-11-25 | 抓取文档时在建立连接的那一刻检查地址，不为开发环境放宽 | 只在抓取前检查域名，挡不住解析到内网的域名和第二次解析给出不同结果的 DNS 重绑定。开发机抓不到文档时改用预先登记 |
| 2026-11-25 | 令牌端点只算 `api` 限流规则，授权端点加算 `auth` | 令牌端点由程序调用，常常很多用户共用一个出口地址，授权码和令牌本身猜不出来。授权端点可能触发对外抓取，还要用户做决定 |

理由出自对应代码的注释、测试，以及 `CLAUDE.md` 和 [代码规范](../../dev/01-代码规范/README.md) 里 MCP 与 OAuth 的条目；日期是这个行为进入仓库的提交日期。

## 5. 变更史

| 日期 | 语义上变了什么 |
| --- | --- |
| 2026-11-25 | 带 `aud` 的令牌只接受本服务自己签发的：`jwt.trusted_public_keys` 里别的签发方签出的 `mcp_access` 令牌一律拒绝 |
| 2026-11-25 | 授权服务器上线：两份发现文档、授权端点和同意页、令牌端点；客户端来自预先登记或 Client ID Metadata Document；令牌类型 `mcp_access` / `mcp_refresh` |
