# 定位读与提交结果对账

数据库断线后能不能重试付款？常规分页选 [hf-database](hf-database.md)。

Reconcile unknown HF commits and verify MySQL GTID read routing.

## 实施步骤

1. 以业务唯一 ID 和金额等不可变字段约束写入。`transaction.Within` 返回 NotStarted、RolledBack、Committed 或 Unknown。确认提交且回调失败只补偿后续动作。未知时禁止自动重写或换键，找包含该次提交的权威主库逐项核实，无法证明则保持待确认。
2. `database.NewRouter` 的连接池各绑定单实例。确认提交后 `router.MySQLPosition(ctx)`，同进程同路由创建 `router.SessionAfterMySQL(ctx, pos)`。切换先隔离旧主，验证新主后重建路由并重新采样，探测与业务 SQL 之间仍有窗口。

保存点建立、回滚或释放失败时，停止使用原事务。新版完整模块和新版随附运行时还会识别 `go-sql-driver/mysql` 执行语句时返回的死锁错误 1213。离线项目先核对 `framework/database/transaction/mysql.go`，包装错误要保留驱动错误链。使用 `mattn/go-sqlite3` 时，可通过同一连接的自动提交状态识别整笔回滚。其他驱动和读取结果时才出现的错误需逐项核实。保留首次错误，后续 `QueryRowContext` 的 `Scan` 返回 `sql.ErrTxDone` 只说明事务已结束。

先在应用内运行 `go doc github.com/hyperf/hf/database/transaction.Within`。升级或回退时配套切换导入和运行时。只安装新版 CLI 不会替换随附运行时。

## 核验

在目标版本运行 `go doc github.com/hyperf/hf/database.Router.SessionAfterMySQL`，检查位置读取接口与会话有效范围。

在隔离库对照局部回滚和整笔回滚。MySQL 1062 或 SQLite `INSERT OR ABORT` 经保存点成功恢复后，外层写入可提交。MySQL 死锁 1213 或 SQLite `INSERT OR ROLLBACK` 使原事务失效后，用独立连接核对没有新增订单和待发消息，提交回调为零。回滚本身返回错误时预期 `transaction.Unknown`，不得自动重放。

## 场景一 · 提交成功后丢回执

- 前置 授权测试 MySQL，唯一操作表和可控故障代理。
- 操作 只丢一次 COMMIT 成功回包，记录 `transaction.Outcome`、回调计数和实际提交次数，再走主库查 ID 与金额。
- 预期 `transaction.Unknown`，未运行提交钩子，账本只有一笔。核实前保持待确认，需投递的后续动作按 ID 补偿。
- 失败与清理 撤销故障并逐项对账，再清除隔离记录，消息重复转 [hf-queue-recovery](hf-queue-recovery.md)。

## 场景二 · 位置与切主

- 前置 GTID 全量复制拓扑，暂停副本重放，提交标记行并取位。
- 操作 定位会话先读该行，再将旧主降级，复用旧 `s.Reader()` 查询并检查 `Scan` 错误。
- 预期 落后时回主，不返回旧值。旧主降级后拒绝业务 SQL，重建路由前先证实新主含目标提交。
- 失败与清理 记录角色与复制进度，恢复复制，丢弃旧会话并关闭测试池。

主线手册 · [单服务支持范围](https://github.com/hyperf/hf-docs/blob/main/core/support.md) · [数据库连接、查询与事务](https://github.com/hyperf/hf-docs/blob/main/data/database.md)
