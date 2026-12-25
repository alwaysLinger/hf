# M32 · Sentry 装配与联测

[上期](../m31/README.md) · [基线 e286f13](https://github.com/hyperf/hyperf-go/commit/e286f13b7b7eb86c8696a99b6ab5b328e583a59a) · [108 组件矩阵](Hyperf_Go_M32_108组件迁移进度.csv) · [API 快照](api.txt) · [新增声明及字段](api-additions.txt) · [手册](../../docs/services/sentry.md)

本期直接覆盖 logger、metric、tracer、di、exception-handler，其他 103 项沿用上期。手动客户端保持兼容。框架主模块不新增依赖。使用 [官方 Go SDK v0.50.1](https://github.com/getsentry/sentry-go/releases/tag/v0.50.1) 作为临时对照程序，沿用现有传输以保留队列、关闭、脱敏和应用实例隔离。引入完整 SDK 会增加依赖和传输管理，当前只对照共同字段。根据 [SDK 变更记录](https://github.com/getsentry/sentry-go/blob/v0.50.1/CHANGELOG.md) 0.31.0 已移除 Profiling。本期单独提供 Go 原生本地 CPU 剖析。

## 验收

- 通过 kernel.Build 装配 HTTP 请求，验证中间件顺序、启动回滚、应用关闭、未采样日志和指标、OTel 联动及剖析标签。
- 验证固定日志名、计数、瞬时值、分布、非法数值和敏感字段排除。复跑异常、操作轨迹、限流与关闭测试。
- 使用进程级 CPU 采集验证输出格式、超时上限、独占、取消、释放和写入失败。
- 启动校验过的 [Relay 26.12.2](https://github.com/getsentry/relay/releases/tag/26.12.2) 代理。框架和官方 SDK 分别向回环端点发送合成日志及三类指标，在本机接收端比较转发的类型、级别、数值和环境，并验证框架链路标识、异常、事务和签到。未连接托管项目。代理转发无法验证后端索引、查询、展示和告警。

## 复测

Linux amd64，Go 1.26.12 和 1.27.0。核心检查使用已缓存的主模块。联测需要 Python 3、curl、可用的 GitHub Releases 和 Go 模块代理，以及空闲回环端口 18774、18775。SDK 只在临时模块内编译。测试无需真实 DSN。

~~~bash
make sentry-check
make sentry-live
bash scripts/check.sh
~~~

提交标记 `[m32-live]` 触发双版本专项，逐项核对 10 个核心测试和 1 个 Relay 联测，同时校验公开声明、类型兼容性及格式。结果以对应提交的 [Actions](https://github.com/hyperf/hyperf-go/actions/workflows/ci.yml) 为准，发版继续独立。
