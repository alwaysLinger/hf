# M46 · MySQL 建连与 Redis 传输观测的支持边界

[阶段说明](README.md) · [108 组件矩阵](Hyperf_Go_M46_108组件迁移进度.csv) · [单服务手册](../../docs/core/support.md) · [历史复算](history.md)

## 起点和证据

本期从 [M45 交付提交 64343d42ab6d39fda28ddfbb2ad718ade1e48906](https://github.com/hyperf/hyperf-go/commit/64343d42ab6d39fda28ddfbb2ad718ade1e48906) 接续。与通过主线验收的 M42 比对，框架源码与模块依赖一致，观测夹具另计。以下按固定运行列出本期启动时的记录。若有补验，按各自的原提交与最新尝试单独核对。

| 提交 | GitHub Actions | 当次结果 |
| --- | --- | --- |
| [M42](https://github.com/hyperf/hyperf-go/commit/2b3e2cd19e3fcaab91660e4b943ebb491d72ea48) | [51943122014](https://github.com/hyperf/hyperf-go/actions/runs/51943122014) | 主线验收通过 |
| [M43](https://github.com/hyperf/hyperf-go/commit/fb22606a9d00a9f6f50f6f23e05e1d0c37bd5803) | [第 3 次](https://github.com/hyperf/hyperf-go/actions/runs/51973000140/attempts/3) | 计费限制，25 项未启动，19 项未选 |
| [M44](https://github.com/hyperf/hyperf-go/commit/339ebe819019cee9c9be518d11b87c1e6236a6e0) | [第 1 次](https://github.com/hyperf/hyperf-go/actions/runs/52045817591/attempts/1) | 计费限制，19 项未启动，22 项未选 |
| [M45](../m45/README.md) | [第 1 次](https://github.com/hyperf/hyperf-go/actions/runs/52090761946/attempts/1) | 计费限制，22 项未启动，22 项未选 |

## 15 个 P0

范围限 Linux/amd64、同步 HTTP/1.1 单服务、MySQL 与 Redis。下表列出组合负载涉及的 8 项及按手册静态核对的 7 项。单独的隔离用例按实际执行记录另计。数据库一行核对同库收件事务，连接路由一行专指 GTID 定位读，建连采样不足以验证切主行为。

| 组件 | 方式 | 核对内容 | 限制与后续动作 |
| --- | --- | --- | --- |
| `config` | 静态 | 配置覆盖顺序和构建时对非法参数的拒绝 | 混合索引及隐式类型转换另验 |
| `context` | 负载 | 按 ID 检查请求键隔离，核对收件任务未继承 HTTP 业务键 | 另验派生任务取消与自建协程退出 |
| `di` | 负载 | 核对请求内实例复用、作用域开闭计数与退出时在途数 | 清理失败时的逆序释放另验 |
| `http-server` | 负载 | 检查回环请求的状态、正文和 ID，按任务端到端耗时排序 | 跨主机传输与 TLS 另验 |
| `http-message` | 静态 | 上传写满时阻止业务执行并清理临时目录 | 实际写满与上传中断另查专项日志 |
| `dispatcher` | 静态 | 中间件短路和重复委派对业务执行次数的影响 | 单次写响应不能保证业务只执行一次 |
| `server` | 静态 | 单监听器停止接入、等待在途请求和超时取消 | 忽略取消的处理器及客户端断连另验 |
| `exception-handler` | 静态 | 响应提交后的短写、写入异常及终止通知 | 客户端需自行核对是否收齐正文 |
| `framework` | 负载 | 核对独立应用启动、进程退出及连接资源回收 | 原包升级回退沿用历史证据，可信分发另验 |
| `validation` | 静态 | Go 字段类型约束与 PHP 验证器的五项已知差异 | 跨语言输入须显式规范化，唯一性由数据库约束 |
| `database` | 负载 | 对照默认池与保留 12 个空闲连接的池，分开计时 TCP 建连、首包、认证和会话初始化 | 按 ID 核对收件与写入，池等待按批核对，提交结果未知先回主核账 |
| `db-connection` | 静态 | 副本落后时回主，切换后拒绝旧 GTID 会话 | 先隔离旧主，再重建路由并重新取位 |
| `cache` | 负载 | 验证缓存返回值、Redis 停机时拒绝及恢复后读取 | 另验失效补偿与并发旧填充 |
| `redis` | 负载 | 对照任务完成调用、Redis 执行和应用主机与 Redis 容器的 TCP 队列 | 采样空隙无法排除短暂停顿，时间重叠只说明关联 |
| `async-queue` | 负载 | 核对分区等待、任务完成、流确认和消费者清理，逐 ID 查重复及遗漏 | 同库收件仅保护同库副作用，外部操作需下游幂等 |

15 个 P0 均保留部分迁移判定。其余 93 项沿用 M45，保留原有证据及剩余边界。全表完整迁移 0、部分迁移 94、Go 原生替代 10、无需迁移 2、尚未实现 2。单条路径的验证无法覆盖上游包的全部职责。

## 如何核对

- [预案](protocol.md)中的 stock 与 keep 仅在[临时服务](../../src/fixtures/m46/connect.patch)中采用不同的空闲连接上限。最大打开连接数保持不限，观察总连接数和回收成本。保留上限不保证实际持有 12 个空闲连接。双端 TCP 队列按端口采样，包含探针流量，无法定位单笔消息在转发器内的排队时间。
- [M45 复算](history.md)只重排旧样本。新观测按[采集脚本](../../scripts/m46-run.py)和[复算脚本](../../scripts/m46-report.py)分别核对 [Go 1.26.12](evidence/go1.26.12/summary.json) 与 [Go 1.27.0](evidence/go1.27.0/summary.json) 的记录。短测和旧记录不计入本期正式测量。
- [既有清单](../m43/support.md#按组件核对)含 25 个离线用例和 6 个隔离用例。隔离用例为 `validation:TestM19HyperfValidation`、`database:TestLiveReplica`、`orm:TestM22SaveMySQL`、`cache:TestLiveCacheLeaseAndFill`、`queue/redisstream:TestLiveExclusiveAck`、`queue/reliable:TestLiveJobCrash`。[M45 的六项隔离实测](../m45/support.md#隔离回归)仅作历史参照。本期以[交付记录](README.md)列出的实测范围为准。
- PHP 固定参照 [Hyperf 3.2.9](https://github.com/hyperf/hyperf/tree/111f4122bbd2551726df980a01c040e88bdb4d09)，[归档脚本](../../scripts/m19-php.sh)核对 SHA-256 `5843010f4ca834ec5c1199319a3a8ad068be8ae77a18d930cf4d8fa625585a33`。M45 核对的 108 个入口声明匹配，验证器 42 例中 37 例一致，[第 38 至 42 例](../m43/support.md#php-验证器的五项已知差异)涉及数字字符串、布尔值、条件比较、缺键和空白处理。本期保留五处差异。
- 运行 `python3 -B scripts/m46-records.py` 核对历史列、当期判定、P0 支持表、用例定义、[1,381 项公开声明与字段](../m41/api.txt)的历史快照及证据路径。此命令不启动应用，不将旧测试的存在计作本期通过。

## 隔离回归

本期在独立环境核对上述六项顶层用例。各自均通过，无跳过或竞态报告。只按顶层用例计数。下面的隔离回归不改变矩阵中组合负载的覆盖范围。

在仓库根目录按表切换 Go 版本，使用 `GOWORK=off GOTOOLCHAIN=local GOMAXPROCS=2 GOFLAGS=-p=2`。本机服务仅绑定回环地址。Redis 使用 16379，MySQL 单机使用 13306，均用[工作流](../../.github/workflows/ci.yml)的空白服务配置。主从用例另以非特权账户启动两个临时 MySQL 实例，M10_MYSQL_BASE 指向包含服务端、客户端、共享文件和插件的安装目录。PHP 使用[隔离脚本](../../src/archive/m2/verify/php-runtime/setup.sh)和独立的 HYPERF_PHP_HOME。

| Go | 命令 | 本期结果 |
| --- | --- | --- |
| 1.27.0 | `python3 -B scripts/m19-records.py --check --upstream "$HYPERF_PHP_HOME/hyperf"`、`python3 -B scripts/m35-audit.py --upstream "$HYPERF_PHP_HOME/hyperf"`、`bash scripts/m19-php.sh` | PHP 8.4.27、Swoole 6.3.2。核对上述归档、108 包、2,011 个 PHP 文件及 108 个入口声明。7 个 Go 包共 18 个顶层测试通过，验证器 37/42 一致。第 38、39、41、42 例 PHP 接受而 Go 拒绝，第 40 例方向相反。DI、AOP、ORM、集合和雪花 ID 的对照也符合预期 |
| 1.27.0 | `bash scripts/m10-check.sh replica` | MySQL 8.4.13 复制暂停时按位置回主，恢复后从副本读。切主后拒绝旧位置和旧会话，旧回调为零，新位置提交和钩子各一次，在用连接清零 |
| 1.26.12 | `bash scripts/m22-data.sh live` | MySQL 8.4.13 保存测试三轮通过，核对否决、回滚、第二连接、生成值、部分保存、观察器错误、刷新和后续编辑 |
| 1.26.12 | `M8_LIVE=1 M4B_LIVE=1 M12_REDIS=1 go test -race -mod=readonly -count=1 -timeout=2m -v -run '^TestLive(CacheLeaseAndFill\|ExclusiveAck\|JobCrash)$' ./src/cache ./src/queue/redisstream ./src/queue/reliable` | Redis 8.0.6 两客户端 24 并发只加载一次，旧填充和旧消费者确认被拒绝。子进程退出后接管与耗尽两条路径业务效果各一次，待确认清零 |
