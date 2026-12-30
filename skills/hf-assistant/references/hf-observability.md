# 关联日志、指标与追踪链路

跨 HTTP 和队列追踪一次请求？Sentry 送达率选 [hf-sentry](hf-sentry.md)。

Trace HF HTTP requests through jobs, Prometheus metrics and OpenTelemetry.

## 实施步骤

1. 同一进程共享 `telemetry.Recorder`，子操作用 `telemetry.Measure` 的回调 ctx，业务日志用 `telemetry.Correlate`。`web.ReportFailures(signals)` 装在追踪上下文内部。`rec.PublishJob` 与 `rec.JobHandler(signals.GuardJob(handle))` 传递关联信息，消费者另设超时。
2. `signals.Prometheus()` 按进程暴露，限制访问。id、用户、路径和业务内容不做指标标签。完整模块才按需接入 telemetry/otel、otlp，结束后用独立期限 ForceFlush 与 Shutdown。

追踪消息的名称包含保留前缀 `hf.trace.v1.`，总长度最多 255 字节。先升级消费者，再升级生产者。处理历史积压时，恰好只有 `context` 对象和 `body` 的 JSON 对象保留给旧信封。回退前先排空新版积压。

用真实 HTTP 逐项核对状态码、异常种类和操作计数。业务 4xx 的操作计失败，不发服务端异常。到期单报超时，主动取消不告警，5xx 只报一次。请求解析早于中间件，须用入口指标另计。

## 核验

在目标版本运行 `go doc github.com/hyperf/hf/telemetry.Recorder.JobHandler`，确认如何包装消费回调。

## 场景一 · 跨进程追踪

- 前置 已配置录制器和私有队列的两个进程，分别抓取指标。
- 操作 以 `X-Request-ID: demo-43` 调用投递接口，核对 HTTP、producer、consumer 的 trace_id、span_id、parent_span_id。
- 预期 关联连续，消费者有自己的期限。各自进程计数变化可解释，不用 HTTP 进程指标代表全部任务。
- 失败与清理 复核是否重造信封，排空测试消息，关闭采集器。

## 场景二 · 错误分类和脱敏

- 前置 测试路由可返回业务 4xx、内部错误或正常取消，使用合成敏感标记。
- 操作 分别请求并抓取 `/metrics`，对照 `hf_exceptions_total` 与错误观察回调次数。
- 预期 正常取消与 HTTP 4xx 被排除，内部错误只记一次。标签无请求编号，日志与导出不含合成敏感值。
- 失败与清理 检查重复 Guard 与日志属性，清理测试采集结果并停监听。

## PHP 对照边界

- 部分迁移 · `hyperf/logger`、`hyperf/metric`、`hyperf/tracer`

主线手册 · [指标、日志与链路追踪](https://github.com/hyperf/hf-docs/blob/main/services/observability.md)
