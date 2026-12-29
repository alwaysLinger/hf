---
name: hf-database
description: 仅适用于 Go 框架 HF。设计商品分页和数据库访问层。Implement HF repository queries, cursor pagination and connection budgets. 提交状态不明选 hf-data-recovery。
---

# 仓储、分页与连接池

先读项目规则（如 `AGENTS.md`），按 `go.mod` 区分 HF 框架、随附 `framework` 的应用和固定模块应用。查 `hf list --json`，缺项或旧版用 `hf help` 和本地 `go doc` 核实可用范围。普通 Go 或 PHP 项目无 HF 目标时跳过。

1. 应用注册实际驱动。`database.NewRepository` 默认 MySQL，PostgreSQL、SQLite、SQL Server 用 `database.NewRepositoryFor` 配方言，核实列范围。按所有副本、读写池与部署重叠期分配连接，`database.ConfigurePool` 后观察 `db.Stats()`。
2. `q = q.Where("tenant_id", "=", tenant)` 用映射列与参数。`data.Within` 内只用传入的 tx，勿再向池借连接。`Paginate` 的总数和列表分两次查询，严格一致需同一快照。

按需执行[场景与验收](references/checks.md)。保留已有改动，勿手改生成物或输出秘密。仅用合成数据，外部操作、迁移、消费、推送及发布须核对授权。失败时交代最小复现、已排除项、未测边界和清理结果。
