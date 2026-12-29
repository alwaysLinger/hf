---
name: hf-data-recovery
description: 仅适用于 Go 框架 HF。数据库断线后能不能重试付款？Reconcile unknown HF commits and verify MySQL GTID read routing. 常规分页选 hf-database。
---

# 定位读与提交结果对账

先读项目规则（如 `AGENTS.md`），按 `go.mod` 区分 HF 框架、随附 `framework` 的应用和固定模块应用。查 `hf list --json`，缺项或旧版用 `hf help` 和本地 `go doc` 核实可用范围。普通 Go 或 PHP 项目无 HF 目标时跳过。

1. 以业务唯一 ID 和金额等不可变字段约束写入。`data.Within` 返回 NotStarted、RolledBack、Committed 或 Unknown。确认提交且回调失败只补偿后续动作。未知时禁止自动重写或换键，找包含该次提交的权威主库逐项核实，无法证明则保持待确认。
2. `database.NewRouter` 的连接池各绑定单实例。确认提交后 `router.MySQLPosition(ctx)`，同进程同路由创建 `router.SessionAfterMySQL(ctx, pos)`。切换先隔离旧主，验证新主后重建路由并重新采样，探测与业务 SQL 之间仍有窗口。

按需执行[场景与验收](references/checks.md)。保留已有改动，勿手改生成物或输出秘密。仅用合成数据，外部操作、迁移、消费、推送及发布须核对授权。失败时交代最小复现、已排除项、未测边界和清理结果。

主线手册 · [单服务支持范围](https://github.com/hyperf/hf-docs/blob/main/core/support.md) · [数据库连接、查询与事务](https://github.com/hyperf/hf-docs/blob/main/data/database.md)
