# M4-B · 验收记录

[组件进度矩阵](Hyperf_Go_M4-B_108组件迁移进度.csv) 沿用 [M4 的 108 项基线](../m4/Hyperf_Go_M4_108组件迁移进度.csv)。其中 10 项记录本轮验证范围，其余 98 项保留原阶段归属，详细历史结论见基线。入口、运行命令和回退步骤见 [接入指南](../../docs/m4-b/README.md)。

| 验证 | Go 1.26.12 | Go 1.27.0 | 断言 |
| --- | --- | --- | --- |
| 主模块、消费项目、数据库与订单 | [记录](runtime-go126.txt) | [记录](runtime-go127.txt) | SQL 领取和处理各 12 路竞争，只发布 1 条、提交 1 次。失败 3 次回滚，重放后写入 1 次。4 个进程共享计数为 2000 |
| RabbitMQ 4.0.5 与 Kafka 3.9.1 | [记录](brokers-go126.txt) | [记录](brokers-go127.txt) | 无路由返回 312，处理失败后重投。Kafka 失败时位点 1，重投成功后位点 2，坏消息未跳过 |
| NATS 2.11.8 与 NSQ 1.3.0 | [记录](nats-nsq-go126.txt) | [记录](nats-nsq-go127.txt) | JetStream 共投递 3 次，确认到 2。NSQ 重排 1 次，深度与在途数归零 |
| 任务图、调度与租约 | [记录](dag-schedule-go126.txt) | [记录](dag-schedule-go127.txt) | 与 Hyperf 对照 18/18，原生语义 15/18。阻塞续租会取消执行，旧实例不能清除新实例的租约 |

## 样本和限制

- 本地运行使用 Linux amd64 和独立临时实例。记录保留测试输出，去掉临时路径、动态连接日志和下载过程。两版均运行 `bash scripts/check.sh` 和 `go test -race`。独立模块用本地 `replace` 导入框架，未测试公开发行包。
- `runtime` 先记录单元测试、独立模块，再记录 TiDB 8.5.4 单机的事务日志测试，随后为 MySQL 8.4.13 与 Redis 8.0.2 的 `make live`。缺回执和延迟投递用 SQL 调整到期时间触发，发布计数器为测试替身。`shop` 使用真实 HTTP、SQL、Redis Streams、定时器与子进程。其余四个代理单独验证驱动。
- NATS 空闲退出时曾出现订阅先失效的竞态。修正后两版各连续重跑三轮，表中保留最后一轮。调度测试使用虚拟时间推进触发点，Redis 租期用真实时间。PHP Parser 与 [M4 记录](../m4/scheduler/evidence/php.json) 交叉核对，未重跑全部 M4 跨语言实验。
- 这里只验收限定功能。多节点切换、跨服务副作用、性能上限和全量 PHP 兼容尚无结论。

## 复核

在仓库根目录运行。数据库和 Redis 需要[新建隔离环境](../../docs/m4/infra/README.md)，TiDB 是可选的单独测试。每次重复数据库套件前创建空库，勿对已有数据执行。

~~~bash
bash scripts/check.sh
M3_DB_PORT=14000 M4B_LIVE=1 GOWORK=off go test -race -count=1 -v ./src/queue/outbox
make live
bash scripts/m4b-nats-nsq.sh
bash scripts/m4b-rabbit-kafka.sh
python3 scripts/m4b-records.py --check
~~~

普通推送执行两版 Go、历史记录、MySQL 与 Redis 回归。手动触发或推送提交说明含 `[broker-live]` 时，另运行两个独立的消息代理任务。托管运行结果以 [GitHub Actions](https://github.com/huangdijia/hyperf-go/actions/workflows/ci.yml) 为准。
