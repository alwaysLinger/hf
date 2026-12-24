# 按角色查看指标与关联日志

[Signals 源码](../../../src/telemetry/signals.go) · [验证用例](../../../src/telemetry/signals_test.go) · [日志工厂](../../../src/logger/logger.go)

一笔订单可以跨越 HTTP、RPC、SQL、Redis 和异步消费。先用 `role` 指标定位错误增加或耗时上升的环节，再用日志中的 `trace_id` 回看同一条链路。`request_id` 适合从调用方提供的请求编号开始排查。

## 在现有进程接入

在每个进程中创建一次 `Signals`，将 `Observe` 交给录制器。下例使用标准库 JSON 日志处理器，也可传入框架 `logger.Factory.Get` 返回的 `*slog.Logger`。

~~~go
package example

import (
    "context"
    "log/slog"
    "net/http"
    "os"

    "github.com/huangdijia/hyperf-go/src/telemetry"
)

func setup(mux *http.ServeMux) *telemetry.Recorder {
    log := slog.New(slog.NewJSONHandler(os.Stderr, nil))
    signals := telemetry.NewSignals(log)
    mux.Handle("/metrics", signals.Prometheus())
    return telemetry.NewRecorder(signals.Observe)
}

func query(ctx context.Context, rec *telemetry.Recorder, read func(context.Context) error) error {
    ctx, finish := rec.Begin(ctx, "sql", "order.lookup")
    outcome := "error"
    defer func() { finish(outcome) }()
    if err := read(ctx); err != nil {
        return err
    }
    outcome = "ok"
    return nil
}
~~~

调用 `Begin` 后把返回的上下文传给下游，并在操作结束时调用一次 `finish`。为避免重复计数，已有观测包装的操作无需再包一层。指标路由应放在受限的管理入口。已有的 `Recorder.Prometheus()` 仍提供 M13 聚合数据，需要两个视图时使用不同的路由。

## 指标口径

| 指标 | 口径 |
| --- | --- |
| `hf_operations_total{role}` | 每个角色已结束的操作数，包含未采样操作 |
| `hf_operation_errors_total{role}` | 结束状态不等于 `ok` 的操作数 |
| `hf_operation_duration_seconds_bucket{role,le}` | 累计耗时桶，上界为 0.001、0.01、0.1、1 秒和 `+Inf` |
| `hf_operation_duration_seconds_sum{role}` | 总耗时，按微秒累加后换算成秒 |
| `hf_operation_duration_seconds_count{role}` | 观测数，与该角色的 `+Inf` 桶及操作总数一致 |

固定角色为 `http`、`server`、`client`、`attempt`、`sql`、`redis`、`producer`、`consumer`、`config` 和 `other`。未知角色合并为 `other`。每次抓取从同一个快照生成 90 条时间序列，未发生过的角色也输出零值。计数保存在进程内，重启后从零开始。一次 RPC 客户端调用可能有多次 `attempt`，计算入口请求量时应单独选择 `role="http"`。

按角色查询最近五分钟的错误比例，角色无流量时不显示比例。

~~~promql
sum by (role) (rate(hf_operation_errors_total[5m]))
/
(sum by (role) (rate(hf_operations_total[5m])) > 0)
~~~

查询 SQL 与 Redis 操作在 100 毫秒内完成的比例。

~~~promql
sum by (role) (rate(hf_operation_duration_seconds_bucket{role=~"sql|redis",le="0.1"}[5m]))
/
(sum by (role) (rate(hf_operation_duration_seconds_count{role=~"sql|redis"}[5m])) > 0)
~~~

## 日志字段与边界

- 固定消息为 `operation`。成功记录使用 INFO 和 `outcome=ok`，其余使用 ERROR 和 `outcome=error`。`duration_us` 单位为微秒。
- `request_id`、`trace_id`、`span_id`、`parent_span_id` 仅进入日志。无效标识输出空字符串。根操作或跨链路父标识的 `parent_span_id` 为空。调用方应只传递无敏感内容的请求编号。
- `sampled` 表示追踪采样标志。未采样操作同样更新指标并提交日志，实际写入受日志级别和处理器控制。传入 `nil` 日志器仅收集指标。
- `Signals` 不输出原始方法名、URL、SQL、请求正文或错误文本。调用方附加的日志字段和自定义处理器由调用方负责控制。日志在锁外同步写入，慢速日志目标会影响请求耗时。

运行 `GOWORK=off go test -race -count=1 -v ./src/telemetry -run '^TestSignals'` 验证字段、桶边界、并发抓取和标签数量。

## 离线应用演练

在仓库根目录运行 `bash scripts/m14-demo.sh`。需要本机 Go 工具链、竞态检测所需的 C 编译器和构建 `hf` 的依赖缓存。[脚本](../../../scripts/m14-demo.sh)在临时目录创建并移动一个应用，使用空模块缓存和 `GOPROXY=off` 编译。依赖检查覆盖生成应用和临时测试代码，二者只引用标准库与离线框架。

脚本在临时测试中给真实生成的订单处理器接入读写开关与观测器。一次启动内按顺序放行、关闭、回滚、拒绝非法配置、恢复跟随文件，五次订单请求的响应码依次为 `200、503、200、200、503`。测试核对 HTTP 角色的 5 次操作和 2 次错误、配置角色的 5 次应用和 1 次错误，以及 3 次订单处理的父子日志关联。最后单独构建并运行订单命令。接入逻辑只存在于演练测试，正式应用需显式选择需要观测的调用。
