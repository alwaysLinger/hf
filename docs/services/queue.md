# 异步队列

[开发手册](../README.md) · [定时任务](scheduler.md) · [部署与停机](deployment.md)

把发邮件、生成报表等耗时操作放进独立消费进程。发布端只等队列接受消息，消费者按任务名调用处理函数。业务需要跨进程重启保留重试次数、查看失败原因和人工重放时，选用 `jobs:dispatch` 和 `jobs:run`。

## 创建并处理第一个任务

准备一套独立的 Redis 6.2 或更高版本实例。以下命令假定本机开发实例在 `127.0.0.1:6379`，无需密码。生产者和消费者使用相同的应用版本和 Redis 前缀。不同应用或环境请设置不同前缀。

在第一个终端创建项目并启动消费者。

~~~bash
hf new --with queue demo example.org/demo
cd demo
hf make service greeting
hf build .
export HF_CFG__REDIS__ADDR=127.0.0.1:6379
export HF_CFG__REDIS__PREFIX=greeting_dev
./dist/app jobs:run
~~~

在第二个终端进入相同的 `demo` 目录，配置相同的环境变量并投递任务。

~~~bash
export HF_CFG__REDIS__ADDR=127.0.0.1:6379
export HF_CFG__REDIS__PREFIX=greeting_dev
./dist/app job:greeting order-1 你好 | ./dist/app jobs:dispatch
./dist/app jobs:status order-1
~~~

`job:greeting` 把任务编码成一条 JSON 消息，`jobs:dispatch` 从标准输入读取它。收到 `{"status":"accepted"}` 后可以查询任务状态。等 `state` 变为 `done`，在**消费进程的工作目录**读取结果。

~~~bash
cat var/jobs/results/greeting/job-order-1.txt
~~~

默认内容为 `job:greeting:你好`。示例使用本地文件演示结果，可通过 `HF_JOB_DIR` 改变存储根目录。多副本部署时，请改用可共享的业务存储。真实敏感数据请由应用构造，或从受保护的文件重定向到 `jobs:dispatch`，避免明文出现在命令行参数中。

## 编写处理函数

只需要任务时可以执行 `hf make job welcome`。已有 `greeting` 服务时，打开 `modules/service_greeting/entry.go`，查看 `//hyperf:job greeting` 标记的 `Job` 函数。装配器会按声明的类型解码负载，并注入服务依赖。下面是一个独立的示例，可保存为 `modules/service_greeting/report.go`。

~~~go
package service_greeting

import (
	"context"
	"errors"
	"log/slog"

	"github.com/hyperf/hyperf-go/src/queue"
)

type Report struct {
	Month string `json:"month"`
}

//hyperf:job report
func ProcessReport(ctx context.Context, id string, in Report) error {
	if in.Month == "" {
		return queue.Permanent(errors.New("missing month"))
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	slog.InfoContext(ctx, "report requested", "id", id, "month", in.Month)
	return nil
}
~~~

保存后执行 `hf generate .`，停止旧的 `jobs:run`，改用 `go run . jobs:run` 加载新声明。另一个终端在同一目录用相同的 Redis 配置运行下列命令。

~~~bash
printf '%s\n' '{"id":"report-01","name":"report","payload":{"month":"2025-01"}}' |
  go run . jobs:dispatch
go run . jobs:status report-01
~~~

返回 `nil` 表示本次执行成功。只有业务结果已经提交后才应该返回成功。依赖暂时不可用时返回普通错误，参数永久无效时返回 `queue.Permanent(err)`。把 `ctx` 传给数据库或外部客户端，让超时和停机可以中止等待。

## 选择对应的消费者

| 投递方式 | 启动进程 | 数据和失败处理 |
| --- | --- | --- |
| `jobs:dispatch` 读取标准输入 | `jobs:run` | 注册任务，Redis 持久化重试状态和死信，支持查询与人工重放 |
| `jobs:publish MESSAGE` | `jobs:work` | 注册任务的普通 Redis Stream。终止失败保留为待确认消息，修复后再接管 |
| `POST /jobs/{id}` 或 `schedule` | `worker` | 示例字符串任务，结果通过 `GET /jobs/{id}` 读取 |

三个入口使用独立的 Stream。`jobs:status`、`jobs:stats` 和 `jobs:dead` 只查询第一行的任务。若已经启动消费者，状态却一直不变，先核对进程命令、Redis 实例、前缀及任务声明。每个进程单独启动，运行 HTTP 服务不会自动启动消费者。

## 重试和死信重放

`jobs:run` 默认每 100 毫秒检查最多 32 条到期记录。每代任务最多尝试 3 次，前两次普通错误分别退避 1 秒、2 秒。单次处理有 3 秒协作超时，执行租约为 5 秒。永久错误和未知任务直接进入死信。重启消费者会保留已消耗的尝试次数。需要调整时，在生成项目的 `modules/app/queue.go` 中修改 `DurableJobs` 和 `RunJobs`。

~~~bash
./dist/app jobs:stats
./dist/app jobs:dead
./dist/app jobs:status order-1
~~~

- `outstanding` 包括等待、传输中和执行中的任务。`due` 属于其中已到期或租约已过期的部分。`dead` 是待人工处置的死信总数。
- `jobs:dead` 返回最早的 100 个死信 ID。`jobs:status` 返回状态、尝试次数、失败原因和代次 `generation`。先查日志、修复依赖或处理器，再核对是否已经产生外部副作用。
- 确认任务处于死信且当前代次为 0 时，执行 `./dist/app jobs:replay order-1 0`。命令会核对状态和代次，成功后代次递增、尝试次数归零。若发生冲突或未收到回复，重新查询后再决定如何处理。

## 幂等与停机

`jobs:dispatch` 接受单条不超过 64 KiB 的消息，可附一个换行。首次提交省略 `generation`。同一前缀中的 ID 跨任务名共享。使用相同 ID 和相同编码内容重复提交可复用已有记录，更改内容可能触发冲突。默认成功记录保留 24 小时，死信保留到重放。请为 Redis 配置合适的持久化和容量策略，避免驱逐未完成任务。

队列按至少一次投递设计。进程可能在外部写入成功后、登记完成前退出。消费者应使用稳定的业务唯一键、事务内幂等记录或下游幂等接口。发送终止信号后等待消费者退出，留足在途任务清理时间。若进程被强制终止，其他消费者可以在租约过期后重新调度。

例如订单扣款，使用订单号和操作类型作为唯一键，把幂等记录与账本变更放在同一笔数据库事务中。若数据库已提交、HTTP 回复中断，重试仍使用同一个键。命中已有记录时核对金额和业务内容，一致时返回成功，冲突时停止并核查。幂等记录应覆盖全部重试和人工重放周期。Redis 中的任务保留时间不能替代业务唯一约束。

## Redis Streams 接管与切主

`redisstream.Config.Idle` 默认 30 秒，最短 100 毫秒。驱动在续租和确认时同时核对消费组中的所有者和 Redis 记录的空闲时间。到达期限后，即使还没有其他消费者接管，原消费者也会收到 `redisstream.ErrLost`。停止当前处理，等待后续消费者重领。处理器应响应上下文取消。

使用 Sentinel 时，将 `redis.NewFailoverClient` 创建的客户端传给驱动。连接错误可能中止本次 `Consume`，调用方应在旧调用退出后带退避地重启消费。已复制到新主库的待确认消息可在空闲期后重新领取。如果可靠队列已经记录完成，重领凭据只需确认。异步复制可能丢失未同步的消息或状态，切主后应按业务键核对外部结果。

自行接入消息系统时，使用 `queue.NewMessage` 构造消息，调用 `queue.Publisher.Publish` 投递。`queue.Driver` 提供消费和关闭接口。用 `reliable.Queue` 统一管理延迟与重试时，即使消息经 RabbitMQ 或 Kafka 传递，任务状态仍需 Redis 保存。为领取凭据单独配置消息目的地，避免与普通业务消息混用。
