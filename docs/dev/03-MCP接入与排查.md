# 03 · MCP接入与排查

> 什么时候看这一篇：要让一个 MCP 客户端（Claude Code、Cursor、自己的脚本）连上 `api` 的 `POST /mcp`，或者连不上要查原因。不包括：加工具（[代码规范](01-代码规范/02-分层架构.md) 3.6），`/mcp` 和授权本身怎么运转（[features/MCP](../features/MCP/README.md)）。
>
> 「核对」里的命令和「出了问题」表的前七行，2026-12-18 在 Linux 上对着本机跑起来的 `api` 执行过（Go 1.27.4，本机的 PostgreSQL 16 和 Redis；API Key 是直接写进库的，没有走创建接口）。标了「未跑」的步骤没有实际执行。

## 前提

| 需要 | 检查 |
| --- | --- |
| `api` 在跑（[02-本地开发](02-本地开发.md)） | `curl -i "$API/health"` 是 200 |
| `mcp.enabled` 打开：开发用的示例配置开着，部署用的示例配置 `deploy/api/config.yaml` 关着 | 不带凭证 POST `/mcp` 得到 401，不是 404 |
| 走 OAuth 时 `mcp.oauth.enabled` 也打开 | 上面那个 401 带 `WWW-Authenticate` |

下文的 `API` 是 API 对外的地址（本机是 `http://localhost:8080`）；`KEY`、`SECRET` 放在环境变量里，不写进命令，也不贴进对话。

## 步骤

### 用 API Key 接入（未跑）

适合自己的脚本、CI，或者先跑通再说。

1. 登录后创建一把 key：`POST /api/v1/api-keys`，请求体 `{"name": "..."}`。响应里的 `secret` 只出现这一次。
2. 客户端每个请求带 `X-Api-Key` 和 `X-Api-Secret` 两个头。Claude Code：

   ```bash
   claude mcp add --transport http my-api "$API/mcp" --header "X-Api-Key: $KEY" --header "X-Api-Secret: $SECRET"
   ```

   其它客户端在它的 HTTP MCP 配置里填同一个地址和这两个头。

### 用 OAuth 接入（未跑）

适合给别人用的客户端：用户在浏览器里点同意，客户端只需要知道 `$API/mcp`，其余靠发现（流程见 [OAuth授权](../features/MCP/02-OAuth授权.md)）。先满足三件事：

1. `mcp.oauth.issuer` 是用户实际访问的 API 地址，只有协议和主机。本机可以是 `http://localhost:8080`，只有 release 模式要求 https。部署在反向代理后面时还要配 `server.trusted_proxies`，否则所有人共用代理地址的限流计数。
2. 客户端是本服务认识的：登记进 `mcp.oauth.clients`（`client_id`、`name`、`redirect_uris`，客户端要允许手填 `client_id`，如 Claude Code 的 `--client-id`），或者客户端用 Client ID Metadata Document 表明身份（`mcp.oauth.client_metadata_documents: true`）。本机抓不到文档时只能登记。
3. 前端登录页（`mcp.oauth.login_url`）登录成功后跳回 `return_to`，只跳以 `<issuer>/oauth/authorize?` 开头的地址。

## 核对

用 API Key 列工具。接口是无状态的，不用先 `initialize`：

```bash
curl -sS -X POST "$API/mcp" -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' -H "X-Api-Key: $KEY" -H "X-Api-Secret: $SECRET" -d '{"jsonrpc":"2.0","id":1,"method":"tools/list"}'
```

应该得到 `{"jsonrpc":"2.0","id":1,"result":{…,"tools":[…]}}`。

不带凭证：

```bash
curl -si -X POST "$API/mcp" -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' -d '{"jsonrpc":"2.0","id":1,"method":"tools/list"}' | grep -i -E '^HTTP|www-authenticate'
```

`mcp.oauth.enabled` 打开时应该是 `401` 加 `WWW-Authenticate: Bearer resource_metadata="<issuer>/.well-known/oauth-protected-resource/mcp", scope="mcp"`。

`make test-db` 里的启动测试做同样的两件事：组装整个应用，用 API Key 调通 `/mcp`，不带凭证时是 401 加 `WWW-Authenticate`。

## 回退

接入只改客户端的配置，删掉那条配置即可。服务端这边：API Key 用 `DELETE /api/v1/api-keys/{id}` 删掉；OAuth 授权没有单独收回的接口，`POST /api/v1/auth/logout-all` 连同全部授权一起结束。

## 出了问题

| 现象 | 原因和处理 |
| --- | --- |
| `/mcp` 是 404 | `mcp.enabled` 没开 |
| 401，没有 `WWW-Authenticate`，`message` 是 `missing X-Api-Key or X-Api-Secret` | `mcp.oauth.enabled` 没开，只收 API Key |
| 同时带了 `X-Api-Key` 和 Bearer 令牌还是 401，`message` 是 `invalid api credentials` | 带了 key 就只按 key 判断，不看令牌：key 或 secret 不对 |
| 400，`Accept must contain both 'application/json' and 'text/event-stream'` | `Accept` 只写了 `application/json`。两个都写，或者不写（curl 默认的 `*/*` 也算） |
| 415，`Content-Type must be 'application/json'` | 请求没带 `Content-Type: application/json` |
| 401，`WWW-Authenticate` 里有 `error="invalid_token"` | Bearer 令牌无效、过期，或者授权已经结束 |
| 启动失败，日志里是 `mcp.oauth: …` | `issuer` 不是只有协议和主机（带了路径或结尾的 `/`）、release 模式下不是 https，或 `login_url` 不是完整的 http(s) 地址 |
| 启动失败，日志里是 `mcp.oauth.clients: …` | 登记的客户端缺 `client_id` 或 `name`，或 `redirect_uris` 有一个既不是 https 也不是回环地址的 http |
| 用浏览器登录得到的令牌调 `/mcp`，401 | 设计如此：用 API Key 或走授权 |
| 授权时停在本服务的错误页，没有跳回客户端 | `client_id` 不认识，或 `redirect_uri` 与登记的不逐字相同。这种情况不跳转是有意的 |
| 授权页是 503，`The application's details could not be loaded right now` | 抓不到客户端的元数据文档：本机没外网，或 DNS 给的是保留地址（fake-IP 的 `198.18.x.x`）。把客户端登记进 `mcp.oauth.clients`，`client_id` 写那个文档地址；不要放宽地址检查 |
| 登录后又回到登录页，循环 | 登录页没有跳回 `return_to`；或者浏览器访问 `<issuer>/oauth/authorize` 时没带上 `access_token` Cookie：`cookie.domain` 要覆盖 `issuer` 的主机 |
| 同意页提交后是 `this authorization request expired or was already answered` | 待同意的请求 10 分钟过期、只能回答一次：从客户端重新发起 |
| 换令牌得到 `invalid_grant` | 授权码 1 分钟过期、只能试一次；或者 `code_verifier`、`redirect_uri` 与发起时不一致 |
| 令牌端点返回 `invalid_client` | 客户端带了 `client_secret`、client assertion 或 `Authorization` 头：这里只有公开客户端 |
| 客户端突然全部失效 | 用户调过 `logout-all`、账号被停用，或者同一个 refresh token 过了 10 秒宽限期又被用了一次（视为被复制，整个授权作废） |
| `/mcp` 是 500 | 会话存储（Redis）或数据库故障，不是凭证问题。故意不答 401，免得客户端扔掉有效的令牌 |
| 429 | 限流：`/mcp`、发现文档和令牌端点算 `rate_limit.api`，授权端点另外再算 `rate_limit.auth` |
