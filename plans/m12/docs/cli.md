# M12 · 生成任务、消费者和命令

从仓库根目录构建 `hf`。已有应用直接在应用根目录执行三个 `make` 命令，或将应用路径作为最后一个参数。生成器会调用装配编译器，完成后可以直接执行 `hf check`。

~~~bash
work=$(mktemp -d)
GOWORK=off go build -o "$work/hf" ./src/cmd/hf
cd "$work"
export GOWORK=off
./hf new app example.org/dispatch
./hf make job welcome app
./hf make consumer inbox app
./hf make command greet app
./hf check app
(cd app && go build -o ../shop .)

./shop greet 深圳
message=$(./shop job:welcome user7 '深圳 go')
./shop consume:inbox "$message"
cat var/jobs/results/welcome/job-user7.txt
~~~

预期依次看到 `greet: 深圳`、`handled` 和 `深圳 GO`。`job:welcome` 把消息写到标准输出，上面的命令替换将其保存在变量中。`consume:inbox` 每次只处理一个 JSON 参数。整个示例在本机运行，不连接网络队列。参数可被进程列表或命令历史记录，演练只使用合成数据。

## 生成内容

| 命令 | 应用内文件 | 行为 |
| --- | --- | --- |
| `hf make job welcome` | [modules/job_welcome/entry.go](../../../src/cmd/hf/job.go.tmpl) | 自定义负载、生成 `queue.Message`，Boot 时调用 `queue.Register` 注册处理函数 |
| `hf make consumer inbox` | [modules/consumer_inbox/entry.go](../../../src/cmd/hf/consumer.go.tmpl) | 通过 DI 获取任务注册表，以 `queue.Worker` 消费一条命令行消息或运行外部驱动 |
| `hf make command greet` | [modules/command_greet/entry.go](../../../src/cmd/hf/command.go.tmpl) | 注册 `greet TEXT` 命令，支持上下文取消 |

命名沿用 `hf make module` 的规则，使用小写字母开头，后续可含小写字母、数字和下划线，最多 63 个字符。三个种类可使用同名模块。多个消费者共用当前应用的注册表，消费者名称用于选择入口，不会自动过滤任务。

首次生成任务或消费者时，如果装配编译器报告缺少 `*queue.Registry`，工具才会创建 [modules/hfjobs/entry.go](../../../src/cmd/hf/registry.go.tmpl) 并重新装配。应用已经提供该依赖时直接复用。目录已占用、命令重复或装配失败时，生成器拒绝覆盖已有文件，回退本次新建且内容未变化的文件。已有应用需包含 `queue` 和 `filesystem` 包，定制运行时需先核对依赖。原有 `notify` 命令保留自己的 Worker。

## 失败和恢复

- 默认根目录是 `var/jobs`，可用 `HF_JOB_DIR` 指向应用专用的可信目录。任务 ID 以小写字母或数字开头，后续可含小写字母、数字、下划线、短横线，最长 96 个字符。文本非空且不超过 4096 字节。
- 样例任务把大写转换结果放在 `results/<任务名>/job-<ID>.txt`。同一 ID 和负载重复执行得到相同结果。同一 ID 的不同内容会覆盖结果，正式业务需自行处理幂等键和冲突。
- 消费命令限制单条消息为 64 KiB，先检查消息信封。信封无效时直接报错。未知任务的处理次数为 0，永久错误不重试，普通错误最多尝试 3 次，间隔 20 毫秒，每次设置 3 秒协作式超时。
- 终止失败会将原消息和尝试次数保存到 `dead/<消费者名>/<随机文件名>.json`。写入成功后输出 `dead` 和相对路径，命令正常退出。写入失败则返回错误，不能据此确认消费。演示文件可能包含原始负载，应限制访问并自行设置清理策略。此文件路径不提供跨机复制或断电持久性保证。

## 接入现有驱动

应用可以通过 `job_welcome.Message(id, text)` 生成消息，再调用已配置的 `queue.Publisher.Publish(ctx, message)`。从同一应用容器注入 `*consumer_inbox.Consumer`，调用 `Run(ctx, driver)` 即可复用同一注册表和重试策略。驱动所有者负责取消上下文、等待消费退出、关闭驱动。跑持续消费应使用独立进程或应用生命周期管理的后台任务，避免在同步 Boot 监听器内阻塞启动。接入另一套持久化重试策略时要避免两层重试叠加，按业务需求替换本地死信存储。

使用 [离线复测脚本](../../../scripts/m12-demo.sh) 验证两个任务、两个消费者、两条普通命令、跨消费者重复交付和三种终止失败。应用自带注册表与生成失败回退另见 [TestJobScaffold](../../../src/cmd/hf/jobs_test.go)。

~~~bash
bash scripts/m12-demo.sh
GOWORK=off go test -race -count=1 -run '^Test(JobScaffold|InvalidScaffold)$' ./src/cmd/hf
~~~
