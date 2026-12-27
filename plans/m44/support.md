# M44 · 逐消息观测的支持边界

[阶段说明](README.md) · [试验预案](protocol.md) · [108 组件矩阵](Hyperf_Go_M44_108组件迁移进度.csv) · [单服务支持表](../../docs/core/support.md)

## 分开核对主线基线与验收记录

| 对象 | 证据与限制 |
| --- | --- |
| M42 运行时 | [2b3e2cd](https://github.com/hyperf/hyperf-go/commit/2b3e2cd19e3fcaab91660e4b943ebb491d72ea48) 的 [Actions](https://github.com/hyperf/hyperf-go/actions/runs/51943122014) 通过。M43 沿用该框架源码和依赖 |
| M43 本地补验 | [fb22606](https://github.com/hyperf/hyperf-go/commit/fb22606a9d00a9f6f50f6f23e05e1d0c37bd5803) 是 M44 开发起点。上期在云工作区核对了 25 组本地记录，日志留在当时的工作区。各组检查范围见 [M43 清单](../m43/support.md) |
| M43 GitHub Actions | [第一次](https://github.com/hyperf/hyperf-go/actions/runs/51973000140/attempts/1)、[第二次](https://github.com/hyperf/hyperf-go/actions/runs/51973000140/attempts/2)与[第三次](https://github.com/hyperf/hyperf-go/actions/runs/51973000140/attempts/3)均未通过。每次 25 个任务因计费限制未启动，另 19 个未选。M44 按并行指令开展，M43 后续重跑单独判定 |
| M44 | 逐消息试验核对两版稳定 Go 的独立应用与账本。三版 Go 的 CI 状态按 M44 最终提交检查，短测只验证流程和正确性。未选、失败、缺项和条件跳过均不算通过 |

## 15 个 P0 的核对范围

限 Linux/amd64、单服务、同步 HTTP/1.1、MySQL 与 Redis。下表列出此次组合负载涉及的 8 项，以及只核对支持声明的 7 项。观察项是检查目标，实际结果见[阶段说明](README.md)。例如数据库路径直接使用同库收件事务，不据此认定 ORM 行为。15 项仍为部分迁移。其余 93 项沿用 M43，全表共部分迁移 94、Go 原生替代 10、无需迁移 2、尚未实现 2、完整迁移 0。

| 组件 | 方式 | 本期核对内容 | 边界与后续动作 |
| --- | --- | --- | --- |
| `config` | 静态 | 配置覆盖顺序与无效参数的拒绝时机 | 混合索引和隐式转换另验 |
| `context` | 负载 | 用请求 ID 核对上下文隔离，检查任务未继承 HTTP 业务键 | 另查派生任务取消和自建协程的退出 |
| `di` | 负载 | 同一请求两次取值为同一实例，核对作用域开闭和退出时的在途数 | 失败后的逆序释放另查专项用例 |
| `http-server` | 负载 | 核对回环请求状态、返回 ID 和单条任务的 HTTP 耗时 | 保留客户端与服务端计时边界，公网和 TLS 另测 |
| `http-message` | 静态 | 上传写满时拒绝执行业务并清理临时文件 | 另查上传中断和真实写满的隔离测试 |
| `dispatcher` | 静态 | 短路与重复委派下的响应次数和业务次数 | 业务层仍须防范重复执行 |
| `server` | 静态 | 单监听器排空及超时关闭的限制 | 另查忽略取消的处理器和客户端断连 |
| `exception-handler` | 静态 | 提交响应后短写和写入异常的通知行为 | 服务端无法凭写入结果确认客户端收齐正文 |
| `framework` | 负载 | 独立应用启动、退出和资源关闭 | 原包回退沿用历史记录，可信分发仍需独立验证 |
| `validation` | 静态 | 带类型的输入与 PHP 验证器五项已知差异 | 跨语言输入先显式规范化，唯一性由数据库约束 |
| `database` | 负载 | 按 ID 对照同库收件、提交与业务写入次数 | 提交结果未知时先回主核账，禁止自动重复写 |
| `db-connection` | 静态 | 副本落后回主和切主后旧 GTID 会话失效 | 故障转移先隔离旧主，再重建路由和会话 |
| `cache` | 负载 | 核对缓存值、Redis 停机时的拒绝和恢复后的读取 | 模型失效补偿与旧填充拒绝另查专项 |
| `redis` | 负载 | 逐消息核对流读取、确认和消费者清理，检查未确认及残留条目 | 命令往返包含等待和传输，不能单独证明持久化耗时 |
| `async-queue` | 负载 | 对照分区等待、发布、租约、处理和完成状态，逐笔核对任务 ID | 同库收件保证限于同库副作用，外部操作仍需下游幂等 |

## 历史用例与本期证据

- [逐组件用例表](../m43/support.md#按组件核对)沿用 M36 的 25 个离线用例和 6 个隔离用例。隔离用例分为 PHP 对照的 `validation:TestM19HyperfValidation`、主从切换的 `database:TestLiveReplica` 和数据服务的 `orm:TestM22SaveMySQL`、`cache:TestLiveCacheLeaseAndFill`、`queue/redisstream:TestLiveExclusiveAck`、`queue/reliable:TestLiveJobCrash`。本期在云工作区用隔离服务复测了这六例。具体命令与工具链见下表。
- [Hyperf 3.2.9](https://github.com/hyperf/hyperf/tree/111f4122bbd2551726df980a01c040e88bdb4d09) 的[归档校验](../../scripts/m19-php.sh)使用 SHA-256 `5843010f4ca834ec5c1199319a3a8ad068be8ae77a18d930cf4d8fa625585a33`。本期重新核对 108 个入口和 42 例验证器，其中 37 例一致。[第 38 至 42 例的实际差异](../m43/support.md#php-验证器的五项已知差异)涉及数字字符串、布尔值、条件比较、缺键和空白处理。
- [公开 API 快照](../m41/api.txt)保留 1,381 项声明与字段。运行 `python3 -B scripts/m44-records.py` 检查矩阵继承、用例定义、支持范围和证据路径。此命令不执行负载。逐条结果用[复算脚本](../../scripts/m44-report.py)核对，单轮异常与合并统计分别审查。


## 隔离回归

以下为本期云工作区实测。按[工作流](../../.github/workflows/ci.yml)准备临时服务，设置 `GOWORK=off GOTOOLCHAIN=local`。仅使用各脚本约定的本机测试端口与空白实例。只运行表中所列范围，GitHub 任务仍按交付提交的实际运行逐项验收。

| 工具链 | 复测路径 | 观察结果 |
| --- | --- | --- |
| Go 1.27.0 | 按工作流设置 `HYPERF_PHP_HOME` 并安装[隔离环境](../../src/archive/m2/verify/php-runtime/setup.sh)，执行 `python3 scripts/m35-audit.py --upstream "$HYPERF_PHP_HOME/hyperf"` 和 `bash scripts/m19-php.sh` | PHP 8.4.27、Swoole 6.3.2。入口声明及 42 个验证器案例符合已记录的预期，保留五处差异 |
| Go 1.27.0 | `bash scripts/m10-check.sh replica` | MySQL 8.4.13 主从切换后，旧会话业务回调零次，新位置提交与钩子各一次 |
| Go 1.26.12 | `bash scripts/m22-data.sh live` | MySQL 8.4.13 持久化与冲突回归连续三轮通过 |
| Go 1.26.12 | `M8_LIVE=1 M4B_LIVE=1 M12_REDIS=1 go test -race -mod=readonly -count=1 -v -run '^TestLive(CacheLeaseAndFill\|ExclusiveAck\|JobCrash)$' ./src/cache ./src/queue/redisstream ./src/queue/reliable` | Redis 8.0.6 缓存租约与填充、旧消费者确认、进程退出后的接管和耗尽均通过。两种退出路径各写入一次，待确认归零 |
| 两稳定版及 RC1 | `bash scripts/m36-http.sh tmpfs` 和 `bash scripts/m41-xack.sh` | 每版三次 64 KiB 上传目录真实写满，普通流和独占流各三次确认成功后丢回执。共九次写满、十八次确认丢回执 |
