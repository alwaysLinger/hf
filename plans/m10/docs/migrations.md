# M10-A · PostgreSQL 与 SQLite 迁移

[执行器](../../../src/database/transactional.go) · [跨库集成测试](../../../src/labs/dialects/migration_test.go) · [MySQL 迁移和恢复](../../m8/docs/database.md) · [查询方言](../../m9/docs/query-dialects.md)

## 升级和回退

应用负责打开连接池、选择匹配的驱动和方言，并给迁移设置截止时间。调用时传入**完整有序计划**。升级自动跳过已应用的版本，回退一次只撤销最后一个已应用版本。以下函数接收已打开的 PostgreSQL 或 SQLite 连接池，导入包为 `context`、`database/sql` 和 `github.com/huangdijia/hyperf-go/src/database`。

~~~go
func migrateCatalog(ctx context.Context, pool *sql.DB, dialect database.Dialect, down bool) error {
    db, err := database.New(pool)
    if err != nil {
        return err
    }
    plan := []database.Migration{
        {
            Version: 1,
            Up: "CREATE TABLE catalog (id BIGINT PRIMARY KEY, title TEXT NOT NULL)",
            // 不允许自动删除含业务数据的整张表。
        },
        {
            Version: 2,
            Up: "CREATE INDEX catalog_title_idx ON catalog (title)",
            Down: "DROP INDEX catalog_title_idx",
        },
    }
    if down {
        return db.RollbackFor(ctx, dialect, "catalog_history", plan)
    }
    return db.MigrateFor(ctx, dialect, "catalog_history", plan)
}
~~~

第一次升级同时创建表和索引，原计划再运行一次不会重复建表。第一次回退只删除索引，保留商品行。再次回退遇到版本 1 的空 `Down` 时返回 `database.ErrIrreversible`。删除对象可能丢失数据，回退前仍需备份。

## 不同数据库的提交边界

| 传入的方言 | 并发控制 | 出错后的处理 |
| --- | --- | --- |
| `database.PostgreSQL` | 在 READ COMMITTED 事务中先按历史表名尝试取得事务级咨询锁，首次创建历史表也受保护。同一数据库中同名历史表可能相互等待资源或被拒绝 | 待执行的全部版本和历史写入共用一个事务，任一条 DDL 失败时一起回滚 |
| `database.SQLite` | 使用同一数据库文件。事务中先建历史表或执行零行更新取得写锁，再核对计划。锁竞争可能涉及其他历史表和业务写入 | 同一事务回滚待执行版本和历史写入，保留先前已提交的记录 |
| `database.MySQL` | 沿用 `Migrate` 和 `Rollback`，通过连接级命名锁串行执行 | DDL 可能隐式提交。沿用未完成标记和人工恢复流程 |
| `database.SQLServer` | 当前执行器不支持，调用直接报错 | M9 的查询和模型验证不覆盖该方言的迁移 |

PostgreSQL 探针使用 `lib/pq` 和 `hashtextextended`。事务结束后锁自动释放。SQLite 探针通过 `mattn/go-sqlite3` 连接临时文件，使用两个池连接制造写锁竞争。工作中应按需要设置 SQLite 忙等待时间。若使用纯内存库，`:memory:` 的不同连接通常对应不同数据库，避免使用多连接复测文件锁。两种驱动仅由独立探针引入。

## 计划约束与故障处理

- PostgreSQL、SQLite 的版本号为严格递增的正整数，允许跳号，最大为 `2^63 - 1`。历史表名只接受英文字母、数字和下划线，首字符不能是数字，长度上限分别为 63 和 64。为不同应用分配独立历史表，固定 PostgreSQL 的目标 schema 和 `search_path`。
- 只使用经过审查的应用 SQL。每个方向限一条以 `CREATE TABLE`、`ALTER TABLE`、`DROP TABLE`、`CREATE INDEX`、`CREATE UNIQUE INDEX` 或 `DROP INDEX` 开头的语句，允许结尾一个分号。拒绝内部的分号（含字符串内的分号）、NUL、多语句脚本和显式事务控制。前缀检查无法判断函数和触发器的副作用。不要使用外部输入、修改历史表、调用有外部效果的函数或使用要求在事务之外执行的操作。
- 历史记录保存版本、`Up` 和 `Down` 的联合摘要及状态。用 `errors.Is` 检查 `ErrDrift` 和 `ErrDirty`。前者表示已记录的版本或摘要与计划不一致，后者表示记录未完成。请核对历史、实际结构和备份。即使只调整 SQL 空格也会改变摘要。记录末尾丢失与从未执行难以区分，执行器无法自动发现全部手工改表。
- PostgreSQL 的迁移咨询锁被抢占，或探针使用的 SQLite 驱动在取得写锁时报告常见的锁冲突，返回 `ErrMigrationBusy`。其他驱动或执行阶段的锁错误可能直接返回底层错误。锁竞争时先检查正在运行的任务。提交或回滚结果无法确认时，先重新连接核对历史和目标对象，再决定是否重试。

Hyperf v3.2.9 的 [Migrator](https://github.com/hyperf/hyperf/blob/v3.2.9/src/database/src/Migrations/Migrator.php) 在数据库和迁移类允许时为单个迁移启用事务，支持按步骤或批次回退。这里的 PostgreSQL 和 SQLite 执行器为全部待执行版本使用一个事务，回退相当于单步操作。需把 PHP 迁移改写为各引擎可接受的 DDL，不能复用原 PHP 迁移历史表。可对照 [Hyperf 迁移文档](https://github.com/hyperf/hyperf/blob/v3.2.9/docs/zh-cn/db/migration.md)。

## 复测

从仓库根目录执行。SQLite 使用临时文件。最后一条只在隔离 PostgreSQL 测试实例上执行，连接 `127.0.0.1:15432`，用户 `labadmin`，数据库 `postgres`，可通过 `PGPASSWORD` 提供测试口令。测试会创建、变更并清理带唯一后缀的对象。

~~~bash
GOWORK=off go test -mod=readonly -race -count=1 -v ./src/database -run '^TestTransactionalPlan$'
cd src/labs/dialects
GOWORK=off go test -mod=readonly -race -count=1 -v -run '^Test(Migration|Partial)SQLite$' .
GOWORK=off M9_PG=1 go test -mod=readonly -race -count=1 -v -run '^Test(Migration|Partial)PostgreSQL$' .
~~~

两种引擎使用相同断言，包含首次建表与增量迁移失败、重跑、双连接写锁冲突、取消、版本和摘要漂移、异常状态、回退失败、逐步回退、中文行保留、空历史和不可逆保护。

[迁移与脏字段交叉测试](../../../src/labs/dialects/partial_test.go)在迁移建表后读取模型快照。另一条独立连接先将 `team_id` 改为 84 并提交，原连接随后调用 `UpdateDirty` 只将 `units` 改为 0。数据库和提交后回调都应保留 84。测试还会尝试伪造删除标记和通过旧快照修改已软删除的行，确认两次写入均失败并保留原记录，最后执行迁移回退。这里验证的是两次写入交错提交，同列写入冲突和长事务隔离需按业务另行处理。
