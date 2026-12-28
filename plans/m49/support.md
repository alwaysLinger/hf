# M49 · 单服务 P0 路径复核

[阶段说明](README.md) · [持续负载预案](protocol.md) · [108 组件矩阵](Hyperf_Go_M49_108组件迁移进度.csv) · [单服务手册](../../docs/core/support.md)

## 已验收起点

固定使用 [M48 提交](https://github.com/hyperf/hf/commit/09b2d8b8db6828e401c9d750ca99815506fd19df) `09b2d8b8db6828e401c9d750ca99815506fd19df`。[第 1 次运行](https://github.com/hyperf/hf/actions/runs/52339008506)有 31 项成功、0 项失败、0 项取消、22 项跳过。[Go 1.26.12](https://github.com/hyperf/hf/actions/runs/52339008506/job/161877194695)、[Go 1.27.0](https://github.com/hyperf/hf/actions/runs/52339008506/job/161877194898) 和 [Go 1.28 RC1](https://github.com/hyperf/hf/actions/runs/52339008506/job/161877194807) 专项均通过。

[上期范围](https://github.com/hyperf/hf/blob/09b2d8b8db6828e401c9d750ca99815506fd19df/plans/m48/support.md)中有 8 项进入组合负载、7 项静态核对。“静态”只描述该表的核对方式，[上期另跑的专项](https://github.com/hyperf/hf/blob/09b2d8b8db6828e401c9d750ca99815506fd19df/plans/m48/README.md)计为历史证据。此处保留 108 行的包名、原序、全部历史列和判定。15 个 P0 均为部分迁移，其余 93 项沿用上期边界。总计完整迁移 0、部分迁移 94、Go 原生替代 10、无需迁移 2、尚未实现 2。

## 路径与可观察条件

按 Linux/amd64、单服务、同步 HTTP/1.1、MySQL、Redis 和合成输入核对。每格的 `包:测试` 对应 `src/<包>/` 中的 Go 用例，同行可共用同一用例的不同分支。表中只列验收条件，是否已执行见下方本期记录。

| 组件 | M48 方式 | 正常 | 失败 | 取消或清理 | 剩余边界与后续动作 |
| --- | --- | --- | --- | --- | --- |
| `config` | 静态 | `config:TestRuntimeSources` 依次应用默认、仓库、环境值 | `config:TestRuntimeInvalidInputs` 拒绝无效地址、容量与宽限期，`kernel:TestRuntimePreflight` 阻止装配 | `kernel:TestRuntimeHTTP` 保持启动快照，取消后排空 | 混合索引与隐式转换另验 |
| `context` | 负载 | `contextx:TestCopyReplaces` 复制键快照并保留引用 | `contextx:TestUnscoped` 无作用域时写入返回 ErrNoScope | `contextx:TestIsolationAndCancellation` 子域隔离业务键并收到父级取消 | 引用值不深拷贝，自建协程由应用等待 |
| `di` | 负载 | `di:TestM15Scope` 作用域内并发共享实例 | `di:TestM15Scope` 拒绝缺失或关闭的作用域，`di:TestM15ScopeFailure` 保留构造和回滚错误 | `di:TestM15ScopeCancellation` 取消构造，`di:TestM15ScopeCleanup` 清理出错时仍按逆序释放 | 不跨请求复用，私有字段注入另验 |
| `http-server` | 负载 | `web:TestNamedRouter` 按路由名和整段参数匹配 | `web:TestNamedRouterRejections` 拒绝重名及冲突 | `web:TestClientDisconnect` 断连后请求收到取消，`kernel:TestM15ScopeHTTP` 检查请求域释放 | 正则和可选段另验，回环不覆盖跨主机传输 |
| `http-message` | 静态 | `web:TestUploadHTTP` 同步读取上传文件 | `web:TestM36UploadDiskFull` 写满时返回 500 且业务调用为零，后续上传返回 201 | `web:TestM21InterruptedUpload` 断连及停机清理本批目录，`web:TestUploadCancellation` 检查取消 | 返回后不能继续使用临时文件，持久化由应用负责 |
| `dispatcher` | 静态 | `web:TestGroupedRoutes` 组合分组中间件，`web:TestM36Delegate` 短路及单次委派分别执行零次和一次业务 | `web:TestM36Delegate` 二次委派可执行两次业务，第二次失败只写一次 409 | `web:TestCancellationAtEntryAndAfterReceived` 取消后阻止业务，`web:TestM36Delegate` 终止后释放资源 | 单份响应不保证只执行一次，禁止依赖中间件为写入去重 |
| `server` | 静态 | `kernel:TestM36ShutdownHTTP` 停止接入并等待在途请求 | `kernel:TestM36ShutdownHTTP` 超时关闭连接并报告期限错误 | `application:TestM18DrainDeadline` 取消请求并等待排空回调后释放依赖 | 不强杀忽略取消的处理器，多端口原子启动另验 |
| `exception-handler` | 静态 | `web:TestRecoveryAndOrderedExceptionHandlers` 按异常链映射响应 | `web:TestM21CommittedResponse` 提交后短写或 panic 不追加响应，`web:TestM36UploadDiskFull` 提交前映射 500 | `web:TestM21CommittedResponse` 先通知终止后释放，`kernel:TestM36ShutdownHTTP` 核对超时退出 | 接收方仍需核对正文完整性 |
| `framework` | 负载 | `kernel:TestRuntimeHTTP` 启动独立监听器并应用请求上限 | `kernel:TestRuntimeRollback` 启动失败时逆序回滚并保留清理错误 | `kernel:TestRuntimeCancellation` 使用独立停止上下文，`kernel:TestM36ShutdownHTTP` 检查停机 | 应用自建后台任务须自行收尾 |
| `validation` | 静态 | `validation:TestM19DependentRules` 执行关联规则，`validation:TestM19HyperfValidation` 对照 42 个输入 | `web:TestM21HTTPValidation` 检查 JSON 和表单的类型差异，拒绝时返回 422 且不进业务 | `web:TestBindAuthorizationAndCancellation` 绑定返回取消错误 | 保留五处 PHP 差异，唯一性由数据库约束 |
| `database` | 负载 | `orm:TestM22SaveMySQL` 部分保存随外层提交同步 | `orm:TestM22SaveGuards` 拒绝非法保存，`data:TestM37CommitReplyMySQL` 丢失提交回复后回主核账 | `data:TestM37CommitOutcomes` 模拟回滚与观察者失败并检查无在用连接，`orm:TestM22SaveMySQL` 回滚保留本地改动 | 提交未知时禁止自动重写，跨方言与并发冲突另验 |
| `db-connection` | 静态 | `database:TestLiveReplica` GTID 定位读、副本落后回主 | `database:TestLiveReplica` 换主后拒绝旧会话，重新取位再读 | `database:TestM37PositionGuard` 模拟探测异常和取消，检查业务未执行且连接归还 | 先隔离旧主，探测与执行间不保证原子切换 |
| `cache` | 负载 | `cache:TestLiveCacheLeaseAndFill` 并发同键只装载一次 | `cache:TestLiveCacheLeaseAndFill` 失租返回 ErrLost，`modelcache:TestM37InvalidationGuards` 拒绝无效补偿配置 | `modelcache:TestM37InvalidationRecovery` 绕过旧值，清空已登记事件并拒绝迟到填充 | 未登记失效时可能旧读，另验网络分区 |
| `redis` | 负载 | `queue/redisstream:TestM18ExclusiveOptIn` 显式启用独占，`queue/redisstream:TestLiveExclusiveAck` 单组确认后删除条目 | `queue/redisstream:TestM37SentinelFailover` 换主后撤销旧所有者，`queue/redisstream:TestM41LostXACK` 成功确认后丢回执 | `queue/redisstream:TestLiveExclusiveAck` 多组时保留条目，`queue/redisstream:TestM37SentinelFailover` 接管后清空待确认项 | 切换前已复制，不推断多节点故障下零丢失 |
| `async-queue` | 负载 | `queue/reliable:TestLiveJobCrash` 子进程退出后重投，同键只生效一次 | `queue/reliable:TestLiveJobCrash` 耗尽尝试进入死信，`queue/reliable:TestM49ExternalEffect` 对照下游有无幂等 | `queue/reliable:TestM18CanceledAdmin` 取消统计和重放，`queue/reliable:TestM49ExternalEffect` 检查待确认和额外重试均为零 | 至少一次投递，外部系统须自行持久化业务幂等键 |

## 三种故障的实测结果

1. **Redis 确认丢失**。真实 Redis 执行 `XACK` 返回 1 后，测试截断成功帧。普通与独占模式各做三轮，强制重放票据并核对同库收件。每个场景均投递 2 次、业务尝试 1 次、MySQL 记账 1 笔合计 75、收件完成 1 次、待确认 0 条。每轮普通模式保留两条流记录，独占模式保留零条。
2. **MySQL 提交未知**。在 `COMMIT` 成功包返回时断开被测连接，调用方收到 `unknown`。事务回调只执行一次，提交后钩子未执行，独立连接按订单核账为 7。业务拒绝的订单无记录，正常提交的订单为 7 且钩子执行一次。回滚回执丢失及观察者失败另由离线驱动模拟。
3. **外部副作用**。[新增用例](../../src/queue/reliable/external_effect_test.go)通过真实 Redis Streams 投递，回环 HTTP 夹具用独立内存账本模拟下游。两组均在首次生效后断连，任务进入重试，第二次完成，待确认项为零。按稳定业务键去重时，2 个请求只生效 1 次。关闭去重的负对照收到 2 个请求，生效 2 次。队列重试可能重复触发外部操作，下游需持久化幂等键。本次未验证真实支付接口、下游崩溃后的持久性或跨服务原子性。

## 本期记录与复验

2026-12-28 17:30:24 至 17:32:29 UTC，Linux/amd64 本地串行执行范围检查和七组专项。七组均通过，失败、跳过各 0。15 个 P0 的正常、失败、取消或清理三类路径共引用 48 个不同的顶层用例，含核心 37 个、真实依赖 7 个、另行核对 4 个。`tmpfs` 重跑核心组的上传用例，重复轮次和子用例均不增加顶层计数。本批按表中工具链分组执行，未在另一版本重复同组。

基于 [6f45e41](https://github.com/hyperf/hf/commit/6f45e413d773b094be1e28046d2685f65e6655db) 的交付前复测在 2026-12-28 22:14:04 至 22:15:34 UTC 进行，仍按下表分配工具链。七组均通过，失败与跳过均为零，覆盖数不叠加。两次都使用隔离服务，与 36 轮常在线校准分开统计。

| 组名 | Go 版本 | 依赖与核对范围 | 实测通过 |
| --- | --- | --- | --- |
| core | 1.26.12 | 无外部服务，含回环 HTTP、驱动模拟和 Linux `/dev/full` 错误注入 | 37 个顶层用例及 22 个必检子用例 |
| live | 1.26.12 | Docker 临时 MySQL 8.4 和 Redis 8.0，回环端口 13306、16379，含提交未知、补偿、队列和 HTTP 下游对照 | 7 个顶层用例及 4 个必检子用例 |
| tmpfs | 1.26.12 | [上传专项](../../scripts/m36-http.sh)在 64 KiB 隔离卷真实写满 | 3 轮均触发 `ENOSPC` |
| php | 1.26.12 | [隔离 PHP 对照](../../scripts/m19-php.sh)，设置 `HYPERF_PHP_HOME`，仅统计验证器专项 | 1 轮共 42 例，37 例一致，5 例已知差异 |
| sentinel | 1.26.12 | [私有网络换主](../../scripts/m37-sentinel.sh)，Docker 内运行一主一从和三个 Sentinel | 1 轮自动换主，接管后无待确认项 |
| xack | 1.26.12 | [确认专项](../../scripts/m41-xack.sh)，Docker 回环端口 14000、16479 | 普通与独占各 3 轮 |
| replica | 1.27.0 | [私有 GTID 双实例](../../scripts/m37-recovery.sh)，普通用户运行，`M10_MYSQL_BASE` 指向 MySQL 安装目录 | 1 轮，含 `TestM37PositionSwitch` |

### GTID 会话切换

MySQL 8.4.13 双实例中，暂停副本 SQL 线程后，直接读副本仍得旧值，粘滞读及携带位点的读从主库取得新值。线程恢复后，位点读绕过共享缓存，在副本读到新值。提升副本后，旧位点、切换前回主和副本会话均被拒绝，旧回调执行 0 次。重新取位后提交 1 次，钩子执行 1 次，在用连接归零。探测异常和取消另由离线驱动模拟。

### 失效补偿和换主

两个客户端的 24 个同键并发读取只装载一次。两笔变更提交后，读取绕过旧缓存，两个已登记事件均已确认，再次重放为空，迟到填充被拒绝。三个 Sentinel 的法定数量设为 2。确认待处理消息和完成状态已复制后，在 ACK 前终止旧主。自动换主后，接管前后旧持有者的续租和确认均被拒绝，投递 2 次、业务执行 1 次、写入 1 次，待确认项和流记录均归零。未覆盖复制前丢失或多节点同时故障。

### PHP 验证器

PHP 8.4.27、Swoole 6.3.2 运行 [Hyperf 3.2.9](https://github.com/hyperf/hyperf/tree/111f4122bbd2551726df980a01c040e88bdb4d09)，源码归档 SHA-256 校验通过，值为 `5843010f4ca834ec5c1199319a3a8ad068be8ae77a18d930cf4d8fa625585a33`。108 个包入口沿用历史核对。[第 38 至 42 例](../m43/support.md#php-验证器的五项已知差异)分别涉及数字字符串、布尔值、条件类型、缺键及空白。第 40 例 Go 接受、PHP 拒绝，其余四例方向相反。另测 Go 的 JSON 和表单入口，两种入口均在条件用例返回 200 并调用业务一次，其余四例返回 422 且未调用业务。

从仓库根目录执行 `python3 -B scripts/m49-scope.py` 静态核对原表摘要、108 行历史列、15 个组件的三类路径、源码测试及本期矩阵。该命令不启动服务。复验时先切换到表中对应的 Go 版本，在持续负载之外用 `bash scripts/m49-p0.sh 组名` 逐组执行。脚本核对测试名和关键子用例，跳过、取消、缺项或失败均中止。
