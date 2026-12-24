# Hyperf → Go　M3 框架迁移评估

2026-12-24　｜　数据访问、事务与缓存　｜　PHP 与 Go 双向实测

## 一、决策

**建议进入 M4 异步任务与进程验证。** M2 生成器已经能装配真实数据库和 Redis 客户端。M3 在 MySQL 8.4.13 和单机 TiDB 8.5.4 上跑通订单写入、提交后事件、缓存失效及失败补发。两端可以交替发起同一请求，接手对方未完成的失效操作。

**暂缓直接切换存量应用。** 主要风险集中在迁移文件丢失时间精度、回滚后的失效队列、批量写绕过模型事件、会话状态复用和旧数据格式。继续推进时优先固化事务与数据库协议。ORM、Session 和缓存组件仍需分项适配。

| 本轮证据 | 组件数 | 对应包，省略 hyperf/ |
| --- | ---: | --- |
| 进入订单主链 | 4 | database、db-connection、cache、redis |
| 独立实测指定能力 | 9 | db、database-sqlite、database-pgsql、migration-generator、model-cache、model-listener、paginator、session、snowflake |
| 仅验证语法及模拟驱动返回 | 1 | database-sqlserver |

上述分类描述验证深度。14 个组件均有记录，不能据此认定完整 API、默认配置或 PHP 插件已经兼容。工时、采用意愿和长期维护数据继续排除在评估范围外。

## 二、先看最容易重复写入的场景

用户提交订单后，连接可能在返回结果前中断。仅凭 HTTP 失败无法判断数据库里有没有订单。本轮让订单和待处理事件共用一笔事务，以全局唯一的订单号为主键，通过独立查询核对订单、事件和 Redis 键。

| 场景 | 接口结果 | 数据库与 Redis | 重试策略 |
| --- | --- | --- | --- |
| 首次提交 | 201 committed | 一笔订单，一条事件已处理，旧缓存删除 | 直接返回已提交结果 |
| 提交前注入失败 | 409 rolled_back | 两表无新增，旧缓存保留 | 同号重新提交后取得 201 |
| 提交后、删除前注入失败 | 202 pending | 订单已存在，事件待处理，旧缓存仍在 | 同号同内容重放取得 200，补做失效 |
| 同号同内容 | 200 replayed | 只保留首笔订单与一条事件 | 对象键顺序变化仍能识别 |
| 同号不同金额、备注或对象类型 | 409 conflict | 原订单保持不变 | 拒绝覆盖，核对业务请求 |
| 驱动提交成功后返回人为错误 | Go 事务结果 unknown | 独立连接读到订单，回调未执行，事件待处理 | 恢复命令处理 1 条后确认已完成 |

前五行使用真实 HTTP 请求，响应码是本轮选定的示例协议。最后一行在 Go 驱动包装层注入错误，确实向数据库提交了事务，尚未模拟网络设备断链。原型在无法确认提交时保留未知状态，避免直接重放写操作。

在每个数据库上分别完成两次跨语言恢复。PHP 返回 202 后由 Go 重放，Go 返回 202 后也由 PHP 重放。两个方向最终都是一笔订单、一条已处理事件、旧缓存不存在。另做 12 个 Go 并发请求争用同一个订单号，得到 1 次 201 和 11 次 200。停止服务后，通过独立进程连续执行两次 `drain`，处理数为 1、0。

### 为什么暂时只承诺可重试

`m3_outbox` 与订单同事务写入，成功提交后执行 Redis DEL，然后标记已处理。Go 端通过行锁串行处理同一条事件。若进程在 DEL 成功、更新标记前退出，仍可能再次执行 DEL。本例依赖删除操作本身可重复。短信、扣款和消息发布需要独立的消费去重与结果核对。

样例只支持一笔订单一条事件。生产业务通常还需要订单版本、事件类型、唯一事件号、重试时间和失败处置。当前恢复命令一次最多处理 100 条，遇到错误即停止。样例的 202 表示允许短时读取旧值，业务若要求写后立即读到新值，需要增加绕过缓存或版本检查。

## 三、主链实测

PHP 端实际运行 Hyperf HTTP Server、路由、依赖注入、模型、事务事件和 Redis 客户端，底座使用 Swoole 协程服务器。Go 端使用 M2 的装配、方法切面和事件生成，在 `POST /orders` 进入策略校验与审计，再交给 `database/sql`、提交回调和缓存监听器。生成清单含 8 个声明与 3 个构造器。

| 对照项 | MySQL 8.4.13 | TiDB 8.5.4 | 核对内容 |
| --- | ---: | ---: | --- |
| 双向读写 | 12/12 | 12/12 | 每方向 6 组。NULL、空字符串、中文、精确小数、微秒时间、大 ID、JSON 类型 |
| 事务 | 5/5 | 5/5 | 提交、回滚、内层回滚、外层回滚、提交回调抛错。每组都由另一端回读 |
| 查询与关联 | 6/6 | 6/6 | SQL、参数顺序、总数、页内结果、空页和一对多子项顺序 |
| HTTP 请求 | 10/10 | 10/10 | 一组含 PHP、Go 各一次请求。比较业务状态、码值和最终数据，保留差异化轨迹 |
| 跨语言故障接手 | 2/2 | 2/2 | 双向重放，核查事件与缓存 |
| Go SQL 连接池 | 8/8 | 8/8 | 包含未防护的对照场景，检测到残留才符合该项预期 |

以上是每个引擎的独立样例数。Go 1.26.12 与 1.27.0 均实时运行 PHP 对照，重复执行不累计。TiDB 为单进程 unistore，没有覆盖 PD、TiKV、多节点一致性或故障转移。HTTP 未进行所有头字段、吞吐或延迟比较。Go 查询构造器只实现本轮租户条件和分页子集，不能代替通用 ORM。

主模块的 `go vet`、`go test -race -count=2`、`hf check` 和带服务的集成测试均通过。M2 的 64 组 HTTP 回归使用既有 PHP 存档重跑，仍有 2 项已知差异，新增差异 0。M3 的显式请求契约和提交后事件只处理当前订单路径，没有改变 M2 通用 `RequestHandled` 的默认行为。

## 四、六项需要落实的兼容决策

### 1. 迁移文件要做结构和数据回读

真实执行 Hyperf MigrationGenerator 从 `m3_orders` 反向生成的迁移。测试仅改写新建表名，在隔离库运行 `up`。原表定义 `DATETIME(6)`，PHP 生成的 `dateTime` 未带精度。Go 对照采用同引擎的 `SHOW CREATE TABLE`，只替换实验表名。

| 来源 | 日期时间精度 | 写入 12:00:00.123456 后读回 |
| --- | ---: | --- |
| 原始表 | 6 位 | 双向读写场景保留微秒 |
| Hyperf 样例生成表 | 0 位 | 12:00:00.000000 |
| Go 复制原生建表语句 | 6 位 | 12:00:00.123456 |

两库均出现上表差异。MySQL 的生成表还从 `utf8mb4_bin` 变为 `utf8mb4_0900_ai_ci`，需要核对字符串比较和索引语义。Go 方案只验证同引擎固定表的原生复制，未实现跨方言迁移生成器。后续迁移检查应覆盖列类型、精度、可空性、默认值、排序规则和索引顺序。

### 2. 内层提交尚未确定业务结果

PHP 实测在嵌套成功、外层撤销时，先触发 `TransactionCommitted@1`，再触发 `TransactionRolledBack@0`。模型保存事件也会早于外层物理提交。Go 的嵌套层使用保存点，回滚时丢弃在该层新增的回调，外层提交成功后再执行保留下来的回调。内外均成功时两个回调按登记顺序执行。

对重要事件，建议与数据库写入同事务保存待处理记录。仅监听 `TransactionCommitted` 时还需判断层级为 0。主链没有验证死锁重试、跨连接分布式事务或完整声明式注解迁移。

### 3. 回滚清理与批量更新需要分别处理

专项加载固定版本 `model-cache` 的两类删除监听器和实际失效队列，只把模型的删除方法改成可记录的 Redis 操作。在同一个协程中连续执行以下步骤，未加载完整缓存读取管理器。

| 观察时点 | 数据版本 | PHP 旧键 | Go 旧键 |
| --- | ---: | --- | --- |
| 事务内更新 | 2 | 保留 | 保留 |
| 外层回滚后 | 1 | 保留 | 保留 |
| 下一笔无关事务提交，检查先前回滚的对象 | 1 | 删除 | 保留 |
| 下一笔真正提交的对象 | 2 | 删除 | 删除 |
| 内层回滚，外层提交 | 1 | 删除 | 保留 |
| 直接批量更新 | 2 | 保留 | 保留 |

前两处差异表现为 PHP 额外删除仍有效的缓存。Go 有意改为只清除已提交变更的键。最后一行的风险更大，数据已变更，旧缓存仍可命中。独立模型监听测试也确认批量更新影响了一行，但没有触发逐行监听。建议在批量写入入口登记受影响的键，并验证旧读并发回填时的竞态。

### 4. 连接归还与租户隔离要分开检查

两库均复现同一个连接被下一协程借出时，未提交事务已回滚，租户变量仍为 `alice`。Go 原生借还也保留了该值。`WithTenant` 在专用连接上显式设置、清空一个变量，清理失败时淘汰连接。补测 24 个并发调用者共用 2 条连接，以及等待取消、执行中取消和空闲坏连接替换。

Redis 的 `SELECT 1` 也会跨借用残留。按数据库固定连接池能避免该样例的串库问题。Go Redis 8 组检查还观察到，TxPipeline 中某条命令在执行阶段报 WRONGTYPE 时，前后两条合法写入仍然生效。需要逐条处理命令结果。

### 5. JSON、Session 和 ID 使用明确的数据格式

- 同一 Redis 上 14 组双向读取，12 组解码结果一致，另外 2 组为两个方向的空对象。原始内容均为 `{}`，Hyperf 默认 JsonPacker 读成 `[]`。样例显式启用 ObjectJsonPacker 后，空对象、空列表和嵌套类型共 6 组均一致。该策略返回 PHP 对象，依赖关联数组的调用点需要单独处理。
- 原生 PHP 会话样本为 160 字节的 PHP 序列化数组，Go JSON 解析失败。专项另设具备版本号的 JSON 字段集合，双向互读通过。连续三次请求验证临时字段和续期，并发保存复现后写覆盖先写。没有直接迁移登录 Cookie、锁或完整会话。
- Snowflake 固定节点 8 组编码、7 项时钟检查通过。JavaScript 把数值 `994482900689694757` 转为 `994482900689694700`，字符串传输保留原值。服务间约定十进制字符串，PHP 与 Go 并行发号时还需分配独立节点。时钟冻结时 Go 样例采用有限等待，分布式节点租约与跨机唯一性待验证。

### 6. 方言能力按驱动和真实执行范围分级

| 专项 | 结果 | 限制 |
| --- | --- | --- |
| 轻量 DB | MySQL 上 8 个字段及 2 个方向跨读一致 | 使用独立 hyperf/db 客户端。未测断线写重试 |
| 分页与模型监听 | 5 组页码、空页、注册去重和新增更新顺序一致 | 限 MySQL，直接收集指定属性，未测游标及全仓扫描 |
| PostgreSQL 17.12 | 14 项一致，含 RETURNING、跨日时区、读已提交、保存点、序列和双向读取 | 独立实例，未接订单主链 |
| SQLite | 9 项一致，含内存库隔离、DDL 回滚、文件锁和双向读取 | PHP 使用 3.43.2，Go 使用 3.50.4。显式 mode=rw 避免创建缺失文件 |
| SQL Server | 5 组查询和 2 组插入的 SQL、参数及处理路径一致 | 无真实 SQL Server，标识列返回值由模拟驱动提供 |

## 五、M4 进入条件与优先顺序

建议先把 `m3_outbox` 接入可恢复的消费者。原计划 M4 包含异步队列、进程、定时任务等 10 个组件。首轮以能定位重复、遗漏和乱序为准。

1. 固定事件号、订单号、版本、序列化协议和幂等键。覆盖 PHP 生产 Go 消费、Go 生产 PHP 消费。
2. 在落库后发布前、发布后标记前、消费后确认前分别终止进程，重启后核对数据库、消息与 Redis 最终状态。当前的驱动故障注入不能替代这些验证。
3. 验证单条失败不堵塞后续任务、重试上限、死信、积压恢复和 SIGTERM 停止接单。随后扩展真实消息中间件与多实例并发。

## 六、来源与复测

- [Hyperf 固定提交](https://github.com/hyperf/hyperf/tree/111f4122bbd2551726df980a01c040e88bdb4d09) 对应 v3.2.9。执行端 PHP 8.4.27、Swoole 6.3.2、phpredis 6.2.0、Redis 8.0.2。`fixtures/sources.csv` 记录 14 个组件下 367 个源码文件的摘要和 15 份在线文档的逐字节核对结果。文档沿用 3.1 路径，所选正文均与固定源码树相同。
- 官方文档涵盖[数据库](https://hyperf.wiki/3.1/#/zh-cn/db/quick-start)、[查询构造器](https://hyperf.wiki/3.1/#/zh-cn/db/querybuilder)、[迁移](https://hyperf.wiki/3.1/#/zh-cn/db/migration)、[模型缓存](https://hyperf.wiki/3.1/#/zh-cn/db/model-cache)、[缓存](https://hyperf.wiki/3.1/#/zh-cn/cache)、[Redis](https://hyperf.wiki/3.1/#/zh-cn/redis)、[会话](https://hyperf.wiki/3.1/#/zh-cn/session)、[Snowflake](https://hyperf.wiki/3.1/#/zh-cn/snowflake)。
- 核心源码包括 [ManagesTransactions](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/database/src/Concerns/ManagesTransactions.php)、[DeleteCacheInTransactionListener](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/model-cache/src/Listener/DeleteCacheInTransactionListener.php)、[InvalidCacheManager](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/model-cache/src/InvalidCacheManager.php)、[CreateMigrationVisitor](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/migration-generator/src/CreateMigrationVisitor.php) 与 [JsonPacker](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/codec/src/Packer/JsonPacker.php)。
- 复核事务与缓存协议可参阅 [Go 事务](https://go.dev/doc/database/execute-transactions)、[MySQL 保存点](https://dev.mysql.com/doc/refman/8.4/en/savepoint.html)、[Redis TTL](https://redis.io/docs/latest/commands/ttl/)。
- 从源码包根目录的 `README.md` 开始。`python3 verify/recorded.py` 复核包内记录。完整的现场重跑命令为 `bash verify/all.sh 新结果目录`，需先按说明准备隔离环境。主链原始证据在 `evidence/primary` 和 `evidence/go127`，其他组件证据按专项分目录保存。
