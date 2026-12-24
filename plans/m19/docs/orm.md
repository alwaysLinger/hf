# M19 · ORM 原始值与变更追踪

编辑已有记录时，`Model.Track` 为当前编辑者保存原始行、待写入行和最近一次手动记录的变更。适合表单回退、保存前校验和判断哪些列曾被修改。原来的 `Model.Dirty`、`Model.UpdateDirty` 保持原有签名与写入行为。只需要一次比较时可以继续直接调用它们。

## 编辑一条记录

下面的 `Article` 含有整数主键、字符串标题和 `orm.JSON[[]int]` 类型的 `Attr`。应用已注册字段映射，从数据库读取了 `before`。克隆函数需复制切片、映射和可变指针指向的内容。只有值字段时直接返回输入即可。

~~~go
edit, err := articles.Track(before, func(a Article) Article {
    a.Attr.Data = slices.Clone(a.Attr.Data)
    return a
})
if err != nil {
    return err
}
next := edit.Current()
next.Title = title
if err := edit.Replace(next); err != nil {
    return err
}
if edit.IsClean("title") {
    return nil
}

out := data.Within(ctx, db, func(tx *data.Scope) error {
    return articles.UpdateDirty(ctx, tx, edit.Original(), edit.Current())
})
if out.State == data.Committed {
    edit.SyncChanges()
    edit.SyncOriginal()
    // edit.WasChanged("title") 为真，edit.IsDirty() 为假。
}
return out.Err
~~~

例子假设写前钩子和数据库都不会改写待提交值。上面记录的是本地编辑。若有保存钩子、触发器或并发修改，应根据保存后回读的记录建立新基线。写入仍遵循 `UpdateDirty` 的列级合并规则，同列冲突由后写入者覆盖。外层事务回滚时保留草稿，结果未知时先核实数据库状态。提交后的回调可能失败，应以 `out.State` 判断是否已提交。

## 与 Hyperf 的对应关系

| Hyperf v3.2.9 | Go | 行为 |
| --- | --- | --- |
| `getRawOriginal`、`getAttributes` | `Original`、`Current` | 返回强类型行的独立副本。调用 `Replace` 才会应用整行修改 |
| `getDirty`、`isDirty`、`isClean` | `Dirty`、`IsDirty`、`IsClean` | 脏值使用 SQL 列名和转换后的驱动值。查询无列名时检查全部，指定多列时命中任一列即可，未知列忽略。改回原值会撤销该列的脏标记 |
| `syncChanges`、`getChanges`、`wasChanged` | `SyncChanges`、`Changes`、`WasChanged` | 记录当前脏值，不推进原始行。无参数记录全部，`SyncChanges("title")` 只记录标题，`SyncChanges([]string{}...)` 清空记录。列值为 SQL NULL 时仍可命中 |
| `syncOriginal` | `SyncOriginal` | 将当前行设为基线，清空脏值，保留上次记录。要模拟一次确有变动的更新，先调用 `SyncChanges` |
| `discardChanges` | `DiscardChanges` | 回到基线，并清空脏值与历史变更。不会回滚数据库事务 |

追踪器属于单次编辑，不能在多个 goroutine 间并发读写。主键变化、已软删除的记录以及直接修改删除状态会被拒绝，`Replace` 失败保留原状态。列值沿用 [Repository.Diff](../../../src/database/patch.go) 的转换与比较规则。未实现动态属性、访问器、PHP 全部类型转换、按列同步原始值或 `save()` 自动同步。无法安全复制的自定义十进制驱动值在 `Replace` 时被拒绝，请先映射为字符串或字节切片。部分列的 `SyncChanges` 仅筛选历史记录，不能限制实际写入列。

## 对照与复测

依据 Hyperf v3.2.9 [模型文档](https://github.com/hyperf/hyperf/blob/v3.2.9/docs/zh-cn/db/model.md#L341-L376)、[HasAttributes](https://github.com/hyperf/hyperf/blob/v3.2.9/src/database/src/Model/Concerns/HasAttributes.php#L483-L657) 和 [Model 更新过程](https://github.com/hyperf/hyperf/blob/v3.2.9/src/database/src/Model/Model.php#L1360-L1414)。[Go 用例](../../../src/orm/tracked_test.go) 通过标准输入将相同的行、编辑步骤和列选择传给[真实 PHP 模型](../../../src/orm/testdata/tracked.php)。16 个连续状态分别比较原始行、当前行、脏值、历史变更，再以 7 组列选择检查 3 个判断，共 336 个布尔结果。覆盖零值、空字符串、SQL NULL、JSON 数组、部分同步、恢复原值和撤销。另测 Go 快照隔离、驱动字节切片和错误处理。

在仓库根目录执行。第二条要求 `HYPERF_PHP_HOME` 为隔离运行时的绝对路径，其中有 `bin/php` 及加载固定版本的 `root/vendor/autoload.php`。这两条命令不连接数据库。[独立 MySQL 测试](../../../src/orm/tracked_live_test.go) 验证外层回滚不推进本地基线，重试更新标题时保留另一写入者修改的父键，提交后显式同步。原有的六次保存事件另由 `bash scripts/m10-check.sh php` 复核。

~~~bash
go test -race -count=1 -v ./src/orm -run '^TestM19Tracking(Isolation)?$'
M19_PHP=1 go test -race -count=1 -v ./src/orm -run '^TestM19TrackingPHP$'
~~~
