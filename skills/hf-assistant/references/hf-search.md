# 按提交版本维护商品搜索索引

把已提交的商品数据同步到搜索索引？SQL 提交结果未知选 [hf-data-recovery](hf-data-recovery.md)。

Project committed HF changes with elasticsearch/projection and rebuild Elasticsearch aliases.

## 实施步骤

1. `elasticsearch.New` 管理索引、Bulk 与查询，逐条核对 Result。`projection.Projector` 以 `projection.Change` 的 ID 和递增 Version 投影，删除和恢复也递增，保留字段 hf_deleted 不给业务使用。
2. 事务内 `projector.AfterCommit(tx, change)` 登记，返回错误需处理。回调失败不会撤销 SQL，跨崩溃恢复另建持久记录。重建从静止且有界的快照写新物理索引，确认别名切换再核对可见内容。

## 核验

在目标版本运行 `go doc github.com/hyperf/hf/elasticsearch/projection.Projector.Rebuild`，确认索引命名、引擎要求与快照边界。

## 场景一 · 事务与乱序

- 前置 隔离 SQL 表及带调用记录的测试 Engine。
- 操作 登记 `projector.AfterCommit` 后先回滚，另一次提交，再用 `projector.Apply` 重投旧版本。
- 预期 回滚不发 Bulk，提交后才发。对旧版本冲突逐项核实，模拟不能证明真实索引顺序。
- 失败与清理 保存失败 ID 和版本，移除测试记录，不重做已提交业务。

## 场景二 · 别名切换

- 前置 获准的临时 Elasticsearch 实例，专用别名指向旧索引，写入已暂停。
- 操作 `projector.Rebuild(ctx, old, next, mapping, changes)` 后核对别名、文档版本、删除标记与 `projector.Search`。
- 预期 查询只见应公开的最新记录，按 ID 比对无缺漏，切换丢回复时先查别名。
- 失败与清理 保留旧索引至验收完成，核准后清理本次索引和别名，恢复测试写入。

## PHP 对照边界

- 部分迁移 · `hyperf/elasticsearch`、`hyperf/scout`
