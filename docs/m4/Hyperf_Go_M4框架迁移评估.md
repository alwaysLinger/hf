# M4 · 异步任务与进程

2026-12-24　|　[源码入口](../../src)　|　[组件矩阵](../../plans/m4/Hyperf_Go_M4_108组件迁移进度.csv)　|　[复测方法](README.md)

## 结论

可以进入 M5 的协议、治理与观测验证。现有 Go 应用可以创建订单，在同一事务记录待发布事件，由 PHP 或 Go 接续处理，并在重复投递时保护订单投影。优先迁移具备稳定事件号、可重放、可核对副作用的任务。原生 PHP 作业、混合 Kafka 消费组和跨进程共享状态暂时保留隔离。

本阶段覆盖 10 个组件。108 项清单中，M1 到 M4 分别安排 9、21、14、10 项，共 54 项进入过阶段评估。各项的实现深度不同。其余 M5 为 30 项，M6 为 15 项，另有 9 项不单独迁移。进度按验证范围记录，不以 54/108 推算框架完成度。

## 一条贯穿四个阶段的订单链路

[shop](../../src/cmd/shop/main.go) 使用 M1 请求生命周期与 M2 生成的容器。`POST /orders` 通过切面进入 [checkout](../../src/modules/checkout/orders.go)，同一事务写入订单、M3 缓存失效标记和 M4 订单事件。原有 `m3_outbox` 只承载缓存标记。新增 `m4_outbox` 保存版本、租户、金额和快照，两个目标分别恢复。`relay` 和 `consume` 通过[同一应用的命令](../../src/modules/checkout/queue.go)复用数据库与 Redis 提供者。

[跨阶段验收](../../scripts/order-flow.py) 从同一份二进制启动 HTTP 和命令行进程。首次提交、原样重放分别返回 201、200。两次中继同一事件得到 `published`、`already_published`，随后两次消费得到 `applied`、`empty`。CI 另有[实际重投测试](../../src/async/live_test.go)，故意跳过首次确认，推进到期后重领，断言 SQL 只保留一份收件记录和一次投影更新。

## 两端互操作与故障

每个 Go 版本都分别连接 MySQL 8.4.13 和单机 TiDB 8.5.4，使用 Redis 8.0.2。每一种组合的 26 个订单场景内含 11 次 SIGKILL。计数按一套场景列示。[第一版原始记录](../../plans/m4/evidence/primary/mysql/orders.json) · [另一版本与数据库](../../plans/m4/evidence/go127/tidb/orders.json)

| 场景 | 观察与处理 |
| --- | --- |
| 双向发布 | PHP 与 Go 互相接收版本化 JSON。订单号超过 JavaScript 安全整数仍以字符串保真，金额保留四位小数。默认 PHP 序列化作业另用通道 |
| 发布中断 | 发布前终止可再次投递。已投递、尚未标记时终止会产生重复消息，结果依次为 applied 和 duplicate |
| 消费中断 | 收件事务未提交时终止，锁释放后可重做。提交后、确认前终止，重投只核对旧记录。超时队列需要执行恢复命令 |
| Redis 空窗 | PHP 原生驱动从列表取走消息后、加入 reserved 前强杀，五类队列均空，已发布 1、已收件 0。核对事件号后人工补发才恢复。Go 以 Lua 合并取出和登记，重新领取后旧确认被拒绝 |
| 高并发 | 6 个 PHP 加 6 个 Go 消费者并发接收同一事件。TiDB 初测有 3 次进入重试，去重查询改成锁定读取后，四组复测均为 1 次生效和 11 次重复 |
| 乱序 | 按 3、1、2 到达，三次收件，只有版本 3 修改投影。整组共 27 个事件、27 条收件、25 个订单和 25 次生效。该规则只适合完整快照，不能直接用于增量扣款 |
| 重试与停止 | 异常连续失败后进入失败队列，其他任务仍可处理。SIGTERM 停止新领取，当前处理完成，留下一条供接管。真实等待覆盖一次租期与一次延时，其余指定到期场景直接改动测试键分值 |

[原生 PHP 对照](../../plans/m4/evidence/primary/mysql/native.json) 显示，两个字节相同的作业被同时保留时，两次确认分别为 true、false。抛异常重试耗尽进入 failed。显式 RETRY 耗尽后未进入 failed。此版本夹具返回 REQUEUE 时，驱动向 retry 传入字符串，引发 TypeError，原消息已移除。回放报告保留这些差异。实验中的指定事件补发属于人工核对步骤，故意 DROP 的事件不能一律补发。

## 四类消息中间件

| 组件 | 实测结果 | 迁移决策 |
| --- | --- | --- |
| [RabbitMQ 4.0.5](rabbit/README.md) | 15 项。两个未路由消息都收到发布确认，Go mandatory 另收到 312 | 同时检查路由结果和发布确认，单独保留死信策略 |
| [Kafka 3.9.1](kafka/README.md) | 24 个键中默认分区落点差异 19 个。CRC32 适配后差异为 0。PHP 组协议 group 与 Go range 同时加入时拒绝，错误码 23 | 冻结分区规则，先退出旧组，确认组为空后按分区位点接管 |
| [NATS 2.11.8](nats/README.md) | Core 8 项、JetStream 4 项。Core 离线无补发，持久订阅可重投 | PHP 侧额外适配了 JetStream 请求与确认，不能视为原生完备支持 |
| [NSQ 1.3.0](nsq/README.md) | 12 项。PHP 回调抛异常后记录错误并 FIN，主动重排与失联可以重投。清理连接池出现 CLS 错误 | 明确异常分类与重试政策，复核连接退出 |

RabbitMQ 和 Kafka 另接入了 MySQL 实验。[RabbitMQ 接管](../../plans/m4/evidence/primary/brokers/rabbit/cases.json)与 [Kafka 接管](../../plans/m4/evidence/primary/brokers/kafka/cases.json)都执行 PHP 与 Go 双向接续。测试程序用文件屏障将代理确认与另一进程的 SQL 提交分开。第一次 SQL 落库后杀掉收件进程，另一语言接手判重后确认。此结果只覆盖指定 SQL 投影。没有证实跨系统恰好一次，也未验证多副本切换或外部支付等不可回滚副作用。

## 调度与进程

| 组件 | 观察 | 切换要求 |
| --- | --- | --- |
| [Crontab](scheduler/README.md) | 原生匹配 15/18，日期与星期的合取、秒列表顺序与去重适配后匹配 18/18。暂停超过租期的旧 PHP 进程恢复时删除了后继者的锁 | 确认旧执行者退出，再移交调度权。令牌校验只能约束遵守同一协议的执行者 |
| [Process、Memory](process/README.md) | PHP 预建共享状态和 Go 单进程协程都累计到 2000。4 个独立 Go 子进程退出后父进程计数为 0，显式汇总后才为 2000 | 跨进程读写须单独设计共享存储与并发控制 |
| [Task](jobs/README.md) | 调用端 25 ms 超时，约 150 ms 后仍发生写入。6.3.2 启动 Server 时受 getifaddrs 限制，真实 Task worker 改用官方 Swoole CLI 6.1.3 与 PHP 8.4.14 | 将等待超时视为结果未知，重试前查状态 |
| [DAG](jobs/README.md) | 菱形图两端都算出 5。PHP 夹具未检出自环，节点异常后出现 deadlock 诊断但退出码为 0 | 执行前检查环与自环，显式检查完成结果并限定执行时间 |

## 验收边界与后续

主模块已经将订单写入、队列中继和单次消费接入同一条应用链路。高可用消息代理、后台进程监督、自动对账补偿和通用作业注册仍需继续实现。七个独立验证模块保留为协议实验。出现重复生效、没有收件的已发事件、位点跳跃或调度权冲突时，暂停新领取，保存队列与 SQL 快照，按事件号核对，再恢复旧端。

M5 建议先在现有订单应用接入 RPC，使用同一请求 ID 验证 PHP 与 Go 双向调用、超时传播、错误码、重试与追踪。随后接入负载均衡、服务发现、配置与治理。

## 对照依据

[Hyperf v3.2.9 固定提交](https://github.com/hyperf/hyperf/tree/111f4122bbd2551726df980a01c040e88bdb4d09) · [异步队列官方文档](https://hyperf.wiki/3.1/#/zh-cn/async-queue) · [驱动调用路径](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/async-queue/src/Driver/Driver.php) · [RedisDriver](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/async-queue/src/Driver/RedisDriver.php) · [247 份源码与 10 份在线文档校验](../../plans/m4/fixtures/sources.csv)。在线文档沿用 3.1 路径，所取正文与固定版本仓库逐字节一致。除 Task 补测外，PHP 基线为 PHP 8.4.27 和 Swoole 6.3.2。
