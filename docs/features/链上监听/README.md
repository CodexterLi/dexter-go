# 链上监听

`worker` 进程订阅链上合约事件，通过 gRPC 转给 `api`。对应 `services/worker/`，契约在 `pkg/proto/payment/v1/`，`api` 一侧的接收在 `services/api/internal/transport/grpc/`，两端共用 `pkg/grpc/grpcutil/`。

## 篇目

| 篇 | 内容 | 状态 |
| --- | --- | --- |
| [01-支付事件](01-支付事件.md) | 监听合约的支付事件，经 gRPC 通知 `api`；`api` 一侧的处理是占位 | 🔄 部分 |
