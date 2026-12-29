---
name: hf-grpc
description: 仅适用于 Go 框架 HF。对接已有 gRPC 服务。Integrate grpc-go with HF unary and streaming interceptors. JSON-RPC 入口选 hf-rpc。
---

# 复用已有 protobuf 契约

先读项目规则（如 `AGENTS.md`），按 `go.mod` 区分 HF 框架、随附 `framework` 的应用和固定模块应用。查 `hf list --json`，缺项或旧版用 `hf help` 和本地 `go doc` 核实可用范围。普通 Go 或 PHP 项目无 HF 目标时跳过。

1. 确认完整依赖 `go doc github.com/hyperf/hf/grpc`，精简运行时不含此包。与 grpc-go 区分别名。保留 .proto 生成的客户端和注册函数，用 HF 的 `grpc.NewClient`、`grpc.NewServer` 传各自凭据，核实消息上限与一元超时。
2. 元数据用 `grpc.WithRequestID` 与 `grpc.RequestID`，错误按状态码分支。流式显式安装 `StreamClient` 与 `StreamServer(maxLifetime)`，客户端给截止时间。`CloseSend` 后仍需读取至 EOF、终止状态或取消。

按需执行[场景与验收](references/checks.md)。保留已有改动，勿手改生成物或输出秘密。仅用合成数据，外部操作、迁移、消费、推送及发布须核对授权。失败时交代最小复现、已排除项、未测边界和清理结果。

主线手册 · [RPC 服务与客户端](https://github.com/hyperf/hf-docs/blob/main/services/rpc.md)
