# M4-B · 可复用的异步任务与进程管理

M4 验证了 PHP 与 Go 的协议差异，M4-B 把其中 10 项能力的可用子集接入主模块。外部项目可以导入公共包，订单示例通过同一个 `shop` 二进制启动 HTTP、调度器、消费者和监督进程。当前用于迁移验证，生产集群、混合版本滚动升级和容量测试尚未验收。

[验收记录](../../plans/m4-b/README.md) · [108 项进度](../../plans/m4-b/Hyperf_Go_M4-B_108组件迁移进度.csv) · [应用接入](../../src/modules/checkout/jobs.go) · [M4 跨语言基线](../m4/Hyperf_Go_M4框架迁移评估.md)

## 先跑一个任务

在仓库根目录执行以下命令。新项目会内嵌只依赖标准库的基础运行时、队列接口、任务池、进程监督和 DAG。`notify` 在本进程注册并处理任务，输出 `handled notify:42`，只累加示例计数。

~~~bash
tmp=$(mktemp -d)
go build -o "$tmp/hf" ./src/cmd/hf
"$tmp/hf" new "$tmp/demo" example.org/demo
(cd "$tmp/demo" && go test -race ./... && go run . notify 42)
bash scripts/check-consumer.sh
~~~

独立消费测试新建一个 Go 模块，将 `github.com/huangdijia/hyperf-go` 指向本地仓库，以 `GOWORK=off` 检查五个驱动的接口和公共包组合，并拒绝依赖 `src/labs` 或 `src/archive`。它不依赖公开发行版。需接入外部驱动时，在生成项目的 `go.mod` 中将框架的本地替换路径从 `./framework` 改为完整仓库根目录，再执行 `go mod tidy`。不要把两个不同来源的同名运行时同时放进依赖图。

## 业务接入

以下例子把处理函数与消息代理解耦。应用在启动时为每种任务名注册一次，调用者负责停止消费、等待返回并关闭驱动。传入的 SQL 连接池仍归应用所有。正式应用应通过迁移工具预建 [hf_jobs](../../src/queue/outbox/schema.sql) 及自己的业务表。

~~~go
package jobs

import (
    "context"
    "database/sql"
    "time"

    "github.com/huangdijia/hyperf-go/src/queue"
    "github.com/huangdijia/hyperf-go/src/queue/outbox"
)

func RegisterAudit(db *sql.DB, audit outbox.Handler) (*queue.Worker, error) {
    store := outbox.Store{DB: db}
    var registry queue.Registry
    if err := registry.Handle("order.audit", store.Wrap(audit)); err != nil {
        return nil, err
    }
    return queue.NewWorker(&registry, queue.Policy{
        Attempts: 3, Timeout: 3*time.Second,
        Backoff: 50*time.Millisecond, DeadLetter: store.DeadLetter,
    })
}

func SubmitAudit(ctx context.Context, tx *sql.Tx, orderID string) error {
    m, err := queue.NewMessage("audit:"+orderID, "order.audit", orderID)
    if err != nil {
        return err
    }
    return outbox.Enqueue(ctx, tx, m)
}
~~~

先在业务事务中调用 `SubmitAudit`，任一步失败都要回滚。事务提交后，由 `Store.Relay` 领取到期任务并调用 `Driver.Publish`。消费者运行 `worker.Run(ctx, driver)`，`audit` 只在传入的 SQL 事务上写业务表。无需 SQL 日志时可以直接使用 `queue.Register[T]` 和 `driver.Publish`，此时持久去重、补发与失败记录由应用负责。外部驱动按相同接口构造，见 [RabbitMQ 与 Kafka](brokers.md)、[JetStream 与 NSQ](nats-nsq.md)。

## 一个订单的生命周期

~~~mermaid
flowchart TD
  A["订单事务"] -->|提交| B["pending"]
  A -->|回滚| C["无任务"]
  B --> D["中继领取并投递"]
  D --> E["消费者锁定任务行"]
  D -->|回执逾期| F{"发送预算已用完"}
  F -->|否| B
  F -->|是| G["exhausted"]
  E -->|效果和回执同事务提交| H["done"]
  E -->|重试失败并记录| I["dead"]
  H --> J["确认消息"]
  I --> J
  I -->|人工重放| K["代次加一"]
  G -->|人工重放| K
  K --> B
~~~

- **投递**。`EnqueueAfter` 使用数据库时间设置首次可领取时刻，从插入时开始计算，事务提交前不可见。应用连接应使用统一时区。示例每 5 秒扫描一次，每批最多 100 条。领取用条件更新，SQL 事务不跨越消息代理调用。每次领取占用一次预算，包括网络超时和发布进程崩溃。60 秒没有回执允许再发，最多领取 5 次。再次到期后进入 `exhausted`，迟到的同代投递仍可完成。
- **处理**。JSON 必含 `id`、`name`、`payload`，首发省略 `generation`。同一任务的 ID、名称和负载必须保持稳定。单条投递最多处理 3 次，每次 3 秒协作式超时，间隔 50 毫秒。未知任务和永久错误直接进入失败处理。handler panic 转为错误。死信存储报错或 panic 时不确认。畸形信封或与 SQL 记录不符的消息会使消费报错，需隔离并检查来源。
- **重放**。只有 `dead` 和 `exhausted` 允许重放。重放递增代次并清零预算，旧代次的成功或失败消息不能修改新一轮。`done` 不可重置。重复投递可能再次到达，`Store.Wrap` 用行锁、原始信封比对和同库回执避免重复写入。一个任务 ID 对应一个逻辑订阅者。外部支付、邮件、跨库写入均需另设幂等键。
- **Redis 恢复**。[Redis Streams 驱动](../../src/queue/redisstream/redis.go) 通过消费者组和 `XAUTOCLAIM` 接管闲置消息。默认空闲阈值 30 秒，定期检查并续期。续期阻塞或所有权变化会取消处理上下文。完成时独立限时 2 秒校验持有者并确认。处理函数必须响应取消，客户端应设置有限 I/O 超时。生产使用前还需制定流裁剪、空闲消费者清理和 SQL 日志保留策略。
- **监督与调度**。[进程监督](../../src/process/supervisor.go) 仅管理直接子进程，示例异常退出最多重启 3 次，停机先发送 SIGTERM，8 秒仍未退出再强制回收。[任务池](../../src/task/pool.go) 满员返回 `ErrBusy`，等待超时后可再次等待，不能据此判定任务已停止。[本地计数](../../src/memory/counter.go) 随进程退出清零，需要跨进程汇总时使用 Redis 计数。定时租约仅防同时持有，详见 [DAG 和调度](dag-schedule.md)。

## 启动订单示例

先按[隔离环境说明](../m4/infra/README.md)准备空的 MySQL 13306 与 Redis 16379。下面命令只用于本机独立测试库。`make live` 会自动建表并运行 [故障注入流程](../../scripts/m4b-flow.py)。重复执行时换用一套空实例。若要手动运行，在另一套空实例上先初始化，再分进程启动。

~~~bash
(cd src && go run ./cmd/bridge init)
go build -o /tmp/shop ./src/cmd/shop
HF_AUDIT_JOBS=1 /tmp/shop serve 127.0.0.1:19503
~~~

~~~bash
/tmp/shop supervise
~~~

~~~bash
/tmp/shop schedule
~~~

| 配置 | 含义 |
| --- | --- |
| `HF_AUDIT_JOBS=1` | 仅在 HTTP 进程创建订单时追加审计任务。默认关闭，原 `relay` 和 `consume` 命令继续处理原有订单投影 |
| `HF_JOB_DRIVER` | 默认 `redis`，也可选 `rabbit`、`kafka`、`nats`、`nsq`。调度器和消费者使用同一套配置 |
| `HF_JOB_ENDPOINT` | Redis 使用已注入的本地客户端。其他驱动分别需要 AMQP URL、逗号分隔的 Kafka 地址、NATS URL 或 nsqd TCP 地址 |
| `HF_JOB_RULE` | 默认 `*/5 * * * * *`，按 UTC 解析。进程退出后重新启动，按 SQL 到期时间继续处理 |

Redis 流为 `hf:orders:audit`。其他驱动使用 `hf.audit` 作为队列、主题或 subject。消费组、durable 和 channel 使用 `hf-audit`，JetStream 使用 `HF_AUDIT` 流。使用新命名空间，预建 Kafka 主题、NATS 流与显式确认的拉取消费者、NSQ 持久通道。应用仅在消费或投递命令内打开消息驱动，仍需本地 SQL 和 Redis 供订单与租约使用。旧 PHP 消息体和 M4 订单投影事件需要单独转换。

| 命令 | 用途 |
| --- | --- |
| `shop worker` | 前台运行消费者，由外部管理进程时可直接使用 |
| `shop supervise` | 启动并监督一个 `worker`，收到退出信号后等待子进程回收 |
| `shop schedule` | 持续投递到期任务。单轮发布报错后继续检查，失去租约等错误会终止命令 |
| `shop reconcile` | 立即做一次有租约的扫描，返回本轮收到发布确认的数量 |
| `shop job-status audit:42` | 查看状态、领取次数、失败次数、重放代次及业务写入次数 |
| `shop replay audit:42` | 让符合条件的任务重新等待投递，随后由调度器或手动扫描领取 |

出现故障时先停调度，再停消费并保存 SQL 与队列状态。按任务 ID 核对回执与实际业务效果，修复处理函数或连接后再重放。关闭 `HF_AUDIT_JOBS` 可停止新任务写入，已经提交的任务仍需排空。不要清空代理或删除日志来恢复。

## 验收口径

[两组运行记录](../../plans/m4-b/README.md) 区分了独立项目导入、真实驱动回归、订单端到端验证和 PHP 历史对照。订单全链路实测使用 MySQL 和 Redis Streams，TiDB 测到事务日志层。其余四个代理实测各自的确认与重投。未验证跨集群高可用、真实生产负载、所有 PHP 序列化格式或全量 Swoole API。
