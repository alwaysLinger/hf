# 历史技术文档索引

以下内容保留至 M19。新项目请阅读[当前开发手册](../../docs/README.md)。

[架构与开发约定](architecture.md) · [应用源码](../../src) · [阶段产物](../README.md) · [GitHub Actions](../../.github/workflows/ci.yml)

## 当时的框架

| 主题 | 文档 |
| --- | --- |
| 运行时 | [应用生命周期](components/application/README.md) · [配置](components/config/README.md) · [服务提供者](components/provider/README.md) · [容器](components/di/README.md) |
| 请求与扩展 | [HTTP](components/web/README.md) · [上下文](components/contextx/README.md) · [中间件](components/pipeline/README.md) · [事件](components/event/README.md) |
| 代码生成 | [切面](components/aspect/README.md) · [方法织入](components/weaving/README.md) |
| 持久化与消息 | [连接池](components/poolguard/README.md) · [PHP 对照](components/php/README.md) · [订单、消息与进程复测](../m4/docs/README.md) |
| 后台任务 | [M4-B 接入指南](../m4-b/docs/README.md) · [RabbitMQ 与 Kafka](../m4-b/docs/brokers.md) · [JetStream 与 NSQ](../m4-b/docs/nats-nsq.md) · [DAG 与调度](../m4-b/docs/dag-schedule.md) |
| 微服务 | [M5 订单与 RPC](../m5/docs/README.md) · [gRPC 与 HTTP/2](../m5/docs/grpc.md) · [服务发现](../m5/docs/discovery.md) · [配置中心](../m5/docs/configcenter.md) |
| 可选扩展 | [M6 订单查询与开发工具](../m6/docs/README.md) · [长连接](../m6/docs/connections.md) · [搜索和存储](../m6/docs/storage.md) · [语言及模板](../m6/docs/presentation.md) · [发行与回退](../m6/docs/release.md) |
| 应用与发行 | [M7 快速开始](../m7/docs/README.md) · [CLI](../m7/docs/cli.md) · [运行时](../m7/docs/runtime.md) · [独立示例](../m7/docs/demo.md) · [稳定性](../m7/docs/performance.md) · [依赖](../m7/docs/dependencies.md) · [发行演练](../m7/docs/release.md) |
| 通用组件 | [M8 接入](../m8/docs/README.md) · [通用工具](../m8/docs/foundation.md) · [验证与资源](../m8/docs/validation-resource.md) · [模型和迁移](../m8/docs/database.md) · [缓存和会话](../m8/docs/cache-session.md) |
| ORM 与数据库 | [M9 升级](../m9/docs/README.md) · [模型和关系](../m9/docs/orm.md) · [查询与方言](../m9/docs/query-dialects.md) · [连接池和模型缓存](../m9/docs/pool-cache.md) · [代码生成](../m9/docs/cli.md) |
| 数据迁移与一致性 | [M10 升级](../m10/docs/README.md) · [事务迁移](../m10/docs/migrations.md) · [现有表建模](../m10/docs/schema.md) · [脏字段](../m10/docs/dirty.md) · [主从与失效补偿](../m10/docs/consistency.md) |
| Web 应用 | [M11 API 生成与路由](../m11/docs/README.md) · [参数绑定](../m11/docs/binding.md) · [上传](../m11/docs/upload.md) · [认证授权与限流](../m11/docs/access.md) |
| 异步任务与调度 | [M12 可靠投递](../m12/docs/README.md) · [开发命令](../m12/docs/cli.md) · [三种驱动](../m12/docs/drivers.md) · [进程恢复](../m12/docs/crash.md) · [定时调度](../m12/docs/schedule.md) |
| 微服务调用与治理 | [M13 接入](../m13/docs/README.md) · [生成 RPC](../m13/docs/cli.md) · [PHP 互通](../m13/docs/interop.md) · [订单 gRPC](../m13/docs/grpc.md) · [服务发现](../m13/docs/discovery.md) |
| 配置与可观测性 | [M14 接入](../m14/docs/README.md) · [热更新与回滚](../m14/docs/config.md) · [日志和指标](../m14/docs/signals.md) · [OpenTelemetry](../m14/docs/otlp.md) |
| 依赖注入、切面与组件 | [M15 接入](../m15/docs/README.md) · [作用域](../m15/docs/scope.md) · [接收者切面](../m15/docs/aspects.md) · [与 Hyperf 的差异](../m15/docs/parity.md) |
| 应用骨架与部署 | [M16 创建项目](../m16/docs/README.md) · [多环境配置](../m16/docs/config.md) · [商品目录](../m16/docs/catalog.md) · [异步任务](../m16/docs/tasks.md) · [部署](../m16/docs/build.md) |
| 服务与调用生命周期 | [M17 生成服务](../m17/docs/README.md) · [配置](../m17/docs/options.md) · [调用与释放](../m17/docs/lifecycle.md) · [Redis Streams](../m17/docs/streams.md) · [API 兼容](../m17/docs/compatibility.md) |
| 部署与稳定性 | [M18 部署预检](../m18/docs/README.md) · [摘流与停机](../m18/docs/shutdown.md) · [重试与恢复](../m18/docs/queue.md) · [持续负载](../m18/docs/soak.md) |
| 组件行为与迁移边界 | [M19 审计](../m19/docs/README.md) · [DI 与 AOP](../m19/docs/di-aop.md) · [ORM](../m19/docs/orm.md) · [校验](../m19/docs/validation.md) · [集合与雪花 ID](../m19/docs/utilities.md) · [Beta 准入](../m19/docs/beta.md) |

## 评估与报告

[最初计划](plan/Hyperf_Go重写评估计划与交付物.md) · [前三轮及 G0 系列](assessment.md) · [M1](../m1/Hyperf_Go_M1框架迁移评估.md) · [M2](../m2/Hyperf_Go_M2框架迁移评估.md) · [M3](../m3/Hyperf_Go_M3框架迁移评估.md) · [M4](../m4/docs/Hyperf_Go_M4框架迁移评估.md) · [M4-B](../m4-b/docs/README.md) · [M5](../m5/docs/README.md) · [M6](../m6/docs/README.md) · [M7](../m7/docs/README.md) · [M8](../m8/docs/README.md) · [M9](../m9/docs/README.md) · [M10](../m10/docs/README.md) · [M11](../m11/docs/README.md) · [M12](../m12/docs/README.md) · [M13](../m13/docs/README.md) · [M14](../m14/docs/README.md) · [M15](../m15/docs/README.md) · [M16](../m16/docs/README.md) · [M17](../m17/docs/README.md) · [M18](../m18/docs/README.md) · [M19](../m19/docs/README.md)

## 复查旧版本

历史报告描述当时的实现，报告内的命令以各自的复测目录为起点。在仓库根目录执行下列命令，会将 M3 所需的快照、文档和证据组合到一个新的临时目录，同时还原依赖的 M2。使用其它阶段时替换 `m3` 即可，可选值见 `python3 scripts/stage.py --help`。旧示例在工作区之外运行，保留原始模块路径。

~~~bash
work="$(mktemp -d)"
python3 scripts/stage.py m3 "$work"
(cd "$work/m3" && python3 verify/recorded.py)
~~~

当前 M4、M4-B、M5、M6、M7、M8、M9、M10、M11、M12、M13、M14、M15、M16、M17、M18、M19 和后续新能力直接从主线运行。生成或查看 M4 页面时，在根目录执行 `python3 scripts/build-view.py`，再打开 [HTML 产物](../m4/Hyperf_Go_M4验证全景.html)。
