# M17 · 让生成的任务接入 Redis Streams

[装配模板](../../../src/scaffold/modules/app/queue.go.tmpl) · [队列与处理器](../../../src/queue/worker.go) · [Redis 驱动](../../../src/queue/redisstream/redis.go) · [M16 字符串任务](../../m16/docs/tasks.md)

选择 `hf new --with queue` 或 `hf new --preset service` 后，应用会提供共享的 `*queue.Registry` 和 `*redisstream.Driver`。`hf make service` 与 `hf make job` 生成的处理器在启动时注册。驱动借用应用的 Redis 客户端，构造期间不连接 Redis。退出时容器先关闭驱动，再释放客户端。

## 从生成消息到读取结果

使用隔离的 Redis 6.2 或更高版本。先准备好 `hf` 和 Go 工具链，在一个新的工作目录创建项目。以下演示只使用 Redis。`hf make service` 在项目缺少 RPC 服务时会补上默认入口。

~~~bash
hf new --with queue demo example.org/demo
cd demo
hf make service greeting
hf doctor .
hf build .
export HF_JOB_DIR="$PWD/var/jobs"
export HF_CFG__REDIS__ADDR=127.0.0.1:6379
export HF_CFG__REDIS__PREFIX=demo_greeting
export HF_CFG__SERVICES__GREETING__PREFIX=verified
message=$(./dist/app job:greeting demo-1 你好)
./dist/app jobs:publish "$message"
./dist/app jobs:work
~~~

`job:greeting` 输出 JSON 消息。`jobs:publish` 接收一个不超过 64 KiB 的参数，用 `queue.Decode` 校验消息后执行 `XADD`。输出 `published` 说明 Redis 已接收，处理结果需另外核对。命令参数、流数据和输出文件都可能保存原文，示例使用普通测试文字。

在第二个终端进入同一项目目录，执行 `cat var/jobs/results/greeting/job-demo-1.txt`。成功后内容为 `job:verified:你好`。使用 Ctrl+C 或 SIGTERM 结束前台消费者。示例将结果写入 worker 的本地目录。部署到只读容器时需要给 `HF_JOB_DIR` 提供可写挂载。

## 两种任务分别运行

| 命令 | 流 | 内容 |
| --- | --- | --- |
| `jobs:work` | `<prefix>:registry\|stream`，组 `registry` | 应用注册的任务，消息包含 `id`、`name` 和 `payload`。注册表按名称选择处理器 |
| `worker` | `<prefix>:tasks\|stream`，组 `jobs` | M16 可靠队列的领取凭据，处理 HTTP 字符串任务、商品任务和定时投递 |

两个进程可以共用 Redis 实例与应用前缀。每个环境和应用应使用独立的 `redis.prefix`。同一个注册表消费组内的所有实例应当具备相同的任务处理器。单独启用 `queue` 或同时启用 `cache` 时，分别遵循[前缀长度与字符限制](../../m16/docs/tasks.md)。

## 失败与恢复

- `jobs:work` 使用至少一次投递。新消费组从流开头读取，处理成功后检查归属并确认。进程在写入结果后、确认前退出时，消息可能重投。相同的任务 ID 和输入在本地示例中写入同一路径。其他业务副作用必须独立实现幂等。相同 ID 配合不同输入会覆盖旧文件。
- 每次领取最多执行 3 次，重试间隔 100 毫秒。每次尝试有独立作用域和 3 秒协作式超时，处理器需要主动检查上下文。永久错误和未知任务不会在本次领取内重试。
- 此模板未配置死信存储。无法处理时，进程以非零状态退出，消息保留在待确认列表。先检查任务名称、注册版本、配置及文件权限。修复后用原前缀和消费组重启。驱动通过 `XAUTOCLAIM` 接管空闲超过 30 秒的待确认消息。重启会重新计算本次领取的尝试次数。
- 监测 `XPENDING`、消费延迟和流长度。`XACK` 不会移除流中的原始条目。业务方应根据恢复窗口设置保留和清理策略，避免裁掉仍需接管的记录。Redis 的持久化和故障转移需另外配置与验证。

## 联测

从框架仓库根目录运行 `bash scripts/m17-live.sh`。只使用一次性 MySQL `127.0.0.1:13306/m3test` 和 Redis `127.0.0.1:16379`。脚本创建全功能应用、生成服务并部署到独立目录，执行建表、商品写入与读取，核对命令、HTTP、RPC 和任务四种入口使用相同配置。

[联测脚本](../../../scripts/m17-flow.py) 先通过 `XREADGROUP` 领取一条消息并故意不确认，用 `XCLAIM IDLE 31000` 模拟消费者失联 31 秒。真实 worker 随后接管消息，测试同时检查输出文件与 `XPENDING` 从 1 降为 0。再投递同一消息并检查消费组的最后交付 ID 和结果文件。最后在独立前缀下提交一个未注册的任务，确认消费者返回错误、输出不包含测试敏感标记并保留一条待确认记录。未模拟 Redis 节点宕机。
