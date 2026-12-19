# 通知

给在线用户的实时通知：WebSocket 连接、按频道投递、Redis Stream 的发布与消费。对应 `services/api/internal/transport/websocket/`、`services/api/internal/infrastructure/messaging/`、`services/api/internal/domain/notification/`，Stream 客户端在 `pkg/infra/stream/`。

## 篇目

| 篇 | 内容 | 状态 |
| --- | --- | --- |
| [01-实时推送](01-实时推送.md) | Stream 里的通知推给 WebSocket 连接；发布方还没有调用者 | 🔄 部分 |
