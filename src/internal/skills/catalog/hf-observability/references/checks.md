# 关联日志、指标与追踪链路的验证

在目标版本运行 `go doc github.com/hyperf/hf/src/telemetry.Recorder.JobHandler`，确认如何包装消费回调。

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
