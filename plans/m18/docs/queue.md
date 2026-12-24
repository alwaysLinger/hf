# M18 · 注册任务的重试、死信与恢复

从 `hf new --with queue` 或 `hf new --preset service` 创建的应用，可以用可靠队列执行 `hf make service` 和 `hf make job` 注册的任务。现有应用需更新框架并合并[队列模板](../../../src/scaffold/modules/app/queue.go.tmpl)中的新命令和 `DurableJobs` 提供者，再运行 `hf generate .`。旧流中的消息仍由原有进程消费。

| 生产端 | 消费进程 | Redis Stream | 处理失败时 |
| --- | --- | --- | --- |
| `POST /jobs/{id}` 或调度 | `worker` | `<prefix>:tasks\|stream` | [M16 字符串任务](../../m16/docs/tasks.md)的可靠队列 |
| `jobs:publish MESSAGE` | `jobs:work` | `<prefix>:registry\|stream` | [M17 普通注册任务](../../m17/docs/streams.md)保持待确认，需修复后重新接管 |
| `jobs:dispatch` 读取标准输入 | `jobs:run` | `<prefix>:durable\|stream` | 独立保存任务状态和重试预算，放入死信后可人工重放 |

## 跑一个任务

使用单独的 Redis 6.2 或更高版本实例。生产端和消费端须使用相同的前缀、配置和任务声明。以下示例在两个终端分别运行，生产环境应为各进程注入配置。

~~~bash
hf new --with queue demo example.org/demo
cd demo
hf make service greeting
hf build .
export HF_CFG__REDIS__ADDR=127.0.0.1:6379
export HF_CFG__REDIS__PREFIX=demo18
./dist/app jobs:run
~~~

第二个终端进入同一个 `demo` 目录，执行以下命令。任务被接受后，等待状态变为 `done` 再读取文件。

~~~bash
export HF_CFG__REDIS__ADDR=127.0.0.1:6379
export HF_CFG__REDIS__PREFIX=demo18
./dist/app job:greeting order-1 你好 | ./dist/app jobs:dispatch
./dist/app jobs:status order-1
./dist/app jobs:stats
cat var/jobs/results/greeting/job-order-1.txt
~~~

`jobs:dispatch` 接收单个 JSON 消息，最多 64 KiB，允许末尾附加一个换行。可直接从受保护的文件输入。上例 `job:greeting` 的演示参数对操作系统可见，请勿将机密写进参数或命令历史。

- 初次提交 `generation` 为 0 或省略。ID 为 1 至 128 位 ASCII 字符，首位为字母或数字，其余可包含字母、数字、点、冒号、下划线和短横线。处理器可以施加更严格的限制，如示例 `greeting` 要求小写字母或数字开头。
- `{"status":"accepted"}` 表示 Redis 接受请求。相同前缀内 ID 跨任务名共享。相同 ID 和相同 `queue.Encode` 结果重复提交不会再次排队，正文、字段顺序或任务名变化可能触发冲突。重新提交也不会重置失败次数或自动重放死信。
- 成功任务保留 24 小时，过期后再次使用 ID 会被视为新任务。死信在重放前保留。ID 应由应用分配，不要在 ID 中放个人信息。`jobs:dead` 会显示 ID，Redis 任务记录包含原始正文，结果文件也可能含原文。
- 生成器提供的示例把结果写入消费进程的 `HF_JOB_DIR`，默认 `var/jobs`。多副本业务应在共享的持久化存储中提交结果和幂等记录，避免依赖容器本地文件。

## 观察与处置

`jobs:status ID` 返回 `state`、`attempts`、`generation`、`reason`，省略正文、任务名和回调错误文本。`jobs:stats` 使用一次 Redis 脚本读取索引。

| 字段 | 含义 |
| --- | --- |
| `outstanding` | 尚未终结的任务，包括等待调度、等待传输确认和执行中的任务 |
| `due` | 已到调度时间或租约已过期的任务，属于 `outstanding` 的子集。长期有积压时检查消费者与依赖 |
| `dead` | 等待人工处理的死信数。用 `jobs:dead` 查看最早的 100 个 ID |

每个执行代次最多尝试 3 次，第一次失败后等待 1 秒，第二次失败后等待 2 秒。重启消费进程保留已消耗的次数。未知任务、永久错误首次执行即转入死信。每次回调的协作超时为 3 秒，执行租约为 5 秒。`jobs:run` 每 100 毫秒扫描至多 32 个到期条目。这些是[生成模板](../../../src/scaffold/modules/app/queue.go.tmpl)中的默认值，可按负载修改。一条消息只由可靠队列管理重试，内部 `queue.Worker` 每次只执行一次。

重放前先确认失败原因，修复处理器或依赖，并检查业务副作用。读取死信状态中的 `generation`，示例假设值为 0。

~~~bash
./dist/app jobs:dead
./dist/app jobs:status order-1
./dist/app jobs:replay order-1 0
./dist/app jobs:status order-1
~~~

`ReplayAt` 原子检查死信状态和代次。仅匹配时递增代次、重置尝试次数并立即安排执行。同一代次只有一个请求能成功，即使新代次又失败，使用旧代次也会被拒绝。若命令返回冲突或网络结果不明，先重新查询状态，避免盲目递增代次。

## 崩溃和存储边界

- 进程被强杀后，另一进程会在执行租约过期后重新调度。一次已开始的执行占用一次预算，最后一次崩溃可能产生 `lease_expired` 死信。旧凭据不能提交新一轮执行的结果。
- 任务具备至少一次投递语义。外部写入之后、状态提交之前的崩溃仍可能重做副作用。需要通过业务唯一键、同一事务中的幂等记录或下游幂等接口处理。应用必须遵守上下文取消和超时。
- `redisstream.NewExclusive` 用于只服务一个消费组的凭据流。脚本检查当前凭据所有权，确认后移除该流条目。若发现多个消费组，保留流条目。请预留 `XINFO GROUPS`、`XDEL`、脚本与常规 Streams 命令权限。历史流、停用消费者元数据和长期滞留死信需要独立监控。
- Redis 必须能保留索引和任务状态。使用受控的持久化、备份及容量策略，避免逐出未完成任务。当前模板使用单节点 Redis 客户端，本轮未验证跨节点故障转移、主机掉电后的磁盘耐久性或 Redis Cluster。

## 复测

从仓库根目录运行 `bash scripts/m18-queue.sh`。默认只连接 `127.0.0.1:16379`，可用 `M18_REDIS_PORT` 选择另一个本机端口。测试创建随机前缀并留下少量记录，仅允许使用可丢弃实例。无需 MySQL。

[进程实测](../../../scripts/m18-queue.py) 生成独立应用，验证重复提交、冲突、处理过程中 SIGKILL、重启后恢复、真实文件写入故障、重试计数、手工重放与未知任务。[代次竞态测试](../../../src/queue/reliable/stats_test.go) 与[凭据所有权测试](../../../src/queue/redisstream/exclusive_test.go) 同时针对真实 Redis 检查并发重放与确认边界。
