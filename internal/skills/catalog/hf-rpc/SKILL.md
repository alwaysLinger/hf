---
name: hf-rpc
description: 仅适用于 Go 框架 HF。PHP Hyperf 调用 Go 服务。把已有服务暴露为 JSON-RPC。Generate HF JSON-RPC methods and verify HTTP, TCP and multiplexed framing. protobuf 服务选 hf-grpc。
---

# 类型化 JSON-RPC 与传输边界

先读项目规则（如 `AGENTS.md`），按 `go.mod` 区分 HF 框架、随附 `framework` 的应用和固定模块应用。查 `hf list --json`，缺项或旧版用 `hf help` 和本地 `go doc` 核实可用范围。普通 Go 或 PHP 项目无 HF 目标时跳过。

1. 在含 rpc 的应用执行 `hf make rpc billing`，核对 `/billing/echo`。`//hyperf:rpc` 与手工 `rpc.Register` 二选一。业务错误只返回可公开的 `*rpc.Error`，`rpc.Invoke` 的幂等标记控制能否安全重试，全部尝试共享预算。
2. HTTP 与 `Server.ServeTCP` 分开启动。后者按长度前缀顺序处理，用 `rpc.Exchange`。需并发乱序时另配支持请求编号的对端和 `protocol.NewMux`，两种帧不可混接。
3. PHP Hyperf 的 `multiplex.default` 客户端连接独立的 `rpc.NewMultiplexServer`。按路径注册处理器，自行解码 `Data` 并筛选可透传的 `Context`。为 `ServeTCP` 设置连接上限、每连接并发上限及读写期限，处理器须响应取消。只兼容 JSON 分支。

按需执行[场景与验收](references/checks.md)。保留已有改动，勿手改生成物或输出秘密。仅用合成数据，外部操作、迁移、消费、推送及发布须核对授权。失败时交代最小复现、已排除项、未测边界和清理结果。

主线手册 · [RPC 服务与客户端](https://github.com/hyperf/hf-docs/blob/main/services/rpc.md)
