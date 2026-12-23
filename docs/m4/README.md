# M4 异步任务与进程

本阶段延续 M3 的订单链路。主模块位于仓库根目录。隔离的 `m4_outbox` 保存完整快照，与写订单、M3 缓存失效标记使用同一事务。消费端核对事件来源，在同一 SQL 事务内写入 `m4_inbox` 与投影，再确认消息。事件号唯一，重复投递可以有多个投递令牌。

## 已存结果

- [Go 1.26.12](../../plans/m4/evidence/primary) 与 [Go 1.27.0](../../plans/m4/evidence/go127) 各自包含 MySQL、TiDB、M3 回归以及 RabbitMQ 和 Kafka 的 SQL 接管实验。在仓库根目录运行 `python3 src/labs/verify/recorded.py` 即可复核。各子目录还保留独立协议实验。
- [订单主流程](../../src/labs/verify/orders.py) 经过真实 PHP 与 Go HTTP 服务。两次真实等待覆盖延迟与租约过期，其余指定场景改动测试键的分值以推进到期。PHP 使用真实驱动的单次 pop 和处理回调，未启动无限消费循环。`repair` 仅供确认缺失的特定事件人工补发，明确丢弃的事件不得盲目重放。
- [接管实验](../../src/labs/verify/brokers.py) 从已提交的 SQL 出站行构造消息，收件进程等待测试屏障，由相同语言的独立进程执行真实入库事务。第一次入库后杀掉收件进程，另一端收到重投，去重并确认。该编排验证数据库和消息确认顺序，常驻生产消费者仍需单独实现。

## 真实复测

从仓库根目录进入 `src` 后执行。使用独立 Debian 13 x86-64 普通用户环境。依赖 Bash、Python 3.10+、Go、C 编译器、curl、tar、xz、dpkg-deb、Java 和可联网下载固定版本的依赖源。样例会创建固定表、键和消息主题，并终止测试子进程。只使用新目录、空数据库和本机回环端口。参见 [数据库环境](infra/README.md)。

~~~bash
cd src
set -euo pipefail
root=$(mktemp -d)
export HYPERF_PHP_HOME="$root/php"
export M4_RABBIT_HOME="$root/rabbit" M4_KAFKA_HOME="$root/kafka"
bash php/setup.sh
bash labs/infra/setup.sh "$root/db" --tidb
bash labs/rabbit/setup.sh
bash labs/kafka/setup.sh
trap 'bash labs/infra/stop.sh "$root/db"' EXIT
bash labs/infra/start.sh "$root/db"
bash labs/infra/tidb-start.sh "$root/db"
export PATH="$root/db/base/usr/bin:$PATH"
export LD_LIBRARY_PATH="$root/db/base/usr/lib/x86_64-linux-gnu"
bash labs/run.sh "$root/orders" --tidb
bash labs/verify/broker-sql.sh "$root/handoff"
bash labs/scheduler/run.sh "$root/timers"
echo "$root"
~~~

仅复测 Redis 和 MySQL 时，跳过两个消息代理的安装和接管命令，去掉两个 `--tidb` 并跳过 TiDB 启动。每次切换 Go 版本使用新的实例。另有 [AMQP](rabbit/README.md)、[Kafka](kafka/README.md)、[NATS](nats/README.md)、[NSQ](nsq/README.md)、[进程与共享内存](process/README.md)、[调度](scheduler/README.md)、[Task 与 DAG](jobs/README.md) 的独立复测说明。

## 切换和回退

先隔离 PHP 原生作业，新事件单独使用带版本的 JSON。切换 Kafka 前先停止原组消费者，确认组为空，记录各分区已提交位置，核对分区映射后接管。切换定时任务前确认旧进程已退出，并在业务写入处校验任务版本。若出站事件无投影、重复生效、位点异常或锁被旧进程释放，停止新领取，保留在途状态，按事件号核对，再恢复旧端。原生 PHP 队列与新 JSON 队列保持分离。
