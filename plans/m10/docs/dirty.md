# M10-C · 脏字段与部分更新

[模型接口](../../../src/orm/dirty.go) · [仓储实现](../../../src/database/patch.go) · [实测用例](../../../src/orm/dirty_test.go) · [M9 模型与事件](../../m9/docs/orm.md)

一次读取得到商品标题和所属分组。用户只编辑标题时，另一个请求可能已把商品移到新分组。把旧对象的全部列写回会抹掉分组变更。调用 `Model.UpdateDirty` 时保留最初读到的对象和本次编辑的对象，框架按两者的差异选择写入列。

~~~go
before, err := model.Find(ctx, db, id)
if err != nil {
    return err
}
edited := before
edited.Title = "新标题"
columns, err := model.Dirty(before, edited)
if err != nil {
    return err
}
fmt.Println(columns)
out := data.Within(ctx, db, func(tx *data.Scope) error {
    return model.UpdateDirty(ctx, tx, before, edited)
})
if out.Err != nil {
    return fmt.Errorf("save (%s): %w", out.State, out.Err)
}
return nil
~~~

这里假设模型为值类型，标题映射到 `title`。若标题确有变化，输出为 `[title]`。应用需要自行保留原始快照。对切片、指针、映射或 JSON 中的可变成员，浅拷贝后原地修改可能同时改变两个对象。编辑前应先复制相应内容，或整体替换该字段。再次编辑前应重新读取最新对象。

## 选择接口

| 接口 | 行为 |
| --- | --- |
| `model.Dirty(before, edited)` | 不访问数据库，返回按列名排序的变更列表。主键不一致、涉及软删除状态时返回错误 |
| `model.UpdateDirty(ctx, tx, before, edited)` | 在事务保存点内确认记录可写，运行事件并仅更新变更列。需要删除或恢复时使用 `Delete` 或 `Restore` |
| `model.Update(ctx, tx, value)` | 保持 M9 全列替换行为，写入全部非主键列，包括零值 |
| `repo.Diff(before, edited)` | 按映射的 `Values` 和 SQL 值转换得出非主键列及绑定值，供底层仓储调用。主键由调用者另行传入 |
| `repo.UpdateColumns(ctx, db, id, changes)` | 按映射顺序编译参数化 SQL，拒绝空更新、主键及未映射列。只提供仓储行为，直接调用绕过模型事件、软删除保护和缓存失效 |

`Diff` 比较数据库参数。SQL NULL、零值和空字节数组有区别，时间按同一时刻比较，JSON 按序列化结果比较。转换器和映射函数应稳定且无副作用。已知目标列仍需按业务权限筛选，避免把客户端提供的任意字段直接传给仓储。

## 事件与并发

- 先校验主键和当前行的可见性，使用与 [M9 写入](../../m9/docs/orm.md) 相同的锁及保存点策略。普通保存触发 `saving`，没有变更则直接触发 `saved`，省去 UPDATE 和提交后通知。此路径仍会查询记录。
- 发现变更后触发 `updating`，再次计算差异，允许监听器补充或撤销修改。仍有变更时执行 UPDATE，在同一事务中重新读取合并后的行，触发 `updated` 和 `saved`。监听器否决时回滚到保存点。外层提交成功后才执行 `AfterCommit`。提交结果与失败补偿见[缓存指南](../../m9/docs/pool-cache.md)。
- 对不同列的更新可共同保留。两次编辑修改同一列时按最后写入的值生效。此接口没有版本条件或冲突检测。即使写入值碰巧等于最新数据库值，事件也按编辑快照中的变化决定。SQLite 没有行级更新锁，旧事务切换到写入时可能收到忙错误。

## Hyperf 对照与复测

对照 Hyperf v3.2.9 的 [save 和 performUpdate](https://github.com/hyperf/hyperf/blob/v3.2.9/src/database/src/Model/Model.php) 与 [getDirty](https://github.com/hyperf/hyperf/blob/v3.2.9/src/database/src/Model/Concerns/HasAttributes.php)。[PHP 参考用例](../../../src/orm/testdata/dirty.php) 关闭自动时间戳，先保留一份原始对象，再直接修改分组，依次执行无变更保存与标题变更保存。Go 检查双方的变更列、六个写事件及最终两列的值。差异比较没有模拟 PHP 弱类型转换、自动时间戳或所有自定义属性转换。

仓储单测检查 MySQL、PostgreSQL、SQLite、SQL Server 的生成语句和参数。真实双连接并发及 PHP 对照使用隔离 MySQL。后两条命令会在回环端口 13306 的测试库创建测试表。PHP 对照还需要已准备的 `HYPERF_PHP_HOME`。

~~~bash
GOWORK=off go test -race -count=1 ./src/database ./src/orm -run '^Test(UpdateColumns|Dirty)$'
GOWORK=off M10_LIVE=1 M3_DB_PORT=13306 go test -race -count=1 -v ./src/orm -run '^TestLiveDirty$'
GOWORK=off M10_PHP=1 M3_DB_PORT=13306 go test -race -count=1 -v ./src/orm -run '^TestHyperfDirty$'
~~~
