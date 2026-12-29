---
name: hf-sentry
description: 仅适用于 Go 框架 HF。Sentry 满采样时出现事件丢弃怎么办？Measure HF Sentry delivery, overload drops and shutdown flushing. 通用链路或 Prometheus 选 hf-observability。
---

# 诊断 Sentry 采样与发送瓶颈

先读项目规则（如 `AGENTS.md`），按 `go.mod` 区分 HF 框架、随附 `framework` 的应用和固定模块应用。查 `hf list --json`，缺项或旧版用 `hf help` 和本地 `go doc` 核实可用范围。普通 Go 或 PHP 项目无 HF 目标时跳过。

1. `hf new --with sentry demo` 生成的 HTTP 接入与手动 `sentry.Provider` 不重复注册。区分已采样根事务、异常、显式日志、指标和签到。用路由模板，检查 Envelope 的字段，禁发参数、令牌和原始错误。
2. 首次上报前 `client.SetSendConcurrency(4)`，按接收吞吐调整。队列满时普通事件丢弃，最后一席留给异常也不保证必达。停止生产后 `client.Shutdown(ctx)`，以 `client.Stats()` 和 `client.DropStats()` 对照接收端，主动未采样另计。

按需执行[场景与验收](references/checks.md)。保留已有改动，勿手改生成物或输出秘密。仅用合成数据，外部操作、迁移、消费、推送及发布须核对授权。失败时交代最小复现、已排除项、未测边界和清理结果。

主线手册 · [Sentry 独立组件](https://github.com/hyperf/hf-docs/blob/main/services/sentry.md)
