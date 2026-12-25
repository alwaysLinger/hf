# M37 · 数据库与缓存故障恢复

[阶段索引](../README.md) · [M35 路线](../m35/README.md) · [M36 验收范围](../m36/README.md) · [108 组件矩阵](Hyperf_Go_M37_108组件迁移进度.csv) · [API 快照](api.txt) · [新增接口](api-additions.txt)

基线为 [4389a0e02c9b81a7b59d77d1ec7d2b2291ab208f](https://github.com/hyperf/hyperf-go/commit/4389a0e02c9b81a7b59d77d1ec7d2b2291ab208f)，已核对 [M36 Actions](https://github.com/hyperf/hyperf-go/actions/runs/51752723233) 成功。沿用 108 行顺序和全部历史列，末四列记录本期判定、范围、直接证据和后续动作。直接验证 database、db-connection、database-pgsql、model-cache、cache、redis、async-queue 的指定路径，其余 101 项沿用历史。分类保持完整迁移 0、部分迁移 94、Go 原生替代 10、无需迁移 2、尚未实现 2。

## 故障与恢复

下表记录 Linux/amd64 上三个 Go 版本的本地专项实测。离线用例另用驱动替身控制错误、取消和调用次数。生产代码改动限于带位置的数据库会话和可选的模型缓存读取保护。

| 场景 | 故障注入与可观察结果 | 恢复条件 |
| --- | --- | --- |
| [MySQL GTID 会话](../../src/database/replica_test.go) | 暂停复制后建回主会话，追平后建读副本会话。原实现切主后旧会话仍能读到旧值。现在旧主降为只读后两种会话均报错，旧位置事务回调执行 0 次 | 用新路由和新位置建会话，写入一次，提交钩子一次，连接占用归零 |
| [提交回执丢失](../../src/data/commit_test.go) | 在真实 MySQL 已返回 COMMIT 成功时截断客户端回执。结果 Unknown，业务调用 1 次，钩子 0 次。新连接按订单查得 7，再写一次将变为 14 | 独立订单回滚后查无记录，正常提交后为 7 且钩子 1 次。未知结果交给业务对账，框架不重放 |
| [多 Sentinel](../../src/queue/redisstream/failover_test.go) | 两台 Redis、三个 Sentinel，法定票数 2。确认待处理记录、完成标记和业务计数已复制，在 ACK 前终止旧主，等待自动选举。旧租约续期和确认均被拒绝 | 在新主认领，按同一业务 ID 处理。投递 2 次，执行业务 1 次，计数 1，待处理与流长度都为 0 |
| [MySQL 失效补偿](../../src/modelcache/recovery_test.go) | 关闭删除端 Redis 客户端，读端仍有旧值 0，两次提交后原读取返回 0。启用保护后绕过旧值读到 2，保留两条事件。查询事件表失败则向上传错 | 分批确认两条事件，空重放无副作用。删除撤销旧回填资格，迟到写入失败，新值 3 可重新命中 |
| [PostgreSQL 失效补偿](../../src/labs/dialects/pending_test.go) | 真实 PostgreSQL 与 Redis，注入删除回调失败。含零字节和 0xff 的 BYTEA 键有待办时直接读主库，相邻键仍可命中 | 重放确认 1 次，随后回填并命中新值 |

[数据库手册](../../docs/data/database.md)说明会话检查时机。带位置的非事务操作在发出 SQL 前复核原主 UUID、可写状态、GTID 及所选副本进度。事务在交给业务前用当前事务连接复核一次。探测和后续语句之间仍可发生切换，部署须隔离旧主，连接池应固定目标。普通会话的副本读仍可能落后。

[模型缓存](../../docs/data/cache.md)新增 `WithInvalidations`，返回启用保护的副本。所有相关写入必须同事务登记相同键，并用同一缓存的删除操作补偿。正常缓存读取增加一次主库查询。该检查覆盖探测时已提交的待办，不保证与并发提交跨系统原子化。[队列](../../docs/services/queue.md)的对账依赖已复制且未过期的完成标记，未验证异步复制丢失、脑裂或外部副作用恰好一次。

## 复测与验收

分别使用 Go 1.26.12、1.27.0 和 1.28rc1。CI 用 setup-go 的 `1.28.0-rc.1` 并检查实际版本。主模块最低版本仍为 Go 1.26.0，工作区仍为 1.26.12。历史候选包的两套稳定工具链保持不变。与基线比较覆盖原有 1,370 条声明和字段及 270 项契约，仅新增一条方法。无新增依赖。

[首次运行的 RC1 适配器检查](https://github.com/hyperf/hyperf-go/actions/runs/51756085509/job/160000067612)由 `go vet` 检出[调度器实验](../../src/labs/scheduler/main.go)遗漏标准输入扫描错误。使用隔离 Redis 获取租约后，向进程输入一行 70,000 个 ASCII 字符，修复前进程静默成功。补查 `sc.Err()` 后，三套工具链均非零退出并报告行过长，正常 EOF、检查、续租和释放命令仍成功。以修正提交的完整运行验收。

在完整仓库根目录执行。需要 C 编译器、Python 3、Linux 和本机 Docker。仅使用一次性隔离实例，测试会写入合成数据并操作测试表。按 [CI 的 m37-recovery](../../.github/workflows/ci.yml) 设置回环服务，MySQL 8.4 端口 13306、Redis 8.0 端口 16379、PostgreSQL 17 端口 15432。`replica` 另由非 root 用户启动两个独立 MySQL 8 进程，端口 14306、14307，本地使用 8.4.13 并将 M10_MYSQL_BASE 指向安装目录，Ubuntu CI 使用系统 MySQL。`m37-sentinel.sh` 在禁用外部网络的 Redis 8.0 容器中运行测试和五个进程。

~~~bash
python3 scripts/m37-records.py
bash scripts/m37-recovery.sh core
PGPASSWORD=m9test bash scripts/m37-recovery.sh live
bash scripts/m37-recovery.sh replica
bash scripts/m37-sentinel.sh
bash scripts/check.sh
~~~

矩阵脚本静态核对历史列、7 个组件、11 个测试名和 API 增量。专项须逐名核对通过事件，离线 3 项各三轮、真实服务 6 项各一轮、GTID 切换子用例和多 Sentinel 各一轮。跳过、取消、缺失不计通过。全仓检查另含工作区、核心、适配器、生成应用、归档和本地安装演练。

主线提交附 `[m37-live] [m20-live]`。在同一提交的 Actions 核对三套工具链的常规回归和恢复专项、归档、数据服务、GTID 与 PHP 对照。按需触发的其他历史专项不计本次实测。PHP 参照为 [Hyperf 3.2.9](https://github.com/hyperf/hyperf/tree/111f4122bbd2551726df980a01c040e88bdb4d09)，归档 SHA-256 为 `5843010f4ca834ec5c1199319a3a8ad068be8ae77a18d930cf4d8fa625585a33`。核对 108 个包入口及[验证器对照](../../src/validation/relations_test.go)的 42 个输入，预期 37 个一致，保留数字字符串、数值布尔、条件字段类型、空值和空白字符串五项差异。未在 PHP 侧重建本期故障拓扑，不能据此提高迁移分类或判定稳定版准入。
