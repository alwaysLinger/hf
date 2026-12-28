# M48 · 启动期与恢复对照的支持范围

[阶段说明](README.md) · [试验预案](protocol.md) · [结果表](results.md) · [108 组件矩阵](Hyperf_Go_M48_108组件迁移进度.csv) · [单服务手册](../../docs/core/support.md)

## 主线起点

独立应用固定使用已验收的 `github.com/hyperf/hf` 主线提交 `9145c0dbd9424ee285bd251b8c8c71e1839eff68`。下表按 GitHub Actions 的任务数分别核对上期两次提交。两次运行均为第 1 次尝试。

| M47 提交 | GitHub Actions | 成功 | 取消 | 跳过 |
| --- | --- | ---: | ---: | ---: |
| [69c8d83](https://github.com/hyperf/hf/commit/69c8d8330e2557240b07c57ff57355ef7cbd1bcf) | [正式记录](https://github.com/hyperf/hf/actions/runs/52260053097) | 27 | 1 | 22 |
| [9145c0d](https://github.com/hyperf/hf/commit/9145c0dbd9424ee285bd251b8c8c71e1839eff68) | [补充安装实测](https://github.com/hyperf/hf/actions/runs/52265052621) | 28 | 0 | 22 |

首轮的 [Go 1.28 RC1 专项](https://github.com/hyperf/hf/actions/runs/52260053097/job/161611433179)在检出仓库时超时取消。补录安装实测后，同一提交上的 [Go 1.26.12](https://github.com/hyperf/hf/actions/runs/52265052621/job/161627926765)、[Go 1.27.0](https://github.com/hyperf/hf/actions/runs/52265052621/job/161627926862) 和 [Go 1.28 RC1](https://github.com/hyperf/hf/actions/runs/52265052621/job/161627926889) 专项均通过。仅第二次提交用于验收。上期长测使用[改名前的固定基线](../m47/README.md#对照条件)，本期单独采集并计算分位数。

## 15 个 P0

范围限 Linux/amd64 单服务、同步 HTTP/1.1、MySQL、Redis 与合成业务数据。表中“负载”标明本期组合试验覆盖的路径，“静态”标明按手册核对的边界。隔离故障测试及安装验证单独计数。

| 组件 | 方式 | 核对内容 | 限制与后续动作 |
| --- | --- | --- | --- |
| `config` | 静态 | 默认值、仓库值与环境变量的覆盖顺序及无效配置错误 | 混合索引及隐式类型转换另验 |
| `context` | 负载 | 按请求 ID 检查作用域隔离，确认收件任务未继承请求业务键 | 派生任务取消与自建协程退出另验 |
| `di` | 负载 | 检查请求内实例复用、作用域开闭计数和退出时在途数 | 清理失败时的逆序释放另验 |
| `http-server` | 负载 | 逐请求核对回环 HTTP 状态、正文和 ID，分冷启动与预热比较任务端到端 p99 | 跨主机网络、TLS 和真实业务另验 |
| `http-message` | 静态 | 上传临时文件写满时的错误响应、业务调用和目录清理 | 实际写满与上传中断另查专项日志 |
| `dispatcher` | 静态 | 中间件短路及重复委派对业务调用次数的影响 | 单次响应无法保证业务只执行一次 |
| `server` | 静态 | 单监听器停止接入、等待在途请求与超时取消 | 忽略取消的处理器及客户端断连另验 |
| `exception-handler` | 静态 | 响应提交后的短写、写入异常和终止通知 | 客户端需自行核对正文完整性 |
| `framework` | 负载 | 检查独立应用启动、预热、进程退出及连接释放 | 主模块分发体积单独核对，可信发行另验 |
| `validation` | 静态 | 字段类型约束与 PHP 验证器的五项已知差异 | 跨语言输入须显式规范化，唯一性由数据库约束 |
| `database` | 负载 | 默认池下逐 ID 核账并拆分建连、同库收件和提交耗时 | 同步写按批次关联，未知提交结果先回主核账 |
| `db-connection` | 静态 | 副本落后时回主和切换后拒绝旧 GTID 会话 | 先隔离旧主，再重建路由并重新取位 |
| `cache` | 负载 | 核对缓存返回值、Redis 停机时的拒绝与恢复后的读取 | 并发旧填充与失效补偿另验 |
| `redis` | 负载 | 校准观测开销，将慢完成调用的连接采样与独立观测对照 | 采样空隙内的队列状态未知，另查主机调度 |
| `async-queue` | 负载 | 逐 ID 核对分区等待、收件、完成与确认，检查重复、遗漏及消费者清理 | 同库收件仅保护同库写入，外部操作仍需下游幂等 |

8 项进入组合负载，7 项静态核对，15 个 P0 均保留部分迁移判定。其余 93 项沿用 [M47](../m47/support.md) 的证据与剩余边界。108 项合计完整迁移 0、部分迁移 94、Go 原生替代 10、无需迁移 2、尚未实现 2。

## 证据与限制

- 由[采集脚本](../../scripts/m48-run.py)和[复算脚本](../../scripts/m48-report.py)产生并核对 [Go 1.26.12](evidence/go1.26.12/summary.json) 与 [Go 1.27.0](evidence/go1.27.0/summary.json) 的摘要。按冷启动与预热、停机与常在线分组比较。预热轮先对应用和依赖施加 180 秒负载，预热请求单独对账。两组均按完整的 270 秒前窗及末窗判定，另查第 90 至 149 秒的慢任务分布。
- 校准依次比较关闭连接采样、仅开进程内采样和叠加独立采样三种配置。校准及竞态短测均不参与正式负载的分位数计算。探针干扰超限时暂停该版归因。[独立观测](../../scripts/m48_watch.py)通过[回环对照](../../scripts/m48-watch-test.py)检查未读回复，只覆盖新负载，无法补回上期最长 171.665 ms 空隙中的数据。时间重叠仅说明关联。
- [独立模块](../go.mod) `github.com/hyperf/hf/plans` 在仓库中保留原始记录和复算输入。[体积检查](../../scripts/m48-module.py)核对主模块压缩包中已排除 `plans/`，并保留命令行入口与模板。该检查针对交付代码，独立负载固定使用上期基线。以[起点快照](https://github.com/hyperf/hf/blob/9145c0dbd9424ee285bd251b8c8c71e1839eff68/plans/api.txt)中的 1,392 项公开声明和字段核对[当前快照](../api.txt)。交付时保留全部 1,392 项，[应用命令改动](https://github.com/hyperf/hf/commit/6c650f29adf3ec4a4acdee5dd5d38091ef899087)增加 `(*Database).MigrationCommand`，共 1,393 项。应用按需[注册迁移命令](../../docs/data/migrations.md#注册迁移命令)，不改变长测程序。
- [用例清单](../m43/support.md#按组件核对)列出 25 个离线用例和 6 个隔离用例。隔离用例为 `validation:TestM19HyperfValidation`、`database:TestLiveReplica`、`orm:TestM22SaveMySQL`、`cache:TestLiveCacheLeaseAndFill`、`queue/redisstream:TestLiveExclusiveAck`、`queue/reliable:TestLiveJobCrash`。本期执行结果见[阶段说明](README.md)，历史记录和条件跳过均不计作本期实测。
- PHP 参照固定为 [Hyperf 3.2.9](https://github.com/hyperf/hyperf/tree/111f4122bbd2551726df980a01c040e88bdb4d09)。[归档校验](../../scripts/m19-php.sh)使用 SHA-256 `5843010f4ca834ec5c1199319a3a8ad068be8ae77a18d930cf4d8fa625585a33`。对照范围为 108 个包的入口声明和 42 个验证器用例。[第 38 至 42 例](../m43/support.md#php-验证器的五项已知差异)涉及数字字符串、布尔值、条件比较、缺键及空白。第 40 例 Go 接受、PHP 拒绝，其余四例方向相反。
- 从仓库根目录执行 `python3 -B scripts/m48-records.py --scope-only` 核对历史列、分类、支持范围、用例定义和上期运行引用。去掉 `--scope-only` 后另查证据路径、正式摘要中的工具链、基线与预案摘要。两种方式均离线运行，不启动服务。
