# M43 · 15 个 P0 的支持范围与验收清单

[单服务支持表](../../docs/core/support.md) · [108 组件矩阵](Hyperf_Go_M43_108组件迁移进度.csv) · [稳定版准入标准](../m35/README.md#稳定版准入建议) · [离线核验](../../scripts/m43-records.py)

本轮基线和复验候选为 [M42 主线 2b3e2cd19e3fcaab91660e4b943ebb491d72ea48](https://github.com/hyperf/hyperf-go/commit/2b3e2cd19e3fcaab91660e4b943ebb491d72ea48)。[已通过的 22 个任务](https://github.com/hyperf/hyperf-go/actions/runs/51943122014)只证明上期提交。核对本期结果时，须使用 M43 最终交付提交对应的 [Actions](../../.github/workflows/ci.yml)，逐项排除失败、取消、缺失和跳过的用例。

范围限 Linux/amd64 单进程服务、同步 HTTP/1.1、MySQL 与 Redis。响应码采用默认异常处理。15 个 P0 都保留“部分迁移”。其余 93 个包沿用 M42 的证据和剩余边界。整表仍为部分迁移 94、Go 原生替代 10、无需迁移 2、尚未实现 2、完整迁移 0。

## 按组件核对

“长测”表示本期组合负载覆盖该组件的部分路径，共 8 项。“静态”表示仅复核支持边界，共 7 项。两组均须查末列中的[既有用例](../m36/README.md)。例如长测直接访问 MySQL 并写入同库收件表，模型部分保存和回滚仍要查 ORM 测试。测试名以 `src` 下包路径定位，去重后共 25 个离线用例和 6 个隔离用例。

| 组件 | 本期范围 | 应观察的行为 | 限制与后续处理 | 必核用例 |
| --- | --- | --- | --- | --- |
| `config` | 静态 | 默认值、仓库值和环境变量依次覆盖，无效参数在装配前被拒 | 混合索引和隐式类型转换另验 | `config:TestRuntimeSources` `config:TestRuntimeInvalidInputs` `kernel:TestRuntimePreflight` |
| `context` | 长测 | 检查请求键值隔离，派生上下文接收取消，任务调用不继承 HTTP 业务键 | 调用方负责等待自建协程退出，引用值不作深拷贝 | `contextx:TestIsolationAndCancellation` `contextx:TestUnscoped` `contextx:TestCopyReplaces` |
| `di` | 长测 | 同一请求重复取值返回同一实例，核对作用域开闭和失败后的逆序释放 | 跨请求不得复用请求对象，应用自管资源另验 | `di:TestM15Scope` `di:TestM15ScopeCleanup` `di:TestM15ScopeFailure` |
| `http-server` | 长测 | 按线程核对回环 HTTP 状态、响应正文与时延，重名或冲突路由应被拒 | 公网、TLS 和持续饱和流量需单独压测 | `web:TestNamedRouter` `web:TestNamedRouterRejections` |
| `http-message` | 静态 | 处理器内同步读取，上传中断或写满后清理整批文件，写满返回 500 且不执行业务 | 需要持久化的文件在处理器返回前转存 | `web:TestM36UploadDiskFull` `web:TestUploadHTTP` `web:TestM21InterruptedUpload` |
| `dispatcher` | 静态 | 核对短路、一次委派及重复委派后的响应次数、终止通知与作用域释放 | 重复委派仍可能执行业务两次，需在应用层防重 | `web:TestM36Delegate` `web:TestGroupedRoutes` |
| `server` | 静态 | 单监听器停止接入并排空，超时关闭连接、取消请求并返回超时错误 | 客户端可能收不到响应，忽略取消的处理器无法强制终止 | `kernel:TestM36ShutdownHTTP` `application:TestM18DrainDeadline` |
| `exception-handler` | 静态 | 核对异常映射与终止事件，短写保留错误，写入 panic 继续传播 | 已提交响应不能改写状态，也无法保证客户端收齐正文 | `web:TestM21CommittedResponse` `web:TestM36UploadDiskFull` `kernel:TestM36ShutdownHTTP` |
| `framework` | 长测 | 核对独立应用启动、排空与资源关闭，另查构建、安装和原包回退 | 正式分发来源、签署及生产数据库结构回退须另验 | `kernel:TestRuntimeRollback` `kernel:TestRuntimeCancellation` `kernel:TestM36ShutdownHTTP` |
| `validation` | 静态 | 校验带类型的输入，严格 HTTP 入口字段错误返回 422，核对五项 PHP 差异 | 迁移时显式规范化输入，唯一性仍由数据库约束 | `validation:TestM19DependentRules` `validation:TestM19HyperfValidation` `web:TestM21HTTPValidation` |
| `database` | 长测 | 比较默认池与 8 连接池的等待及 MySQL 提交，按键核对同库收件和写入次数 | 提交结果未知时回主核账，禁止自动重复写 | `orm:TestM22SaveGuards` `orm:TestM22SaveMySQL` |
| `db-connection` | 静态 | GTID 定位读在副本落后时回主，切主后拒绝旧会话并释放连接 | 先隔离旧主，再重建路由和会话，探测与执行间仍可能切换 | `database:TestLiveReplica` |
| `cache` | 长测 | 交错运行两版 Redis 驱动，核对缓存取值、停机时拒绝和恢复，另查拨号对象留存 | 失效补偿依赖完整登记，模拟拨号拒绝需与真实停机区分 | `cache:TestLiveCacheLeaseAndFill` |
| `redis` | 长测 | 核对流确认与消费者清理，另查持有者变更和 XACK 成功后丢回执 | 确认往返无法单独量出磁盘同步，异步复制仍有丢失窗口 | `queue/redisstream:TestM18ExclusiveOptIn` `queue/redisstream:TestLiveExclusiveAck` |
| `async-queue` | 长测 | 对照开启 MySQL 参数插值前后的热点分区等待与任务全程，逐笔核对入账和队列残留 | 同一业务键保持互斥，跨进程重投或外部副作用须由下游防重 | `queue/reliable:TestLiveJobCrash` |

## 区分本期实测与历史回放

从仓库根目录执行 `python3 -B scripts/m43-records.py`，检查矩阵逐行继承、支持表、测试名、证据路径及参照版本。该命令只核对记录，实测结论另查日志。Go 1.26.12、1.27.0 各自核对长测，Go 1.28 RC1 参加 CI 回归。短测时长不计入长测。

| 验收入口 | 核对内容 |
| --- | --- |
| 常规矩阵 | 查 [M36 core](../../scripts/m36-http.sh) 的 25 项逐名通过记录。中间件、上传、停机用例各三轮，另查独立 64 KiB tmpfs 三次真实写满。M19 离线回放中的条件跳过项不计入实测 |
| `[m20-live]` | 6 个隔离用例分属三个任务。Go 1.27.0 的 PHP 对照检查 TestM19HyperfValidation，GTID 任务检查 TestLiveReplica。Go 1.26.12 数据任务检查 TestM22SaveMySQL、TestLiveCacheLeaseAndFill、TestLiveExclusiveAck、TestLiveJobCrash。各按实际执行版本计数 |
| `[m29-live]`、`[m37-live]`、`[m38-live]` | 核查同库收件、提交后断线、完成回执丢失、提交状态未知、失效补偿、GTID 会话与三 Sentinel 切换。注册撤销、其他消息代理换主及旧消费者提交被拒作为专项回归，不扩大本表的支持范围 |
| `[m41-live]` | [分区](../../src/queue/partitions_test.go)的 `queue:TestPartitionProgress` 和 `queue:TestPartitionRelease` 各三轮，覆盖同键与碰撞键互斥、等待取消和异常释放。[故障注入](../../src/queue/redisstream/ack_reply_test.go)的 `queue/redisstream:TestM41LostXACK` 须在普通流与独占流各三轮截断成功回执，重放后同库只入账一次 |
| `[m42-live]` | [既有契约回放](../../scripts/m42-contracts.sh)固定运行时 `df357ce`，复查 `web:TestCancellationAtEntryAndAfterReceived`、`web:TestBindAuthorizationAndCancellation`、`di:TestM15ScopeCancellation`、`kernel:TestM15ScopeHTTP`。另看 `cache:TestCacheRefusedDialRetention` 与[驱动对照](../../scripts/m42-dials.sh)，旧版须复现对象累积，修复版应通过 |
| `[m43-live]` | 按本期候选复核独立部署及原包重建。核对[应用负载](../../scripts/m43-run.py)与[记录复算](../../scripts/m43-report.py)。用[制包演练](../../scripts/m43-package.py)检查两份独立构建的字节、校验和、许可、安装升级回退和篡改拒绝。正式发行仍须独立授权 |

公开契约沿用 [M41 的 1,381 项声明与字段](../m41/api.txt)。检查最终提交的 API 输出，并区分脚本实际检出的源码。应确认固定候选与 `df357ce` 的运行时、模块及上述用例相同。

## 长测证据边界

[构建脚本](../../scripts/m43-build.sh)在[独立应用入口](../../src/fixtures/m42/entry.go.tmpl)基础上增加观测。每版 Go 在 `evidence/<Go 版本>/` 保存两份构建记录、逐请求耗时、每轮采样、运行记录与复算结果。go-redis v9.17.2 仅作对照，候选选用 v9.17.3。固定 16 个分区，热点试验以最大打开和空闲连接数均为 8 的池比较 MySQL 驱动参数插值，应用自行选择该参数。故障期预期拒绝、额外诊断和常在线请求分开统计，业务 ID 要在每个独立账本内核对，不能跨账本去重。对账只涵盖实测的单库边界。

## PHP 验证器的五项已知差异

PHP 参照固定为 [Hyperf 3.2.9](https://github.com/hyperf/hyperf/tree/111f4122bbd2551726df980a01c040e88bdb4d09)。[归档校验](../../scripts/m19-php.sh)使用 SHA-256 `5843010f4ca834ec5c1199319a3a8ad068be8ae77a18d930cf4d8fa625585a33`。入口检查覆盖 108 个包的[声明](../../scripts/m35-audit.py)。[验证器双边断言](../../src/validation/relations_test.go)要求 42 例中 37 例一致，其余 5 例保持下表结果。直接调用验证器与 [Go HTTP 入口](../../src/web/strict_http_test.go)分开核对。

| 例 | 输入和规则 | Go | PHP | 迁移处理 |
| --- | --- | --- | --- | --- |
| 38 | 字符串 "7" 检查 integer | 拒绝 | 接受 | 验证并转换可接受的数字字符串 |
| 39 | 数值 1 检查 boolean | 拒绝 | 接受 | 显式映射允许的布尔输入 |
| 40 | id 为字符串 "1"，x 缺失，RequiredIf 与整数 1 比较 | 接受 | 拒绝 | 先统一条件值与输入值的类型 |
| 41 | x 为 null，y 缺失，Same(y) | 拒绝 | 接受 | 分别处理缺键和显式空值 |
| 42 | x 为两个空格，y 为 a，Same(y) | 拒绝 | 接受 | 明确是否裁剪空白以及可选字段规则 |
