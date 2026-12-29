---
name: hf-search
description: 仅适用于 Go 框架 HF。把已提交的商品数据同步到搜索索引。Project committed HF changes with Scout and rebuild Elasticsearch aliases. SQL 提交结果未知选 hf-data-recovery。
---

# 按提交版本维护商品搜索索引

先读项目规则（如 `AGENTS.md`），按 `go.mod` 区分 HF 框架、随附 `framework` 的应用和固定模块应用。查 `hf list --json`，缺项或旧版用 `hf help` 和本地 `go doc` 核实可用范围。普通 Go 或 PHP 项目无 HF 目标时跳过。

1. `elasticsearch.New` 管理索引、Bulk 与查询，逐条核对 Result。`scout.Projector` 以 `scout.Change` 的 ID 和递增 Version 投影，删除和恢复也递增，保留字段 hf_deleted 不给业务使用。
2. 事务内 `projector.AfterCommit(tx, change)` 登记，返回错误需处理。回调失败不会撤销 SQL，跨崩溃恢复另建持久记录。重建从静止且有界的快照写新物理索引，确认别名切换再核对可见内容。

按需执行[场景与验收](references/checks.md)。保留已有改动，勿手改生成物或输出秘密。仅用合成数据，外部操作、迁移、消费、推送及发布须核对授权。失败时交代最小复现、已排除项、未测边界和清理结果。
