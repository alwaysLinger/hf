# M31 · 可观测性与 Sentry

[上期](../m30/README.md) · [基线 9e2bb4e](https://github.com/hyperf/hyperf-go/commit/9e2bb4e653199c81e433b5b123ac2efff03e7658) · [108 组件矩阵](Hyperf_Go_M31_108组件迁移进度.csv) · [API 快照](api.txt) · [新增声明及字段](api-additions.txt) · [使用说明](../../docs/services/sentry.md)

直接验证 tracer、metric、logger、exception-handler 和 async-queue。其余 103 行沿用上期。新增独立包 src/sentry，不改变 108 项清单或引入第三方 Go 依赖。发版保持独立。

| 验收对象 | 检查内容 |
| --- | --- |
| 跨队列追踪 | 从 HTTP 请求上下文向 Redis Streams 投递，结束上游请求后消费，经 RPC 客户端、尝试和服务端查询 MySQL。Collector 导出 7 个父子相连的跨度，未采样请求仍计入共 14 次操作 |
| 指标与日志 | HTTP 抓取 Prometheus 文本、并发计数、请求关联和敏感内容排除。未部署 Prometheus 服务 |
| 异常处理 | HTTP 4xx、取消、普通错误、超时、永久错误和 panic 分类，保留原有返回及传播行为 |
| Sentry | 隔离 HTTP 接收端检查信封、认证、错误关联、轨迹、采样、事务与签到。另测队列溢出、429、关闭超时与并发关闭。未连接外部项目，不代表平台入库、展示或告警验收 |

## 复测

在 Linux x86_64 上用 Go 1.26.12 和 1.27.0 分别运行。核心测试使用已下载的 Go 模块与本机测试接收端。联测需要 Docker、curl、Python 3 和空闲回环端口 13306、16379、14318。脚本启动隔离的 MySQL 8.4、Redis 8.0 和经过校验的 OpenTelemetry Collector 0.143.0。

~~~bash
make telemetry-check
make telemetry-live
bash scripts/check.sh
~~~

提交标记 `[m31-live]` 开启双版本专项，每个版本要求 13 个核心测试、2 个联测逐项通过，并比较基线公开类型和 API 快照。以对应提交的 [Actions](https://github.com/hyperf/hyperf-go/actions/workflows/ci.yml) 日志为准。
