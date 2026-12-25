# Sentry 独立组件

[开发手册](../README.md) · [日志、指标与追踪](observability.md) · [消息队列](queue.md)

完整框架模块提供 `github.com/hyperf/hyperf-go/src/sentry`。组件通过 HTTP 发送 Sentry Envelope，无全局初始化，也不自动读取环境变量。精简骨架未内置该包。若无需接入，省略这个包和回调即可使用日志、Prometheus 与 OpenTelemetry。

## 初始化

从应用配置读取项目的公开 DSN，使用 HTTPS。自托管服务可带路径前缀。仅允许数字回环地址使用 HTTP。不要使用含密钥密码的旧式 DSN。以下代码放在应用启动函数中，log 为应用的 slog 日志实例，provider 为已配置好的 OpenTelemetry TracerProvider。

~~~go
client, err := sentry.New(dsn, "production", "orders@1.2.0", 256)
if err != nil {
    return err
}
signals := telemetry.NewReportingSignals(log, client.Capture)
rec := otel.NewRecorder(provider, signals.Observe, client.Observe)
~~~

不使用 OpenTelemetry 时可调用 `telemetry.NewRecorder(signals.Observe, client.Observe)`。所有业务请求和任务结束后，用独立超时上下文调用 `client.Shutdown(ctx)`，等待缓冲中的事件发送完毕。应用仍负责关闭 OpenTelemetry provider。

## 接入方式

| 能力 | 应用接法 |
| --- | --- |
| HTTP 异常 | 在已建立请求跨度的上下文中使用 `web.ReportFailures(signals)`，保留原异常处理链 |
| 队列异常 | 用 `rec.JobHandler(signals.GuardJob(handle))` 处理携带追踪信息的任务 |
| 性能事务 | 在活动跨度内调用 `client.Transaction(ctx, "orders.create", run)`，将回调收到的上下文传给子操作 |
| 操作轨迹 | 将 `client.Observe` 注册到录制器。事务内先完成的子操作会形成 Breadcrumbs。需要轨迹时将 Guard 放在 Transaction 内部 |
| 定时任务 | 在 Sentry 预建监控项，使用 `client.Monitor(ctx, "nightly-report", run)` 发送开始和结束签到。错误返回或 panic 标记为失败 |

例如在已有 HTTP 或消费跨度中记录一次订单操作。将作用域内的上下文传给业务函数，确保其子跨度与异常关联在一起。

~~~go
return client.Transaction(ctx, "orders.create", func(work context.Context) error {
    return signals.Guard(work, "consumer", func() error {
        return createOrder(work)
    })
})
~~~

仅为已采样的根跨度发送事务，最多附带 128 个已完成子跨度。未采样请求仍能报告异常并关联最近 32 条操作轨迹。没有有效活动跨度时 Transaction 直接执行业务。事务名使用固定的字母数字和 `_.:-` 组合，最长 128 字节。监控标识允许字母数字、下划线及连字符，最长 50 字节。名称不合法会跳过相应上报，业务照常执行。

## 数据与故障边界

异常只使用分类、Go 类型名、文件名、函数名、行号及合法的请求和链路标识。返回错误的堆栈表示采集位置，panic 还可保留出错位置。不会复制原始错误文本、panic 值、请求体、业务负载或 SQL。请求编号、环境、版本、事务名及监控标识请使用无敏感信息的固定值或不透明编号。

发送队列容量可配置为 1 至 4096。队列满、发送失败、限流期间或关闭后均可能丢弃事件。单个请求超时三秒，拒绝重定向，不自动重试。限流会暂缓整个客户端发送。用 `client.Stats()` 读取 HTTP 成功响应数和丢弃数，启动和结束签到均单独计数。关闭超时将取消在途发送并丢弃余下事件。

该组件实现异常、性能事务、操作轨迹和定时签到。环境与版本用于标记事件，不会创建发布记录。暂未采集性能剖析、会话回放或完整日志流。
