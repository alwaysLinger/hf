# M42 · 15 个 P0 组件的稳定支持范围复核

[单服务支持表](../../docs/core/support.md) · [108 组件矩阵](Hyperf_Go_M42_108组件迁移进度.csv) · [准入标准](../m35/README.md#稳定版准入建议) · [复核脚本](../../scripts/m42-records.py)

适用范围为 Linux/amd64、单个服务进程、同步 HTTP/1.1、MySQL 和 Redis。响应状态以默认异常处理为准。15 个 P0 都保留“部分迁移”。支持某一条路径不能推出整包等价，也不构成稳定版发布批准。

- **历史基线**为 [M41 提交 9408c9c7b08280c264d7ae1868792359a32c4dd1](https://github.com/hyperf/hyperf-go/commit/9408c9c7b08280c264d7ae1868792359a32c4dd1)及[对应验收](https://github.com/hyperf/hyperf-go/actions/runs/51902359548)。沿用 [1,381 项公开声明和字段](../m41/api.txt)。[M41 的分区对照与 XACK 故障记录](../m41/README.md)只说明该提交的行为。
- **复测候选**为 [M42 运行时 df357ce](https://github.com/hyperf/hyperf-go/commit/df357ce818b7b8d5dd9e5b176302b0c1b2c936b8)。使用 go-redis v9.17.3。此前的 v9.17.2 长测仅作对照。额外检查 [拒绝读取时的拨号队列](../../src/cache/dial_retention_test.go)。
- **本表是检查清单**。按 [M36](../m36/README.md) 的顺序和测试名逐项核对。“长测”表示该组件另有 M42 组合负载覆盖，共 8 项。“静态”表示本表核对支持边界，未增加该组件的长测场景，共 7 项。每行列出的用例仍须按本期提交检查运行日志，长测不能替代这些用例。
- 末列按 `src` 下的包路径和测试名定位。去重后共 25 个离线用例、6 个隔离服务用例。下文给出隔离任务和额外的取消、故障检查。只有对应步骤执行、用例明确通过，才算本期通过。

| 组件 | 范围 | 支持路径 | 失败、取消或清理时要核对的行为 | 未承诺或需另验 | M36 必核用例 |
| --- | --- | --- | --- | --- | --- |
| `config` | 静态 | 默认值、仓库值、环境变量依次覆盖 | 无效地址、容量或宽限期在构建时被拒，未进入依赖装配 | 任意混合索引或隐式类型转换 | `config:TestRuntimeSources` `config:TestRuntimeInvalidInputs` `kernel:TestRuntimePreflight` |
| `context` | 长测 | 按请求隔离键值，派生上下文跟随父级取消 | 无作用域写入返回 `ErrNoScope`，取消后调用方等待子任务退出 | 引用值深拷贝、自动回收自建协程 | `contextx:TestIsolationAndCancellation` `contextx:TestUnscoped` `contextx:TestCopyReplaces` |
| `di` | 长测 | 同一作用域内并发取用同一实例 | 构造失败或关闭后拒绝取值，逆序清理时某项失败仍释放其余资源 | 私有字段自动注入、跨请求共用请求对象 | `di:TestM15Scope` `di:TestM15ScopeCleanup` `di:TestM15ScopeFailure` |
| `http-server` | 长测 | 命名路由、分组与整段参数 | 拒绝重名或冲突模板，方法不匹配返回 405，检查入口取消 | 任意正则与可选段，公网容量 | `web:TestNamedRouter` `web:TestNamedRouterRejections` |
| `http-message` | 静态 | 限量上传，在处理器内同步读取文件 | 中断或写满后清理整批文件，写满返回 500，业务零次，后续小上传可用 | 返回后继续读取临时文件、自动持久化 | `web:TestM36UploadDiskFull` `web:TestUploadHTTP` `web:TestM21InterruptedUpload` |
| `dispatcher` | 静态 | 中间件短路或委派一次，按外层结果响应 | 二次委派可能执行业务两次，核对写响应、终止与释放各一次 | 自动去重或并发读同一请求体 | `web:TestM36Delegate` `web:TestGroupedRoutes` |
| `server` | 静态 | 单监听器停止接入并排空请求 | 超时关闭连接、取消请求并返回超时错误，核对清理顺序和重复关闭 | 408 送达、多端口原子启动、强制终止处理器 | `kernel:TestM36ShutdownHTTP` `application:TestM18DrainDeadline` |
| `exception-handler` | 静态 | 异常映射及同步写入失败的终止通知 | 短写保留错误，写入 panic 通知后继续传播，释放资源且不追加响应 | 提交后改写状态、保证客户端收齐正文 | `web:TestM21CommittedResponse` `web:TestM36UploadDiskFull` `kernel:TestM36ShutdownHTTP` |
| `framework` | 长测 | 启动钩子按序运行，停机后释放容器资源 | 启动失败逆序回滚，保留启动及清理错误，排空后在途归零 | 自动等待用户自行启动的后台任务 | `kernel:TestRuntimeRollback` `kernel:TestRuntimeCancellation` `kernel:TestM36ShutdownHTTP` |
| `validation` | 静态 | 带类型输入，按字段报告校验错误 | 严格入口的字段错误返回 422，写业务前拒绝，另查绑定取消 | 宽松类型比较、替代数据库唯一约束 | `validation:TestM19DependentRules` `validation:TestM19HyperfValidation` `web:TestM21HTTPValidation` |
| `database` | 长测 | MySQL 脏列和部分保存，外层提交后同步 | 取消或回滚保留本地修改，提交状态未知须按业务键核账，禁止自动重复写 | 跨方言一致性、自动解决并发写冲突 | `orm:TestM22SaveGuards` `orm:TestM22SaveMySQL` |
| `db-connection` | 静态 | MySQL GTID 定位读，落后回主，追平后可读副本 | 切主后拒绝旧会话，隔离旧主、重建路由并重新取位，检查连接释放 | 探测与执行间的原子切换、双主写入 | `database:TestLiveReplica` |
| `cache` | 长测 | Redis 按键填充，已登记的待补偿键可回主 | 旧租约续租或释放返回 `ErrLost`，失效后拒绝迟到填充 | 漏登记失效或网络分区下的强一致性 | `cache:TestLiveCacheLeaseAndFill` |
| `redis` | 长测 | Streams 独占模式校验持有者，单组确认可删消息 | 旧持有者确认返回 `ErrLost`，第二组存在时保留条目，核对待确认数 | 普通流自动删除、异步复制故障零丢失 | `queue/redisstream:TestM18ExclusiveOptIn` `queue/redisstream:TestLiveExclusiveAck` |
| `async-queue` | 长测 | 至少一次投递，租约超时可恢复 | 消费者退出后重领，耗尽转死信，用稳定键核对同一订阅者的同库入账 | 跨进程互斥、跨库或外部支付恰好一次 | `queue/reliable:TestLiveJobCrash` |

## 如何核对本期验收

从仓库根目录运行 `python3 scripts/m42-records.py`，离线核对矩阵、用例来源、API 快照与证据路径。该命令只查记录，不启动服务。

以 M42 最终提交的 [CI](../../.github/workflows/ci.yml) 为准。不能用 M41 的运行、离线校验或模拟错误补齐缺失、跳过、取消或失败的用例。Go 1.26.12、1.27.0 是两版稳定工具链，1.28.0-rc.1 只参加相应 CI 矩阵。

1. 核对归档及每版常规回归。用 [M36 脚本](../../scripts/m36-http.sh) 的 core 日志逐名检查 25 个离线用例，复核三组 HTTP 故障和子用例各三轮。tmpfs 步骤还须在隔离的 64 KiB 文件系统上真正触发三次写满。入口、绑定、作用域取消及请求资源清理另看 `web:TestCancellationAtEntryAndAfterReceived`、`web:TestBindAuthorizationAndCancellation`、`di:TestM15ScopeCancellation`、`kernel:TestM15ScopeHTTP`。普通整包汇总无法逐名确认时，应查详细日志或单独复跑。
2. `[m20-live]` 下的 6 个隔离用例按任务分别核对。PHP 任务检查 `TestM19HyperfValidation`。数据任务检查 `TestM22SaveMySQL`、`TestLiveCacheLeaseAndFill`、`TestLiveExclusiveAck`、`TestLiveJobCrash`。GTID 任务检查 `TestLiveReplica`。每个任务按实际工具链计一次，不按矩阵版本数倍增。
3. `[m29-live]` 检查同库收件、提交后断线和完成回执丢失。`[m37-live]` 检查提交结果未知、GTID 会话切换、失效补偿与三 Sentinel 切主。`[m38-live]` 检查部分注册撤销、代理换主和旧消费者提交被拒。注册中心、其他代理和 PostgreSQL 仍在本表范围之外。
4. `[m41-live]` 复核分区互斥、取消和异常释放，以及 `queue/redisstream:TestM41LostXACK` 在普通流与独占流各三轮的结果。应读到 XACK 成功帧后截断回执，强制重放后只入账一次。与 ACK 前断线或任务状态回执丢失分开计数。
5. `[m42-live]` 核对本期专项。短测不计入长测时长。按下表分别查验两版稳定 Go 的证据。

### 长测和软件包的证据边界

| 检查对象 | 应检查的记录 | 能回答的问题 |
| --- | --- | --- |
| [恢复与常在线对照](../../scripts/m42-run.py) | `evidence/<Go 版本>/` 的 build.json、run.json、latency.csv、summary.json | [独立服务](../../src/fixtures/m42/entry.go.tmpl)固定 16 个分区，比较默认池和 4、8、12 三档连接池的排队、提交、确认和端到端时延。各档同时设置最大连接数与空闲连接数上限，无法单独归因给其中一项 |
| 热点与分散路由 | 同一组记录的 grid 窗口 | 仅用 4 和 8 两档连接池，分别比较 1、4、8、16、32 个分区。热点时每轮 12 个请求中有 9 个使用同一账户路由键，业务消息 ID 仍逐条唯一。核对等待、逐笔入账、收件回执、队列残留与退出时连接释放 |
| [历史复算](history/results.json) | [M41 原始样本分析](../../scripts/m42-history.py) | 检查前后两窗的分区任务 p99 对删去部分轮次是否敏感，不能当作新的独立运行 |
| [本地原包演练](../../scripts/m42-package.py) | [Go 1.26.12](package/go1.26.12.json)、[Go 1.27.0](package/go1.27.0.json) | 检查 M40 到 M42 再回退的原包、许可、配置和业务记录。正式发布的授权与可信来源须另行核对 |

## PHP 差异与迁移

固定参照为 [Hyperf 3.2.9](https://github.com/hyperf/hyperf/tree/111f4122bbd2551726df980a01c040e88bdb4d09)，归档 SHA-256 为 `5843010f4ca834ec5c1199319a3a8ad068be8ae77a18d930cf4d8fa625585a33`。[历史双边记录](../m40/evidence/actions.txt)中 108 个包核对入口声明，验证器 42 例有 37 例一致，以下 5 例差异仍须逐一保留。按[验证器断言](../../src/validation/relations_test.go)和 [Go HTTP 入口用例](../../src/web/strict_http_test.go)复核，未将 PHP 直接调用等同于 HTTP 全链路或分区性能验证。

| 例 | 输入和规则 | Go | PHP | 迁移处理 |
| --- | --- | --- | --- | --- |
| 38 | 字符串 "7" 检查 integer | 拒绝 | 接受 | 需要整数时先显式转换 |
| 39 | 数值 1 检查 boolean | 拒绝 | 接受 | 显式转换业务允许的布尔值 |
| 40 | id 为字符串 "1"，x 缺失，RequiredIf 与整数 1 比较 | 接受 | 拒绝 | 统一输入与条件值的类型 |
| 41 | x 为 null，y 缺失，Same(y) | 拒绝 | 接受 | 区分缺键与空值 |
| 42 | x 为两个空格，y 为 a，Same(y) | 拒绝 | 接受 | 明确空白规范化和可选字段策略 |
