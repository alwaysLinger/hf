# M8-C · MySQL 模型、查询与结构迁移

[实现](../../../src/database) · [MySQL 实测用例](../../../src/database/database_test.go) · [事务与保存点](../../../src/data/tx.go)

从 Hyperf 的 [查询构造器](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/docs/zh-cn/db/querybuilder.md)、[模型](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/docs/zh-cn/db/model.md) 和 [迁移器](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/database/src/Migrations/Migrator.php) 迁移单表读写。Go 侧由调用方提供已配置的 `*sql.DB`，模型显式声明字段映射，事务显式传递同一个执行器。构造 `database.New(pool)` 不探测连通性，原有连接池仍由调用方负责关闭。

## 业务代码

以下函数使用 `context`、`database/sql`、`github.com/huangdijia/hyperf-go/src/data` 和 `github.com/huangdijia/hyperf-go/src/database`。预先创建 `items` 表并通过应用容器传入连接池。

~~~go
type Item struct {
    ID    int64
    Label string
}

func save(ctx context.Context, pool *sql.DB, row Item) data.Outcome {
    db, err := database.New(pool)
    if err != nil {
        return data.Outcome{State: data.NotStarted, Err: err}
    }
    repo, err := database.NewRepository(database.Model[Item]{
        Table: "items", Key: "id", Columns: []string{"label"},
        Values: func(v Item) []any { return []any{v.Label} },
        Dest: func(v *Item) []any { return []any{&v.ID, &v.Label} },
    })
    if err != nil {
        return data.Outcome{State: data.NotStarted, Err: err}
    }
    return db.Within(ctx, func(s *data.Scope) error {
        if err := repo.Insert(ctx, s, row.ID, row); err != nil {
            return err
        }
        _, err := repo.Find(ctx, s, row.ID)
        return err
    })
}
~~~

- `Key` 对应一个唯一且非空的主键。`Insert`、`Update` 写入时使用单独传入的主键。`Values` 依照 `Columns` 返回非主键字段，`Dest` 先返回主键指针，再按相同顺序返回其他字段指针。并发共享仓储时，回调也要能安全地并发执行。
- `Find` 未命中返回 `sql.ErrNoRows`。`Update` 写入全部映射字段，包含零值。`Update` 与 `Delete` 返回驱动报告的影响行数。MySQL 默认连接参数下，提交相同值也可能影响零行。
- `List(ctx, s, database.Query{}.WhereIn("id", 1, 2).OrderBy("label", false).Page(20, 0))` 按标签升序取第一页，同名记录再按主键排序。省略 `Page` 默认 100 条，单页范围 1 至 1,000 条。偏移分页期间发生并发修改可能导致跨页重复或遗漏。
- 过滤条件按 AND 组合，列名须出现在模型声明中。支持 `=`、`!=`、`>`、`>=`、`<`、`<=`。`= nil` 与 `!= nil` 对应 SQL 的空值判断。主键和比较参数会先解析指针与 `driver.Valuer`。空指针、空值的 `sql.NullString` 和 `[]byte(nil)` 视为 SQL NULL，不能用作主键。`WhereIn` 沿用 SQL 的 IN 语义，列表中的 NULL 不匹配空值行，空列表始终匹配零行。列名和运算符通过校验后组装，值使用占位符绑定。
- 传入 `*data.Scope` 时列表与单行查询都在当前事务内执行。嵌套操作使用 `s.Nested`，提交后操作用 `s.AfterCommit`。只在回调内单协程使用该对象。遇到 `data.Unknown` 应先核对业务状态。若为 `data.Committed` 且存在错误，检查提交后回调，避免重复写入。

## 版本迁移与恢复

将迁移计划放在应用源码中，部署时单独运行。每个方向提供一条已审核 SQL，保持 MySQL 的多语句选项关闭，使用开启自动提交的专用连接池。迁移方法只接受可信的表名和计划，禁止将请求内容作为 SQL。示例中的 `db` 来自 `database.New`。

~~~go
plan := []database.Migration{
    {
        Version: 1,
        Up: "CREATE TABLE items (id BIGINT PRIMARY KEY, label VARCHAR(96) NOT NULL) ENGINE=InnoDB",
    },
    {
        Version: 2,
        Up: "ALTER TABLE items ADD priority_value INT NULL",
        Down: "ALTER TABLE items DROP COLUMN priority_value",
    },
}
err := db.Migrate(ctx, "shop_history", plan)
~~~

版本为严格递增的正整数。每次传入完整计划。同一个 MySQL 实例内，相同历史表名使用同一个会话锁，最长等待 5 秒。建立连接池时应设置连接和读写超时，调用方通过上下文设置整体期限。不同实例间的协调需由部署方另行处理。

| 情形 | 行为与处理 |
| --- | --- |
| 历史与计划一致 | 跳过已完成的版本，只执行剩余步骤 |
| 计划截断、历史中间缺项、版本不符或任一方向 SQL 改变 | 返回 `ErrDrift`。恢复原计划，通过新的版本继续演进 |
| 锁竞争超时 | 返回 `ErrMigrationBusy`。先确认是否已有部署任务执行 |
| 主动回退 | `db.Rollback(ctx, "shop_history", plan)` 只回退最后一个已应用版本。无记录时直接返回。`Down` 为空时返回 `ErrIrreversible`，保留该版本 |
| DDL 失败或中途退出 | 在 DDL 前持久化 `up` 或 `down` 标记。遇到未完成记录时返回 `ErrDirty`，阻止再次升级和回退 |

迁移器只核对现存记录是否为计划的连续前缀。若历史末尾被意外删除，缺失部分与尚未执行的版本无法区分。升级可能重复执行，回退可能退到更早版本。怀疑记录丢失时，先核对备份、部署日志和实际结构。

MySQL DDL 可能隐式提交。连接中断、最终状态写入或释放锁失败时，请保留原始错误，暂停部署，核对实际表结构、数据备份和迁移历史。确认真实结果后再由维护者修复结构或历史。回退可能丢失数据，仍需在操作前备份。迁移器不自动清除未完成标记，也不从现有表结构生成迁移。

## 复测与边界

只在隔离的 MySQL 空实例上开启实测。测试沿用 `data.Open` 的回环地址和测试库，创建带唯一后缀的表，完成后删除这些表。

~~~bash
GOWORK=off go test -race -count=1 ./src/database
GOWORK=off M8_LIVE=1 M3_DB_PORT=13306 go test -race -count=1 -v ./src/database
~~~

默认用例检查标识符、参数顺序、条件复用、字段映射和历史漂移。实测额外覆盖并发迁移、回退后重应用、主键冲突、零值更新、事务内列表、保存点、不可逆迁移以及上下行失败。当前范围为 MySQL 单表映射和显式事务。关联自动加载、模型事件、软删除、读写分离、复合主键、游标分页、其他 SQL 方言及 PHP 迁移历史导入仍在范围之外。
