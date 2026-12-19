# 可观测性

`api` 和 `worker` 的链路追踪与指标（OpenTelemetry）。机制在 `pkg/core/telemetry`，HTTP 的接入在 `services/api/internal/transport/http/middleware`，gRPC 的接入在 `pkg/grpc/grpcutil`。

## 篇目

| 篇 | 内容 | 状态 |
| --- | --- | --- |
| [01-链路追踪与指标](01-链路追踪与指标.md) | 一次请求、一次 gRPC 调用、一个链上事件怎么成为 trace；导出什么、不导出什么 | ✅ 已上线 |
