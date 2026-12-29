---
name: hf-observability
description: 仅适用于 Go 框架 HF。跨 HTTP 和队列追踪一次请求。Trace HF HTTP requests through jobs, Prometheus metrics and OpenTelemetry. Sentry 送达率选 hf-sentry。
---

# 关联日志、指标与追踪链路

先读项目规则（如 `AGENTS.md`），按 `go.mod` 区分 HF 框架、随附 `framework` 的应用和固定模块应用。查 `hf list --json`，缺项或旧版用 `hf help` 和本地 `go doc` 核实可用范围。普通 Go 或 PHP 项目无 HF 目标时跳过。

1. 同一进程共享 `telemetry.Recorder`，子操作用 `telemetry.Measure` 的回调 ctx，业务日志用 `telemetry.Correlate`。`web.ReportFailures(signals)` 装在追踪上下文内部。`rec.PublishJob` 与 `rec.JobHandler(signals.GuardJob(handle))` 传递关联信息，消费者另设超时。
2. `signals.Prometheus()` 按进程暴露，限制访问。id、用户、路径和业务内容不做指标标签。完整模块才按需接入 telemetry/otel、otlp，结束后用独立期限 ForceFlush 与 Shutdown。

按需执行[场景与验收](references/checks.md)。保留已有改动，勿手改生成物或输出秘密。仅用合成数据，外部操作、迁移、消费、推送及发布须核对授权。失败时交代最小复现、已排除项、未测边界和清理结果。

主线手册 · [指标、日志与链路追踪](https://github.com/hyperf/hf-docs/blob/main/services/observability.md)
