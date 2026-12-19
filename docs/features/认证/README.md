# 认证

管「这是谁」：会话内核（开会话、签令牌、认证请求、续期、登出），加上三种证明身份的办法：钱包签名、passkey、给程序用的 API Key。对应 `services/api/internal/application/` 下的 `session`、`wallet`、`passkey`、`apikey`，`services/api/internal/domain/` 下的 `auth`、`passkey`、`apikey`，以及共享的 `pkg/auth/`。MCP 客户端的 OAuth 授权在 [MCP](../MCP/) 域。

## 篇目

| 篇 | 内容 | 状态 |
| --- | --- | --- |
| [01-会话与令牌](01-会话与令牌.md) | 会话、令牌的签发与校验、续期、登出、密钥轮换 | ✅ 已上线 |
| [02-钱包登录](02-钱包登录.md) | EIP-4361 钱包签名登录，首次登录自动注册 | ✅ 已上线 |
| [03-Passkey](03-Passkey.md) | 已有账号注册 passkey，之后免钱包登录 | ✅ 已上线 |
| [04-APIKey](04-APIKey.md) | 给程序用的 key 与 secret，目前只有 `/mcp` 接受 | ✅ 已上线 |
