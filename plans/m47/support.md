# M47 · 默认池交错复测的支持范围

[阶段说明](README.md) · [试验预案](protocol.md) · [复测结果](results.md) · [108 组件矩阵](Hyperf_Go_M47_108组件迁移进度.csv) · [单服务手册](../../docs/core/support.md)

## 主线起点

从已验收的 main 提交 `4e35ff074d1929ea9fba39fc8b03687b619650a2` 接续。[81f4183](https://github.com/hyperf/hf/commit/81f418370822216feb2984bc22a88c6a1b1cfc18) 只固定测量预案。下表核对各交付提交的 GitHub Actions，成功数不含跳过项。此前因计费限制未能执行的尝试保留在历史记录中。

| 交付提交 | GitHub Actions | 成功 | 跳过 |
| --- | --- | ---: | ---: |
| [M43](https://github.com/hyperf/hf/commit/fb22606a9d00a9f6f50f6f23e05e1d0c37bd5803) | [第 4 次](https://github.com/hyperf/hf/actions/runs/51973000140/attempts/4) | 25 | 19 |
| [M44](https://github.com/hyperf/hf/commit/339ebe819019cee9c9be518d11b87c1e6236a6e0) | [第 2 次](https://github.com/hyperf/hf/actions/runs/52045817591/attempts/2) | 19 | 22 |
| [M45](https://github.com/hyperf/hf/commit/64343d42ab6d39fda28ddfbb2ad718ade1e48906) | [第 2 次](https://github.com/hyperf/hf/actions/runs/52090761946/attempts/2) | 22 | 22 |
| [M46](https://github.com/hyperf/hf/commit/75702d19e6702297c1639ebc668c7d43e2d29cd5) | [第 2 次](https://github.com/hyperf/hf/actions/runs/52217067931/attempts/2) | 25 | 22 |
| [Sentry #3](https://github.com/hyperf/hf/commit/4e35ff074d1929ea9fba39fc8b03687b619650a2) | [第 1 次](https://github.com/hyperf/hf/actions/runs/52220699540/attempts/1) | 11 | 28 |

从 M45 交付提交到固定基线 `4e35ff0`，除夹具外的源码变更仅涉及 `src/sentry`，模块依赖不变。[M41 快照](../m41/api.txt)的 1,381 项公开声明及字段全部保留。#3 新增 `DropStats` 类型及其 8 个字段、`(*Client).DropStats` 和 `(*Client).SetSendConcurrency` 两个方法，[基线快照](https://github.com/hyperf/hf/blob/4e35ff074d1929ea9fba39fc8b03687b619650a2/plans/api.txt)共 1,392 项。Sentry 没有纳入本次负载。

长测的独立应用始终使用原模块路径。[84f3ca0](https://github.com/hyperf/hf/commit/84f3ca0a4168ed659022f9ba16bda3610cf083d3) 将主线改为 `github.com/hyperf/hf`。与[当前快照](../api.txt)比较时，先核对基线摘要，再只映射 `Framework` 常量的路径值。原有项目仍需按[迁移说明](../../docs/quick-start/install.md#从旧模块迁移)更新依赖。

## 15 个 P0

范围限 Linux/amd64 的同步 HTTP/1.1 单服务，使用 MySQL、Redis 和合成数据。下表按组合负载与手册静态核对划分。独立的隔离测试另计。

| 组件 | 方式 | 核对内容 | 限制与后续动作 |
| --- | --- | --- | --- |
| `config` | 静态 | 配置覆盖顺序与无效配置的构建错误 | 混合索引及隐式类型转换另验 |
| `context` | 负载 | 按 ID 核对请求键隔离及收件任务未继承 HTTP 业务键 | 另验派生任务取消与自建协程退出 |
| `di` | 负载 | 核对请求内实例复用、作用域开闭计数和退出时在途数 | 清理失败时的逆序释放另验 |
| `http-server` | 负载 | 核对回环请求状态、正文和 ID，按观测配置比较任务端到端 p99 | 跨主机传输与 TLS 另验 |
| `http-message` | 静态 | 上传写满时阻止业务执行并清理临时目录 | 实际写满与上传中断另查专项日志 |
| `dispatcher` | 静态 | 中间件短路和重复委派对业务执行次数的影响 | 单次写响应不能保证业务只执行一次 |
| `server` | 静态 | 单监听器停止接入、等待在途请求和超时取消 | 忽略取消的处理器及客户端断连另验 |
| `exception-handler` | 静态 | 响应提交后的短写、写入异常及终止通知 | 客户端需自行核对是否收齐正文 |
| `framework` | 负载 | 核对独立应用启动、进程退出及连接资源回收 | 原包升级回退沿用历史证据，可信分发另验 |
| `validation` | 静态 | Go 字段类型约束与 PHP 验证器的五项已知差异 | 跨语言输入须显式规范化，唯一性由数据库约束 |
| `database` | 负载 | 在相同存储规格与默认池下对照建连和同库收件事务耗时，逐 ID 核账 | 单笔建连与批次池等待分开，提交结果未知先回主核账 |
| `db-connection` | 静态 | 副本落后时回主，切换后拒绝旧 GTID 会话 | 先隔离旧主，再重建路由并重新取位 |
| `cache` | 负载 | 检查缓存返回值、Redis 停机时拒绝及恢复后读取 | 另验失效补偿与并发旧填充 |
| `redis` | 负载 | 校准观测开销，按连接核对慢完成调用的 TCP 队列采样覆盖及服务端执行耗时 | 采样空隙保留未知，队列重叠不能单独证明延迟成因 |
| `async-queue` | 负载 | 逐 ID 核对分区等待、任务完成、流确认及消费者清理，查重复和遗漏 | 同库收件只保护同库副作用，外部操作需下游幂等 |

15 个 P0 均保留部分迁移判定。8 项进入负载，7 项静态核对，另 93 项沿用 M46 证据和剩余边界。108 项中完整迁移 0、部分迁移 94、Go 原生替代 10、无需迁移 2、尚未实现 2。

## 证据与限制

- 在同一基线上交错复测 [M45 detail](../m45/protocol.md) 与 [M46 stock](../m46/protocol.md) 两种观测配置。同一二进制的 detail 记录 16 段命令时间线，stock 记录建连拆分。两者均用 MySQL 默认池，空闲上限 2，打开数不限。服务端与外围探针统一，历史样本不并入新分位数。
- 通过[采集脚本](../../scripts/m47-run.py)和[复算脚本](../../scripts/m47-report.py)核对 [Go 1.26.12](evidence/go1.26.12/summary.json) 与 [Go 1.27.0](evidence/go1.27.0/summary.json) 的记录。四轮常在线校准按关、开、开、关切换连接探针。若开启后合并任务 p99 同时增加超过 10% 和 10 ms，暂停归因。六轮正式负载均开启探针，按工具链、进程、停机与常在线分组，区分校准与正式记录。
- 对超过 20 ms 的 Redis 完成调用，以全部慢调用为分母，分列 20 至 30 ms 和超过 30 ms 两组。按消息 ID 关联应用端连接，检查约 1 ms 间隔的队列采样。目标为至少 90% 有完整样本，无自然样本时不判达标。这里的完整指一次采样的起止均落在调用内。写后同步首样、后续追采、队列非空分开统计。50 ms 间隔的双端端口采样仅用于对照，无法据此补齐应用端缺测或定位转发器内的排队。
- [用例清单](../m43/support.md#按组件核对)涵盖 25 个离线用例和 6 个隔离用例。后者为 `validation:TestM19HyperfValidation`、`database:TestLiveReplica`、`orm:TestM22SaveMySQL`、`cache:TestLiveCacheLeaseAndFill`、`queue/redisstream:TestLiveExclusiveAck`、`queue/reliable:TestLiveJobCrash`。[M46 隔离回归](../m46/support.md#隔离回归)仅作历史参照，本次执行情况见[阶段说明](README.md)。
- PHP 参照固定为 [Hyperf 3.2.9](https://github.com/hyperf/hyperf/tree/111f4122bbd2551726df980a01c040e88bdb4d09)。[归档校验](../../scripts/m19-php.sh)使用 SHA-256 `5843010f4ca834ec5c1199319a3a8ad068be8ae77a18d930cf4d8fa625585a33`。本期在模块改名前按同一归档重跑，108 个入口声明匹配，验证器 42 例中 37 例一致。[第 38 至 42 例](../m43/support.md#php-验证器的五项已知差异)涉及数字字符串、布尔值、条件比较、缺键和空白。第 40 例 Go 接受、PHP 拒绝，另四例方向相反。
- 在仓库根目录运行 `python3 -B scripts/m47-records.py --scope-only`，检查历史列、判定、支持表、用例定义和[当前公开声明](../api.txt)对上述基线的保留情况。去掉 `--scope-only` 另查证据路径及正式测量的工具链、基线提交和预案摘要。两种方式均不启动服务，不把用例定义计为实测通过。
