# M9-C/D · 查询构造与 SQL 方言

[仓储实现](../../../src/database/database.go) · [查询编译](../../../src/database/query.go) · [方言](../../../src/database/dialect.go) · [数据库探针](../../../src/labs/dialects/dialects_test.go) · [M8 单表映射](../../m8/docs/database.md)

## 选择方言

`database.NewRepository(model)` 保留 M8 的 MySQL 默认行为。`database.NewRepositoryFor(dialect, model)` 在校验映射后生成插入、按主键查找、更新和删除语句。每次查询显式传入连接池或事务，调用方负责引入匹配的驱动。切换方言不会转换已有表、类型、连接参数和迁移历史。

| 常量 | 标识符 | 第一个参数 | 分页绑定顺序 | 事务内 FindForUpdate |
| --- | --- | --- | --- | --- |
| `database.MySQL` | 反引号 | `?` | limit、offset | `FOR UPDATE` |
| `database.SQLite` | 双引号 | `?` | limit、offset | 明确返回不支持行锁的错误 |
| `database.PostgreSQL` | 双引号 | `$1` | limit、offset | `FOR UPDATE` |
| `database.SQLServer` | 方括号 | `@p1` | offset、limit | `WITH (UPDLOCK)` |

SQL Server 使用有序的 `OFFSET … ROWS FETCH NEXT … ROWS ONLY`，需支持该语法的引擎和兼容模式。SQL 生成用例和真实引擎的实测结果分开记录。驱动返回的受影响行数、聚合的数值精度、排序规则、空值顺序和事务隔离仍由引擎决定。M8 的 DDL 迁移器只使用 MySQL，跨方言用例使用 `*sql.Tx` 验证事务。

## 按团队筛选、分页和求和

下例沿用探针中的两组映射，假设表名分别为 `items` 和 `teams`。商品含 `id`、`team_id`、`units`，团队含 `id`、`label`。将 `tx` 设置为同一事务，选择满足业务一致性要求的隔离级别。

~~~go
members := database.Query{}.Where("label", "=", label)
q := database.Query{}.
    Join(teams.Source(), "team_id", "id").
    Where("units", ">", 8).
    WhereInQuery("team_id", teams.Source(), "id", members).
    Where("teams.id", "=", 1).
    OrderBy("units", false).
    Page(2, 1)

page, total, err := items.Paginate(ctx, tx, q)
if err != nil {
    return err
}
var sum sql.NullInt64
if err := items.Aggregate(ctx, tx, q, "SUM", "units", &sum); err != nil {
    return err
}
fmt.Println(page, total, sum)
~~~

[集成探针](../../../src/labs/dialects/dialects_test.go) 以 5 行商品覆盖匹配、无关联团队及不同团队。断言筛选后共 3 行，跳过第一行后得到商品 2 和 3，全部匹配行合计 41。查找未关联商品时可以使用 `LeftJoin(teams.Source(), "team_id", "id").Where("teams.id", "=", nil)`。

- `Join` 与 `LeftJoin` 使用等值连接。左列可以来自此前加入的表，右列传目标映射中的单个列名。未限定的列都归主表。结果仅投影主表字段。连接产生多行时保留重复主表记录，计数也按连接结果计算。
- `WhereInQuery` 只接受同方言来源、单列投影和独立查询作用域。子查询不附加默认分页，禁止显式分页、排序和引用外层字段，最多嵌套 8 层。内外层参数按出现顺序统一编号。
- `Page(limit, offset)` 使用从 0 开始的偏移，默认 100 行，单页上限 1000。排序在指定列后补主表及关联表主键作为并列时的排序依据。单次 `Paginate` 先计数后查页，两次查询共用一套已解析的筛选参数。并发写入下仅使用同一连接池并不能保证两次读取同一快照。
- `Count` 计算所有匹配行。`Aggregate` 接受 SUM、COUNT、AVG、MIN、MAX，忽略外层排序和分页。只有 COUNT 允许星号。聚合空集可能产生 SQL NULL，应选择相应的可空目标类型。
- `SelectSQL` 返回带占位符的 SQL 和参数，便于调试。值不拼接进 SQL。列名、排序列、连接和聚合都受映射约束。只允许字母或下划线开头的 ASCII 标识符，其余字符限字母、数字和下划线。最长 64 字符，PostgreSQL 为 63。不要把整个参数列表直接记入生产日志。

## 迁移边界和复查

固定上游的[查询构造器](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/database/src/Query/Builder.php)和[查询文档](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/docs/zh-cn/db/querybuilder.md)用于确认操作语义。此处支持条件合取、内连接和左连接、单列 IN 子查询、标量聚合和偏移分页。表别名、自连接、跨 schema、复合键、分组聚合、相关子查询、游标分页、任意 SQL 表达式与自动主键回填均未覆盖。锁定读取应由调用方传入已开启的事务，避免自动提交提前释放锁。

在仓库根目录运行下列命令。第二条会在隔离 MySQL 测试库创建临时命名的普通表并在用例结束时删除，仅对预先准备的空实验实例执行。

~~~bash
GOWORK=off go test -race -count=1 ./src/database -run '^Test(DialectSQL|InvalidDialectQuery)$'
GOWORK=off M9_LIVE=1 M3_DB_PORT=13306 go test -race -count=1 -v ./src/database -run '^TestLiveDialectQuery$'
~~~
