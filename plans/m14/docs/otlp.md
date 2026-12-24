# M14 · 将链路发送到 OpenTelemetry Collector

[SDK 桥接](../../../src/telemetry/otel/bridge.go) · [HTTP 导出器](../../../src/telemetry/otlp/exporter.go) · [字段映射](../../../src/telemetry/otlp/wire.go) · [传输与排空测试](../../../src/telemetry/otlp/exporter_test.go) · [指标与日志](signals.md)

## 接入应用

在应用启动时创建一个 SDK provider，传给应用内使用的录制器。示例演示一个进程的一次请求。长驻进程应复用 provider、录制器和导出器，等业务请求及后台任务全部退出后再执行排空。框架无需替换进程的全局 OpenTelemetry provider。

~~~go
package example

import (
    "context"
    "errors"
    "time"

    "github.com/huangdijia/hyperf-go/src/telemetry/otel"
    "github.com/huangdijia/hyperf-go/src/telemetry/otlp"
)

func traceOnce(ctx context.Context, work func(context.Context) error) error {
    exporter, err := otlp.New("http://127.0.0.1:4318/v1/traces")
    if err != nil {
        return err
    }
    provider, err := otel.NewProvider("shop", exporter)
    if err != nil {
        return errors.Join(err, exporter.Shutdown(ctx))
    }

    recorder := otel.NewRecorder(provider)
    request, end := recorder.Begin(ctx, "http", "checkout")
    err = work(request)
    if err != nil {
        end("error")
    } else {
        end("ok")
    }

    drain, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
    defer cancel()
    return errors.Join(err, provider.ForceFlush(drain), provider.Shutdown(drain))
}
~~~

调用下游时传递 `request`，由 SDK 生成子 Span。需要同时统计未采样的操作时，可将 `signals.Observe` 作为 `otel.NewRecorder` 的第二个参数。此导出器只处理链路，指标由 Prometheus 抓取，结构化日志交给应用日志通道。

## 导出内容

- `otlp.New` 接受完整接收地址。HTTPS 使用系统证书验证。明文 HTTP 仅接受数字回环 IP，例如 `127.0.0.1` 或 `[::1]`。地址须有路径，不能携带用户信息、查询参数或片段。请求直达指定目标，不使用环境代理，不跟随重定向。
- 每批按 `service.name` 分组。Span 仅携带链路与父子标识、时间、标志位、角色名称、类型、状态和两个允许的属性 `hf.role`、`hf.request_id`。原始操作名、事件、链接、异常详情和其他属性均不导出。Span 名称取 `hf.` 加固定角色，未知角色归入 `hf.other`。
- 服务名和请求编号限 1 至 128 个 ASCII 字母、数字及 `_.:-`。服务名缺失或非法时导出器回退到 `unknown_service`，非法请求编号省略。两者即使符合格式仍可能包含敏感业务信息，应使用无业务含义的关联标识。
- 时间戳为 Unix 纳秒十进制字符串，Trace ID 和 Span ID 为十六进制。状态码按 OTLP 枚举映射，成功为 1，错误为 2，未设置为 0。

## 故障与容量

SDK 桥接默认队列最多 2,048 条，每批最多 128 条，批处理超时为 250 毫秒。队列满时 SDK 可以丢弃新记录。直接调用导出器时单批上限为 4,096 条，未采样的 Span 跳过。

每批传输最多 3 次尝试，总预算取调用上下文剩余时间和 5 秒的较小值。传输失败或 HTTP 429、502、503、504 会触发带抖动的退避。`Retry-After` 指定的等待超过预算时直接返回错误。收到状态码 200 且媒体类型为 `application/json` 后，最多解析 64 KiB 响应。部分拒收返回错误且不重发，拒收数为零的警告按已接受处理。错误不会包含接收端原始诊断文本。

`Shutdown` 阻止新批次，等待已受理请求完成。后台已经失败的批次不会因为后续 `ForceFlush` 成功而恢复。排查时应结合 SDK 错误处理与 Collector 的接收、拒绝及导出记录。当前未实现持久化重发、去重、mTLS 客户端证书或自定义鉴权头。响应丢失后重试可能产生重复记录。

## 复测

本地接收测试覆盖状态映射、字段过滤、部分成功、限流、取消和并发关闭。真实 Collector 单独执行。在隔离环境启用 OTLP HTTP 接收器和 file exporter，确认接收地址对应空闲回环端口。

~~~bash
export GOWORK=off
go test -race -count=1 -v ./src/telemetry/otlp -run '^TestOTLP(SDK|Validation|Responses|ConcurrentShutdown)$'
M14_COLLECTOR_URL=http://127.0.0.1:4318/v1/traces \
  go test -race -count=1 -v ./src/telemetry/otlp -run '^TestOTLPCollector$'
~~~

`TestOTLPCollector` 校验两条记录的接收确认、主动刷新和关闭。Collector 的输出中应有一组 `service.name=hf-collector-test`，同一个 Trace 下包含 `hf.http` 和 `hf.sql`，SQL 的 `parentSpanId` 等于 HTTP 的 `spanId`，请求编号为 `otlp-smoke`。回环实测使用 Collector 0.143.0。

协议依据见 [OTLP/HTTP 规范](https://opentelemetry.io/docs/specs/otlp/#otlphttp)、[Span 消息定义](https://github.com/open-telemetry/opentelemetry-proto/blob/main/opentelemetry/proto/trace/v1/trace.proto) 和 [Go SDK 导出接口](https://pkg.go.dev/go.opentelemetry.io/otel/sdk/trace@v1.39.0#SpanExporter)。
