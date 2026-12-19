# 限流

管 `api` 服务对请求频率的限制：按客户端 IP 计数，超出额度答 429。对应 `services/api/internal/transport/http/middleware`（限流中间件）和 `services/api/internal/infrastructure/persistence/redisstore`（Redis 计数器），规则挂在 `services/api/internal/transport/http/router`。

## 篇目

| 篇 | 内容 | 状态 |
| --- | --- | --- |
| [01-按IP限流](01-按IP限流.md) | 按客户端 IP 固定窗口计数，超出答 429 | ✅ 已上线 |
