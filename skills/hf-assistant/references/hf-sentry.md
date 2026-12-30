# 诊断 Sentry 采样与发送瓶颈

Sentry 满采样时出现事件丢弃怎么办？通用链路或 Prometheus 选 [hf-observability](hf-observability.md)。

Measure HF Sentry delivery, overload drops and shutdown flushing.

## 实施步骤

1. `hf new --with sentry demo` 生成的 HTTP 接入与手动 `sentry.Provider` 不重复注册。区分已采样根事务、异常、显式日志、指标和签到。用路由模板，检查 Envelope 的字段，禁发参数、令牌和原始错误。
2. 首次上报前 `client.SetSendConcurrency(4)`，按接收吞吐调整。队列满时普通事件丢弃，最后一席留给异常也不保证必达。停止生产后 `client.Shutdown(ctx)`，以 `client.Stats()` 和 `client.DropStats()` 对照接收端，主动未采样另计。

在可能改写状态或提前返回的中间件外层安装一次观测。异常映射后复核 403、422、超时和直接返回 5xx 的记录。重复安装会重复计算事务与操作。检查上报内容与标准日志是否脱敏。

## 核验

在目标版本运行 `go doc github.com/hyperf/hf/sentry.DropStats`，按本版本实际字段建立丢弃原因统计。

## 场景一 · 满采样对照

- 前置 本地受控 Envelope 接收器，速率、持续时间、缓冲和响应延迟固定。
- 操作 分别建 1 路与 4 路客户端，在同一负载下发送事务并穿插异常，逐轮排空后读取 `client.DropStats()`。
- 预期 按类型列产生、接收、确认、丢弃及未决，比较吞吐、CPU 和业务 p99。两项 Stats 汇总所有类型，分类明细需发送侧和接收侧另计。HTTP 成功不证明后台已索引。
- 失败与清理 接收端饱和时降低输入或采样，恢复并发配置并关闭客户端。

## 场景二 · 断网和脱敏

- 前置 隔离接收端可阻塞、拒绝和返回 429，业务内容含假标记。
- 操作 依次模拟断连、限流及停机中阻塞，用独立短期限调用 `client.Shutdown(ctx)`，检查可见 Envelope。
- 预期 上报失败不重放业务，关闭有界，限流与超时有记录，未泄露假标记。
- 失败与清理 释放阻塞和客户端，撤回测试 DSN，删除隔离收件数据。

主线手册 · [Sentry 独立组件](https://github.com/hyperf/hf-docs/blob/main/services/sentry.md)
