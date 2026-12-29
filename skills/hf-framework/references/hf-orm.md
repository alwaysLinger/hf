# 模型快照、部分保存与关联

模型如何只更新变动字段？结构版本变更选 [hf-migrations](hf-migrations.md)。

Track dirty fields, preload relations and soft-delete HF models.

## 实施步骤

1. `hf make model Product products id:uint64,category_id:uint64,title:string,deleted_at:nulltime` 与只读 MySQL 反查 `hf make model --from-db Product products` 在不同副本比较。核对主键、空值和转换，`orm.JSON[T]` 的 SQL NULL 与 JSON null 分开。
2. `orm.New` 配 Key 和完整软删除选项，缺省删除可能物理删行。`Track` 使用独立快照，`Replace` 后按 SQL 列名看 `IsDirty`。事务内保存，On 事件可失败，外部通知放 AfterCommit。关联用 `orm.Batch` 配 `orm.HasMany`。

## 核验

在目标版本运行 `go doc github.com/hyperf/hf/orm.Options`，查清软删除列、判定、赋值及事件回调契约。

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
