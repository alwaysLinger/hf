---
name: hf-orm
description: 仅适用于 Go 框架 HF。模型如何只更新变动字段？Track dirty fields, preload relations and soft-delete HF models. 结构版本变更选 hf-migrations。
---

# 模型快照、部分保存与关联

先读项目规则（如 `AGENTS.md`），按 `go.mod` 区分 HF 框架、随附 `framework` 的应用和固定模块应用。查 `hf list --json`，缺项或旧版用 `hf help` 和本地 `go doc` 核实可用范围。普通 Go 或 PHP 项目无 HF 目标时跳过。

1. `hf make model Product products id:uint64,category_id:uint64,title:string,deleted_at:nulltime` 与只读 MySQL 反查 `hf make model --from-db Product products` 在不同副本比较。核对主键、空值和转换，`orm.JSON[T]` 的 SQL NULL 与 JSON null 分开。
2. `orm.New` 配 Key 和完整软删除选项，缺省删除可能物理删行。`Track` 使用独立快照，`Replace` 后按 SQL 列名看 `IsDirty`。事务内保存，On 事件可失败，外部通知放 AfterCommit。关联用 `orm.Batch` 配 `orm.HasMany`。

按需执行[场景与验收](references/checks.md)。保留已有改动，勿手改生成物或输出秘密。仅用合成数据，外部操作、迁移、消费、推送及发布须核对授权。失败时交代最小复现、已排除项、未测边界和清理结果。

主线手册 · [ORM 模型与关联](https://github.com/hyperf/hf-docs/blob/main/data/orm.md)
