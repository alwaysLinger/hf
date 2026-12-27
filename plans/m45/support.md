# M45 · Redis 恢复复测的支持边界

[阶段说明](README.md) · [108 组件矩阵](Hyperf_Go_M45_108组件迁移进度.csv) · [单服务手册](../../docs/core/support.md) · [M44 实测表](../m44/results.md)

## 基线和验收状态

本期从 [339ebe819019cee9c9be518d11b87c1e6236a6e0](https://github.com/hyperf/hyperf-go/commit/339ebe819019cee9c9be518d11b87c1e6236a6e0) 接续。M43、M44 与 [M42](https://github.com/hyperf/hyperf-go/commit/2b3e2cd19e3fcaab91660e4b943ebb491d72ea48) 的框架源码和模块依赖一致，观测夹具另计。以下记录 M45 启动时的状态。

| 提交 | GitHub Actions | 限制 |
| --- | --- | --- |
| M42 | [51943122014](https://github.com/hyperf/hyperf-go/actions/runs/51943122014) | 已通过的运行时基线 |
| [M43](https://github.com/hyperf/hyperf-go/commit/fb22606a9d00a9f6f50f6f23e05e1d0c37bd5803) | [第 3 次](https://github.com/hyperf/hyperf-go/actions/runs/51973000140/attempts/3) | 计费限制，25 项未启动，19 项未选 |
| M44 | [第 1 次](https://github.com/hyperf/hyperf-go/actions/runs/52045817591/attempts/1) | 计费限制，19 项未启动，22 项未选 |

各期按各自交付 SHA 核对任务和日志。历史本地实测、档案复算、未选、跳过、取消或缺失的检查均不计为当期 Actions 通过。

## 15 个 P0

范围限 Linux/amd64 单服务、同步 HTTP/1.1、MySQL 和 Redis。下列 8 项参与组合负载，另 7 项按手册静态核对。方式描述本期复核范围，实测结果见[阶段说明](README.md)。例如数据库路径经过同库收件事务，ORM 部分保存及 GTID 切主仍需各自专项。

| 组件 | 方式 | 核对内容 | 限制与后续动作 |
| --- | --- | --- | --- |
| `config` | 静态 | 默认值、仓库配置与环境变量的覆盖顺序，非法配置的拒绝时机 | 混合索引与隐式转换另验 |
| `context` | 负载 | 以请求 ID 核对上下文隔离，检查收件任务未继承 HTTP 业务键 | 派生任务的取消与自行启动的协程另验 |
| `di` | 负载 | 核对同一请求内的实例复用、作用域开闭计数及退出时的在途数 | 清理失败时的逆序释放另验 |
| `http-server` | 负载 | 核对回环请求的状态、正文、ID 和任务端到端耗时 | 公网、TLS 和跨主机传输另验 |
| `http-message` | 静态 | 上传写满时拒绝执行业务并清理临时目录 | 上传中断和实际写满另查隔离用例 |
| `dispatcher` | 静态 | 中间件短路与重复委派对响应和业务执行次数的影响 | 业务层须防范重复执行 |
| `server` | 静态 | 单监听器停止接入、等待在途请求及超时关闭 | 忽略取消的处理器及客户端断连另验 |
| `exception-handler` | 静态 | 响应提交后的短写与写入异常如何通知 | 客户端是否收齐正文需由客户端核对 |
| `framework` | 负载 | 检查独立应用启动、退出、资源关闭与复测环境 | 原包回退沿用历史记录，可信分发另验 |
| `validation` | 静态 | Go 字段类型约束及 PHP 验证器的五项已知差异 | 跨语言输入显式规范化，唯一性由数据库约束 |
| `database` | 负载 | 区分连接等待、事务体和提交耗时，按 ID 核对同库收件与写入 | 批次等待不能直接分摊给单笔，提交结果未知时先回主核账 |
| `db-connection` | 静态 | 副本落后时回主，切换后拒绝旧 GTID 会话 | 先隔离旧主，再重建路由和定位会话 |
| `cache` | 负载 | 核对缓存值、Redis 停机时的拒绝及恢复后的读取 | 失效补偿和并发旧填充另验 |
| `redis` | 负载 | 对照完成命令的客户端耗时、服务端观测、独立往返及主机停顿 | 时间重叠不能单独证明服务端排队或持久化耗时 |
| `async-queue` | 负载 | 核对分区等待、任务完成、流确认及清理，逐 ID 查漏记和重复 | 同库收件只覆盖同库副作用，外部操作需下游幂等 |

15 个 P0 均保留部分迁移判定。其余 93 个包逐行沿用 M44，保留原证据与未覆盖项。全表完整迁移 0、部分迁移 94、Go 原生替代 10、无需迁移 2、尚未实现 2。单条路径通过不改变包级分类。

## 本期观测与历史证据

- 上期的 [Go 1.26.12 第 3 轮](../m44/README.md#go-12612-的跨分区完成调用)中，10 个分区的完成命令同时在途至少 176.254 ms。[Go 1.27.0 第 5 轮](../m44/README.md#go-1270-的持续回退)的四项比较逐一剔除任一对批次后仍越线。两者是本期独立复测的依据。新记录只解释本次请求，不能补出历史消息当时缺少的服务端时间。
- 本期按[采集脚本](../../scripts/m45-run.py)和[复算脚本](../../scripts/m45-report.py)核对 [Go 1.26.12](evidence/go1.26.12/summary.json) 与 [Go 1.27.0](evidence/go1.27.0/summary.json) 的记录。结果按工具链分别判定，短测不计入性能结论。
- [既有用例清单](../m43/support.md#按组件核对)含 25 个离线用例及 6 个隔离用例。后者分别为 `validation:TestM19HyperfValidation`、`database:TestLiveReplica`、`orm:TestM22SaveMySQL`、`cache:TestLiveCacheLeaseAndFill`、`queue/redisstream:TestLiveExclusiveAck`、`queue/reliable:TestLiveJobCrash`。[M44 隔离回归](../m44/support.md#隔离回归)只作历史记录。[本期六例复测](#隔离回归)单列于下。
- PHP 参照固定为 [Hyperf 3.2.9](https://github.com/hyperf/hyperf/tree/111f4122bbd2551726df980a01c040e88bdb4d09)，[归档校验](../../scripts/m19-php.sh)使用 SHA-256 `5843010f4ca834ec5c1199319a3a8ad068be8ae77a18d930cf4d8fa625585a33`。本期复核了 108 个入口声明。验证器 42 例中 37 例一致，[第 38 至 42 例](../m43/support.md#php-验证器的五项已知差异)涉及数字字符串、布尔值、条件比较、缺键及空白处理，继续保留差异。
- [公开 API 快照](../m41/api.txt)含 1,381 项声明与字段。运行 `python3 -B scripts/m45-records.py` 核对历史列、分类、用例定义、支持表和证据路径。该命令不会启动服务，也不替代负载与契约测试。

## 隔离回归

M45 云工作区按用例逐一核对了六个顶层测试的通过记录，未见跳过、失败或竞态报告。重复轮次和子测试只计入所属用例。此处记录独立回归，组合负载和 GitHub Actions 分别验收。

在仓库根目录按表切换工具链，设置 `export GOWORK=off GOTOOLCHAIN=local GOMAXPROCS=2 GOFLAGS=-p=2`。按[工作流](../../.github/workflows/ci.yml)配置空白 MySQL 和 Redis 容器，仅绑定回环地址的 13306 和 16379 端口。GTID 用例另以非特权用户运行，`M10_MYSQL_BASE` 指向 MySQL 安装目录，脚本在 14306 和 14307 启动临时主从实例。PHP 对照复用已安装的[隔离环境](../../src/archive/m2/verify/php-runtime/setup.sh)，将 `HYPERF_PHP_HOME` 指向该环境的绝对路径。

| 工具链 | 命令 | 观察结果 |
| --- | --- | --- |
| Go 1.27.0 | 依次执行 `python3 -B scripts/m19-records.py --check --upstream "$HYPERF_PHP_HOME/hyperf"`、`python3 -B scripts/m35-audit.py --upstream "$HYPERF_PHP_HOME/hyperf"`、`bash scripts/m19-php.sh` | PHP 8.4.27、Swoole 6.3.2。归档摘要和 108 个入口声明吻合。验证器重现上述五处差异，DI、AOP、ORM、集合和雪花 ID 的对照也符合预期 |
| Go 1.27.0 | `bash scripts/m10-check.sh replica` | MySQL 8.4.13 副本落后时按位置回主，恢复后可读副本。切主后旧会话的业务回调为零，新位置提交和钩子各一次，在用连接归零 |
| Go 1.26.12 | `bash scripts/m22-data.sh live` | MySQL 8.4.13 连续三轮通过，覆盖保存否决、回滚、第二连接、部分保存、观察器报错和刷新 |
| Go 1.26.12 | `M8_LIVE=1 M4B_LIVE=1 M12_REDIS=1 go test -race -mod=readonly -count=1 -timeout=2m -v -run '^TestLive(CacheLeaseAndFill\|ExclusiveAck\|JobCrash)$' ./src/cache ./src/queue/redisstream ./src/queue/reliable` | Redis 8.0.6 下 24 个并发读者只加载一次，拒绝旧填充和旧消费者确认。子进程退出后，接管和耗尽两条路径各产生一次业务效果，待确认数均归零 |
