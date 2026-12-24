# 项目演进与验证流程

[阶段产物](README.md) · [当前开发手册](../docs/README.md) · [M20 交付记录](m20/README.md)

以下为截至 M19 的原首页归档。阶段编号、能力边界和命令按当时的版本保留。当前流程以仓库根目录的 [AGENTS.md](../AGENTS.md) 为准。

## 一个框架，按能力组织

| 模块 | 实现与边界 |
| --- | --- |
| [运行时](../src/kernel) | [配置预检、启动回滚和关闭顺序](m7/docs/runtime.md)、容器、事件、HTTP 和命令调度 |
| [依赖注入](../src/di) · [切面](../src/aspect) · [组件装配](../src/internal/compiler) | [接口绑定与独立组件](m15/docs/README.md)、[作用域](m15/docs/scope.md)、[接收者切面](m15/docs/aspects.md) |
| [开发工具](../src/cmd/hf) | 生成项目、[生成 RPC](m13/docs/cli.md)、[生成任务与消费者](m12/docs/cli.md)、[生成 API](m11/docs/README.md)、[反查 MySQL 表生成模型](m10/docs/schema.md)、分析声明、装配检查、切面生成和开发期重启 |
| [HTTP](../src/web) · [数据](../src/data) · [异步](../src/async) | 主模块内的可组合能力。订单数据和消息部分目前为限定场景的原型 |
| [表单校验](../src/validation) · [资源投影](../src/resource) · [响应与异常](../src/web/json.go) | 表单授权、嵌套规则、条件字段、分页和按应用选择的异常处理链 |
| [日志](../src/logger) · [字符串](../src/stringable) · [宏](../src/macroable) · [序列化](../src/serializer) | 命名日志与分组、Unicode、类型化扩展和 JSON |
| [数据库](../src/database) · [缓存](../src/cache) · [会话](../src/session) | 多方言查询、[三种数据库的迁移和回退](m10/docs/migrations.md)、缓存回填和限时锁，见 [商品模块](../src/modules/products) |
| [ORM](../src/orm) · [模型缓存](../src/modelcache) | [事件、软删除与批量关联](m9/docs/README.md)、[脏字段](m10/docs/dirty.md)、[复制延迟与缓存失效补偿](m10/docs/consistency.md) |
| [通用队列](../src/queue) · [任务池](../src/task) · [进程](../src/process) · [计数器](../src/memory) | Redis Streams、RabbitMQ、Kafka、JetStream 和 NSQ，共用任务注册、确认和失败处理 |
| [调度](../src/schedule) · [任务图](../src/dag) | 定时执行、租约续期、依赖校验和有界并发 |
| [RPC](../src/rpc) · [gRPC](../src/grpc) · [HTTP/2](../src/httpclient) · [协议](../src/protocol) | HTTP 和 TCP 调用、独立 gRPC 双向互操作、通道关联 |
| [服务发现](../src/discovery) · [配置中心](../src/configcenter) · [治理](../src/governance) · [观测](../src/telemetry) | 动态节点、负载均衡、熔断、限流、重试、[版本回滚](m14/docs/config.md)、[指标和日志](m14/docs/signals.md)、[OTLP](m14/docs/otlp.md) |
| [WebSocket](../src/websocket) · [Socket.IO](../src/socketio) · [GraphQL](../src/graphql) · [Swagger](../src/swagger) | 长连接、房间广播、按请求批量加载与按服务生成 OpenAPI |
| [搜索](../src/elasticsearch) · [Scout](../src/scout) · [文件](../src/filesystem) | 版本化索引、事务提交后同步、本地与预签名对象读写 |
| [时间](../src/carbon) · [常量](../src/constants) · [计算](../src/rpn) · [翻译](../src/translation) · [视图](../src/view) · [模板](../src/viewengine) | 语言工具、显式编码与受限的 Blade 模板迁移 |
| [订单应用](../src/modules/checkout) · [生成结果](../src/wired) | 原有订单命令和新增的 `worker`、`supervise`、`schedule`、`reconcile`、`job-status`、`replay`、`rpc-find`、`rpc-tcp`、`realtime`、`openapi`、`receipt`、`observe` |
| [验证模块](../src/labs) · [指南](m4/docs/README.md) | 八个独立子模块与真实 PHP、数据库和消息代理的对照实验 |
| [历史归档](../src/archive) · [复查说明](history/README.md) | 初期评估与 M1–M3 的复测快照，排除在工作区之外 |

仓库根目录的 [go.mod](../go.mod) 定义主模块，[go.work](../go.work) 统一加载主模块及独立验证模块。详见 [monorepo 架构](history/architecture.md)。

## 阶段索引

| 阶段 | 入口 |
| --- | --- |
| 计划、三轮评估、G0 至 G0-F | [评估索引](history/assessment.md) |
| M1 内核与 HTTP | [源码与复测](m1/README.md) |
| M2 装配与开发工具 | [源码与复测](m2/README.md) |
| M3 数据、事务和缓存 | [源码与复测](m3/README.md) |
| M4 消息与进程 | [评估](m4/docs/Hyperf_Go_M4框架迁移评估.md) · [跨语言复测](m4/docs/README.md) · [原始记录](m4/evidence) |
| M4-B 公共组件与应用接入 | [指南](m4-b/docs/README.md) · [验收记录](m4-b/README.md) · [组件进度](m4-b/Hyperf_Go_M4-B_108组件迁移进度.csv) |
| M5 协议、治理与观测 | [指南](m5/docs/README.md) · [验收与差异](m5/README.md) · [组件进度](m5/Hyperf_Go_M5_108组件迁移进度.csv) |
| M6 可选扩展 | [指南](m6/docs/README.md) · [验收与差异](m6/README.md) · [组件进度](m6/Hyperf_Go_M6_108组件迁移进度.csv) |
| M7 框架工程化 | [使用指南](m7/docs/README.md) · [验收记录](m7/README.md) · [组件进度](m7/Hyperf_Go_M7_108组件迁移进度.csv) · [发行演练](m7/docs/release.md) |
| M8 通用组件 | [应用接入](m8/docs/README.md) · [双版本验收](m8/README.md) · [组件进度](m8/Hyperf_Go_M8_108组件迁移进度.csv) |
| M9 ORM 与数据库 | [接入与升级](m9/docs/README.md) · [双版本验收](m9/README.md) · [组件进度](m9/Hyperf_Go_M9_108组件迁移进度.csv) |
| M10 数据迁移与一致性 | [接入与升级](m10/docs/README.md) · [双版本验收](m10/README.md) · [组件进度](m10/Hyperf_Go_M10_108组件迁移进度.csv) |
| M11 Web 应用 | [接入与示例](m11/docs/README.md) · [双版本验收](m11/README.md) · [组件进度](m11/Hyperf_Go_M11_108组件迁移进度.csv) |
| M12 异步任务与调度 | [接入与示例](m12/docs/README.md) · [双版本验收](m12/README.md) · [组件进度](m12/Hyperf_Go_M12_108组件迁移进度.csv) |
| M13 微服务调用与治理 | [接入与示例](m13/docs/README.md) · [双版本验收](m13/README.md) · [组件进度](m13/Hyperf_Go_M13_108组件迁移进度.csv) |
| M14 配置与可观测性 | [接入与示例](m14/docs/README.md) · [双版本验收](m14/README.md) · [组件进度](m14/Hyperf_Go_M14_108组件迁移进度.csv) |
| M15 依赖注入、切面和组件 | [接入与示例](m15/docs/README.md) · [双版本验收](m15/README.md) · [组件进度](m15/Hyperf_Go_M15_108组件迁移进度.csv) |
| M16 应用骨架与部署 | [创建与配置](m16/docs/README.md) · [双版本验收](m16/README.md) · [组件进度](m16/Hyperf_Go_M16_108组件迁移进度.csv) |
| M17 服务接口与调用生命周期 | [生成与扩展](m17/docs/README.md) · [API 兼容规则](m17/docs/compatibility.md) · [验收与记录](m17/README.md) |
| M18 部署与稳定性 | [部署指南](m18/docs/README.md) · [可靠任务](m18/docs/queue.md) · [负载与故障验收](m18/README.md) |
| M19 组件行为与迁移边界 | [差分与接入](m19/docs/README.md) · [108 组件审计](m19/Hyperf_Go_M19_108组件迁移进度.csv) · [双版本复测](m19/README.md) · [Beta 准入](m19/docs/beta.md) |

## 验证与提交

`make workspace` 运行联合构建和竞态测试。`make test` 逐个脱离工作区验证主模块和独立模块。`make verify` 复核存档、文档链接及生成页面。`make generate` 刷新应用装配。`make check` 汇总上述检查并验证独立项目与本地代理安装，生成项只读比对。`make components` 检查通用组件与订单模板，`make acceptance` 运行稳定性测试和基准，`make preview` 打包四个 CLI 预览文件。

每阶段结束按 [AGENTS.md](../AGENTS.md) 将相关代码、文档、验证结果和 CI 改动提交至 `main`。已选定暂存范围时，可运行 `bash scripts/publish-stage.sh M15 "阶段摘要 [m15-live] [m15-preview]"`。脚本检查快照后普通快进推送，再回读远端。GitHub Actions 只读验证，不持有回写权限。

[Hyperf 固定源码](https://github.com/hyperf/hyperf/tree/111f4122bbd2551726df980a01c040e88bdb4d09) · [官方文档](https://hyperf.wiki/3.1/) · [上游许可](../LICENSE.hyperf)。历史资料保留各自依赖清单和许可。
