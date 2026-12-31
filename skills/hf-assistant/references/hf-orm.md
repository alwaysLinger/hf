# 模型快照、部分保存与关联

模型如何只更新变动字段？结构版本变更选 [hf-migrations](hf-migrations.md)。

Track dirty fields, preload relations and soft-delete HF models.

## 实施步骤

1. `hf make model Product products id:uint64,category_id:uint64,title:string,deleted_at:nulltime` 与只读 MySQL 反查 `hf make model --from-db Product products` 在不同副本比较。核对主键、空值和转换，`orm.JSON[T]` 的 SQL NULL 与 JSON null 分开。
2. `orm.New` 配 Key 和完整软删除选项，缺省删除可能物理删行。`Track` 使用独立快照，`Replace` 后按 SQL 列名看 `IsDirty`。事务内保存，On 事件可失败。可容忍进程退出时遗漏的通知放 AfterCommit。需要重启后补发时，在同一个 MySQL 事务内保存模型和[待发消息](hf-queue.md)。加载关联明细用 `orm.Batch` 配 `orm.HasMany`。
3. 先核对当前依赖是否提供 `orm.WithCount`。分类商品数用 `orm.WithCount(ctx, db, products, q, "category_id", ids)`，只判断有无用 `orm.WithExists`。两者按映射外键分组，沿用模型软删除设置，不触发 `Retrieved`。用 `Where` 或 `WhereIn` 过滤，多租户表显式限定已认证的租户。整数或字符串键在 Go 与数据库中的相等判断须一致。

[仓储](hf-database.md) 的 `UpdateColumnsWhere` 可以在单条 SQL 内检查主键、租户、软删除状态与版本。条件须显式传入。需要模型事件和快照维护时，保留 `UpdateDirty` 并在事务内保护写入条件。

用测试工厂写入隔离库时，在 `transaction.Within` 内调用 `factory.CreateMany(ctx, tx.Nested, rows, model.Create)`。SQL Server 传 `tx.NestedSQLServer`。复合键使用业务写入函数。支持 `factory.RowError` 时，声明 `var row *factory.RowError` 并用 `errors.As(err, &row)` 读取从 1 开始的 `row.Row`，继续解包检查底层原因。

保存点回滚成功时只撤销本批写入和提交钩子，已发生的外部操作无法撤回。保存点管理失败时，即使错误链中还包含重复键错误，也要停止整笔事务并[核对结果](hf-data-recovery.md)。遇到 `Unknown` 或带回调错误的 `Committed` 不要自动重试。

`Create` 必须插入一行。启用回调后，创建和全量更新会在保存点内回读映射列。`On` 的写后参数只在调用期借用，只读使用。外部动作等待 `AfterCommit`，核对回滚、忽略冲突、主键转换与复用输入切片后的事件内容。

示例中的 `transaction` 指 `github.com/hyperf/hf/database/transaction`。检查项目的运行时已包含该包。从旧版升级时同步修改导入、回调类型和运行时，重新生成装配。

## 核验

在目标版本运行 `go doc github.com/hyperf/hf/orm.Options`，查清软删除列、判定、赋值及事件回调契约。

在隔离库准备 50 个分类和同一分类下不同租户、软删除及有效的商品。两种统计各查一次，按原始明细核对每个分类，无匹配时保留键并返回 0 或 false。重复键只计一次，空输入不查库，501 个不同键分两次查。取消或报错时不使用部分结果。

## 场景一 · 零值与部分保存

- 前置 商品标题非空，修改为空并同时更改分类。
- 操作 `edit.SaveExcept` 的回调复制待暂缓的 category_id，提交后回读并检查 `edit.Changes()`。
- 预期 标题保存为空，库中分类未改，当前分类仍脏。零值受业务规则限制时单独报告。
- 失败与清理 检查快照是否共享可变字段，恢复商品记录。

## 场景二 · 回滚与软删除

- 前置 带删除时间及事件计数的隔离模型。
- 操作 令 On 返回错误并传出事务，核实 `edit.Original()`。另成功软删除后对比 `Find`、`WithDeleted().Find` 和关联加载。
- 预期 回滚不推进快照、不通知提交。软删除后普通和关联查询排除该行，历史查询可见。
- 失败与清理 核对是否绕开模型调用仓储，撤销测试事件并恢复数据。

## PHP 对照边界

- 部分迁移 · `hyperf/model-listener`

主线手册 · [ORM 模型与关联](https://github.com/hyperf/hf-docs/blob/main/data/orm.md)
