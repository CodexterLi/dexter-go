# MCP

给 AI agent 的入口：`POST /mcp` 上的工具接口，以及本服务作为它的 OAuth 2.1 授权服务器，发放只对 `/mcp` 有效的令牌。对应 `services/api/internal/` 下的 `transport/mcp`、`application/oauth`、`domain/oauth`、`infrastructure/external/clientmetadata`，以及 `transport/http` 里的 MCP 认证中间件和 OAuth 的 handler。会话内核在[认证](../认证/)域。

## 篇目

| 篇 | 内容 | 状态 |
| --- | --- | --- |
| [01-工具接口](01-工具接口.md) | `POST /mcp`：凭证、拒绝时的回答、现有工具 | ✅ 已上线 |
| [02-OAuth授权](02-OAuth授权.md) | `/mcp` 的 OAuth 授权：流程、客户端、令牌与错误 | ✅ 已上线 |
