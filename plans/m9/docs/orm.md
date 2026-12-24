# M9-A / B · 模型生命周期与关联预加载

[模型](../../../src/orm/model.go) · [属性转换](../../../src/orm/json.go) · [关联](../../../src/orm/relations.go) · [生成模型](cli.md) · [真实服务用例](../../../src/orm/live_test.go)

## 模型映射

先按 [M8 的显式映射](../../m8/docs/database.md) 定义仓储。以下示例将软删除列映射到可空时间，将 JSON 列绑定为字符串切片。数据库应包含 `id BIGINT PRIMARY KEY`、`owner_id BIGINT NOT NULL`、`tags JSON`、`deleted_at DATETIME(6) NULL`。MySQL 驱动需开启 `parseTime` 并采用与应用一致的时区。

~~~go
type Item struct {
    ID, OwnerID int64
    Tags        orm.JSON[[]string]
    Removed     sql.NullTime
}

func Items() (orm.Model[Item, int64], error) {
    repo, err := database.NewRepository(database.Model[Item]{
        Table: "items", Key: "id", Columns: []string{"owner_id", "tags", "deleted_at"},
        Values: func(v Item) []any { return []any{v.OwnerID, v.Tags, v.Removed} },
        Dest: func(v *Item) []any { return []any{&v.ID, &v.OwnerID, &v.Tags, &v.Removed} },
    })
    if err != nil {
        return orm.Model[Item, int64]{}, err
    }
    return orm.New(repo, orm.Options[Item, int64]{
        Key: func(v Item) int64 { return v.ID },
        DeletedAt: "deleted_at",
        Deleted: func(v Item) bool { return v.Removed.Valid },
        Mark: func(v *Item, at *time.Time) {
            v.Removed = sql.NullTime{}
            if at != nil {
                v.Removed = sql.NullTime{Time: *at, Valid: true}
            }
        },
    })
}
~~~

`orm.JSON[T]` 使用 `sql.Scanner` 和 `driver.Valuer`。SQL NULL 对应 `Valid=false`。SQL 中存放的 JSON 文档 null 对应 `Valid=true`，需要表达 null 时请选用指针或切片等可空类型。解码遵循 [serializer](../../m8/docs/foundation.md) 约定，失败会清空旧值。其他类型可按同一标准接口实现转换。

## 写入和事件

~~~go
func create(ctx context.Context, db *sql.DB, model orm.Model[Item, int64]) data.Outcome {
    return data.Within(ctx, db, func(tx *data.Scope) error {
        item := Item{ID: 42, OwnerID: 7, Tags: orm.JSON[[]string]{
            Valid: true, Data: []string{"sale"},
        }}
        return model.Create(ctx, tx, item)
    })
}
~~~

`Options.On` 签名为 `func(context.Context, orm.Event, *Item) error`。模型只在同步调用期间传递指针。可在写入前规范化属性，禁止修改主键或绕过删除状态。回调返回错误时，单次写入回滚到内部保存点。向外返回该错误可回滚整个事务。读事件错误使整次读取失败。

| 操作 | 同步事件顺序 | 成功提交后回调参数 |
| --- | --- | --- |
| Create | saving → creating → created → saved | Created |
| Update | saving → updating → updated → saved | Updated |
| Delete | deleting → deleted | Deleted |
| Restore | restoring → saving → updating → updated → saved → restored | Restored |
| Find / List | 每条可见记录触发 retrieved | 无 |

`Options.AfterCommit` 签名为 `func(context.Context, orm.Event, Item) error`。它跟随最外层事务，在 SQL 提交成功后调用。事务或保存点回滚会撤销对应的回调。[事务实现](../../../src/data/tx.go) 按登记顺序执行全部回调，共用 3 秒的上下文预算。单项失败或 panic 会保留为错误并继续调用下一项。回调本身需响应取消。若 `Outcome.State == data.Committed` 且有错误，数据库已提交，应处理失效通知等后续工作，避免重放写入。提交状态未知时应核对数据库。回调不提供进程崩溃后的可靠投递保障。需要可靠投递时可用[事务发件箱](../../m4-b/docs/README.md)。

模型值按 Go 的浅复制传递，切片、映射、指针字段共享底层数据。写入后到提交回调结束前应视作只读。共享模型的回调和键选择器需能安全并发执行。

- 同时配置 `DeletedAt`、`Deleted` 和 `Mark` 可开启软删除。`DeletedAt` 必须指向已映射的非主键列。删除时写 UTC 时间，恢复时清空。省略全部三项时 Delete 会物理删除，Restore 报错。
- `Find` 对隐藏行返回 `sql.ErrNoRows`，`List` 在分页前过滤删除列。需要查看已删除行可用 `model.WithDeleted()`，原模型不变。直接调用底层仓储或对其他表执行 JOIN 不自动套用模型过滤。
- 删除与恢复基于事务中读到的模型写回。普通 Update 使用调用方提供的全量非主键字段，包含零值。它不提供版本号乐观锁。相同字段值的显式 Update 仍走事件链，这与上游脏字段判断有差异。

### 写入时的方言选择

`orm.New` 沿用仓储方言。每次更新、删除和恢复都在当前事务内先读原行。内部保存点操作失败会使外层事务回滚，即使调用方已处理该错误。

| 仓储方言 | 写前读取 | 内部保存点 |
| --- | --- | --- |
| MySQL、PostgreSQL | `FindForUpdate` 使用 `FOR UPDATE` | `Scope.Nested`，操作结束时释放保存点 |
| SQLite | `Find` 读取事务快照。升级为写事务失败时向调用方返回驱动错误，例如 `SQLITE_BUSY` | `Scope.Nested`，无行级读锁 |
| SQL Server | `FindForUpdate` 使用 `WITH (UPDLOCK)` | `Scope.NestedSQLServer`，用 `SAVE TRANSACTION` 和 `ROLLBACK TRANSACTION` 操作命名保存点，随外层事务结束，不发送 RELEASE |

[方言集成用例](../../../src/labs/dialects/dialects_test.go) 已在 MySQL、SQLite、PostgreSQL 和 [SQL Server 2022](https://github.com/huangdijia/hyperf-go/actions/runs/51477626709/job/159082106853) 验证写后否决回滚、软删除、恢复和提交后事件。手工嵌套 SQL Server 本地事务时也需显式调用 `NestedSQLServer`。其他查询与驱动约束见[查询指南](query-dialects.md)。

## 批量加载关系

以下示例假定 `items` 是上述模型，`profiles` 是带 OwnerID 的资料仓储，`links` 是具有 OwnerID 和 ItemID 的中间表仓储。一次传入多个父键，结果以父键索引。需要一致视图时，把三个加载器中的 db 替换为同一事务的 tx，并选用合适的隔离级别。

~~~go
ids := []int64{7, 8, 9}
one, err := orm.HasOne(ctx, ids, orm.Batch[int64](db, profiles, "owner_id"),
    func(v Profile) int64 { return v.OwnerID })
if err != nil {
    return err
}
many, err := orm.HasMany(ctx, ids, orm.Batch[int64](db, items, "owner_id"),
    func(v Item) int64 { return v.OwnerID })
if err != nil {
    return err
}
shared, err := orm.ManyToMany(ctx, ids,
    orm.Batch[int64](db, links, "owner_id"),
    func(v Link) (int64, int64) { return v.OwnerID, v.ItemID },
    orm.Batch[int64](db, items, "id"),
    func(v Item) int64 { return v.ID })
if err != nil {
    return err
}
fmt.Println(one[7], many[7], shared[7])
~~~

- HasOne 对缺失关联省略键，重复匹配返回 `orm.ErrCardinality`。HasMany 和 ManyToMany 对没有匹配的父键返回空切片。
- 批量加载前按首次出现顺序去重。ManyToMany 先读取中间表，再批量获取去重的目标键，保留中间表顺序与重复关系，跳过不存在或不可见的目标。建议通过数据库唯一约束禁止重复关系。
- 每批最多 500 个键，每页 500 行，整页时继续查询，避免高扇出关联被默认分页截断。空键集合不查询。多个批次及多页会增加查询数。结果全部装入内存，调用方仍需限制父记录规模。
- 当前支持显式预加载。懒加载代理、多态关联、关联写入、级联删除和自动脏字段跟踪留待后续验证。

## 复测与参考

[PHP 程序](../../../src/orm/testdata/reference.php) 在临时表上执行 Hyperf 创建、更新、软删除、恢复，采集 16 个写事件和默认可见性。Go 侧用同一业务输入逐项核对。对照未包括启动事件、回滚回调和跨进程观察者。Go 专项用例另测保存点、提交后失败、JSON 属性和关联查询数。

仅在[隔离 MySQL 实例](../../m4/docs/infra/README.md)中运行后两条命令。PHP 侧使用[固定的安装器](../../../src/archive/m2/verify/php-runtime/setup.sh)，HYPERF_PHP_HOME 指向准备好的运行目录。

~~~bash
GOWORK=off go test -race -count=1 ./src/orm
GOWORK=off M9_LIVE=1 M3_DB_PORT=13306 go test -race -count=1 -v ./src/orm -run '^TestLiveORM$'
GOWORK=off M9_PHP=1 M3_DB_PORT=13306 go test -race -count=1 -v ./src/orm -run '^TestHyperfModel$'
~~~

参考 Hyperf [模型事件](https://github.com/hyperf/hyperf/blob/v3.2.9/src/database/src/Model/Concerns/HasEvents.php)、[软删除](https://github.com/hyperf/hyperf/blob/v3.2.9/src/database/src/Model/SoftDeletes.php)、[模型关联文档](https://github.com/hyperf/hyperf/blob/v3.2.9/docs/zh-cn/db/relationship.md) 与 [M3 监听器复测](../../../src/archive/m3/ormcheck)。
