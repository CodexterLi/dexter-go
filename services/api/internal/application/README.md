# Application Layer（应用编排层）

这一层是 DDD 的**应用服务层**：业务入口在这里收口。它协调领域对象、仓储接口和基础设施接口完成一次完整的业务动作，并管理事务边界；SQL 和 Redis 的实现在 `infrastructure`，纯领域规则在 `domain`。

## 当前子包

| 子包 | 形态 | 职责 |
| --- | --- | --- |
| `session/` | Service | 会话内核：开会话、签令牌、验令牌、续期、登出、吊销。所有登录方式都在这里结束 |
| `wallet/` | UseCase | 钱包登录（Sign-In with Ethereum），首次登录自动注册 |
| `passkey/` | UseCase | passkey（WebAuthn）的注册与登录 |
| `oauth/` | UseCase | `/mcp` 的 OAuth 2.1 授权服务器：授权、同意、换令牌 |
| `apikey/` | Service | API Key 的创建、校验、吊销 |
| `user/` | Service | 用户读取 + Redis 缓存；记录登录（更新最后登录时间并清缓存） |

## 会话内核与登录方式

```text
wallet ──┐
passkey ─┼──▶ session.Service ──▶ domain/auth.SessionStore（Redis）
oauth ───┘         │
                   └──▶ pkg/auth/jwt（签名 / 验签）
```

- 登录方式只负责证明「这是谁」，然后调 `session.Service.Start`；它们不签令牌，也不碰 `SessionStore`。所以无论怎么登录，得到的令牌和会话都一样，登出和吊销也只有一处实现。
- 新增登录方式（邮箱密码、第三方登录）：新建一个包，依赖 `user.Repository` 和本包定义的窄接口

  ```go
  // SessionStarter opens the session a sign-in ends in.
  type SessionStarter interface {
      Start(ctx context.Context, userEntity *user.User) (*session.TokenPair, error)
  }
  ```

  再在 `bootstrap/assemble.go` 里把浏览器会话的 `session.Service` 传给它。`Start` 会拒绝已停用的账号，登录方式不必（也无法）绕过。
- 一种令牌用途对应一种 `session.Kind`（令牌类型 + 可选的 `aud`）和一个 `session.Service` 实例，共用同一个 `SessionStore`：浏览器会话是 `session.Browser()`，MCP 授权是 `oauth.SessionKind`。不同 `Kind` 的令牌互不通用，`RevokeAll` 一次结束用户的全部会话和授权。新增令牌用途时另起一种 `Kind`，不要给已有的加开关。

## 两种形态

- **Service**：单领域业务或横切能力，无事务编排。对外是 `Service` 接口 + `NewService`，文件 `service.go`。
- **UseCase**：跨领域编排、事务保证、聚合多数据源。对外是 `UseCase` 结构体（一个包里有多个时用 `{Business}UseCase`），文件 `usecase.go`；事务用 `TxManager.WithTx`；对其它 application 包的依赖用**本包定义的窄接口**描述。

判据是「有没有跨领域协作或事务边界」，不是「用了几个仓储」。纯转发仓储的 CRUD 不需要为了套层级包一层。

## 依赖方向

```text
transport ──▶ application ──▶ domain（接口）
                                  ▲
                          infrastructure（实现）
```

- application 只依赖 `domain` 定义的接口，不 import `infrastructure`；具体实现由 `bootstrap/assemble.go` 在启动时传入。
- application 不依赖 HTTP DTO，不读 Gin context，不操作 Cookie。
- 登录成功后，登录方式通过本包定义的 `LoginRecorder` 窄接口调 `user.Service.RecordLogin`，不直接调 repository 的 `UpdateLastLogin`：`user.Service` 同时清掉它缓存的用户，查询接口才不会返回旧的最后登录时间。

## 测试

- 每个包的测试用内存实现替换领域端口：多个包共用的（用户仓储、会话存储、challenge 存储、登录记录）在 `internal/testkit/`，只有一个包用的留在该包的测试里。
- 过期、宽限期这类与时间有关的行为用 `testing/synctest` 的虚拟时钟。
- `wallet` 用一个记录调用的 `SessionStarter` 桩；`passkey`、`oauth` 接上真实的 `session.Service`，因为它们要验证「得到的就是一个普通会话」「授权随会话一起吊销」。
