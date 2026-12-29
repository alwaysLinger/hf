---
name: hf-response
description: 仅适用于 Go 框架 HF。统一错误响应又不重复写正文。Map HF HTTP exceptions and handle committed responses or short writes. 请求绑定选 hf-validation。
---

# 统一错误映射与写出后的诊断

先读项目规则（如 `AGENTS.md`），按 `go.mod` 区分 HF 框架、随附 `framework` 的应用和固定模块应用。查 `hf list --json`，缺项或旧版用 `hf help` 和本地 `go doc` 核实可用范围。普通 Go 或 PHP 项目无 HF 目标时跳过。

1. 返回 `(web.Response, error)`。`web.JSON(201, dto)` 编码成功再写 `Headers.Set("Location", path)`，重定向用 302 或 303 与可信站内地址。204 不写正文。异常链先匹配业务错误，最后 `web.JSONExceptions(nil)`，避免泄露底层消息。
2. Handled 在写出前，Terminated 在写出后、请求作用域释放前。状态提交后禁止追加错误正文。检查 `web.RequestEvent` 的 Err，区分原业务错误、短写和断开。成功写入也不能证明客户端收到。

按需执行[场景与验收](references/checks.md)。保留已有改动，勿手改生成物或输出秘密。仅用合成数据，外部操作、迁移、消费、推送及发布须核对授权。失败时交代最小复现、已排除项、未测边界和清理结果。

主线手册 · [响应与异常处理](https://github.com/hyperf/hf-docs/blob/main/web/response.md)
