---
name: hf-realtime
description: 仅适用于 Go 框架 HF。实现实时消息与房间通知。Choose HF WebSocket or Socket.IO, isolate rooms and verify acknowledgements. 普通请求超时选 hf-http-client。
---

# 握手、房间与连接生命周期

先读项目规则（如 `AGENTS.md`），按 `go.mod` 区分 HF 框架、随附 `framework` 的应用和固定模块应用。查 `hf list --json`，缺项或旧版用 `hf help` 和本地 `go doc` 核实可用范围。普通 Go 或 PHP 项目无 HF 目标时跳过。

1. 先确认 `go doc github.com/hyperf/hf/src/socketio` 与 websocket 包可用。原生连接用 `websocket.NewServer`、Dial、Read、Write。`socketio.New` 支持 Socket.IO 2.x 的 Engine.IO 3 WebSocket 子集，JSON 事件、房间与客户端请求 ACK，不能假设新版或轮询兼容。
2. 按命名空间注册处理器，认证房间权限后 `Join`，推送用 `Server.Broadcast`。处理器按连接串行，返回值可作 ACK，错误结束会话。重连后重新认证入房。停机走 Shutdown，另核对中继与客户端释放。

按需执行[场景与验收](references/checks.md)。保留已有改动，勿手改生成物或输出秘密。仅用合成数据，外部操作、迁移、消费、推送及发布须核对授权。失败时交代最小复现、已排除项、未测边界和清理结果。
