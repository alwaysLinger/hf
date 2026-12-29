---
name: hf-config-center
description: 仅适用于 Go 框架 HF。多实例如何更新远端配置？Refresh HF Apollo, etcd, Nacos or ZooKeeper snapshots and roll back safely. 本地环境覆盖选 hf-config。
---

# 配置快照刷新与本地回退

先读项目规则（如 `AGENTS.md`），按 `go.mod` 区分 HF 框架、随附 `framework` 的应用和固定模块应用。查 `hf list --json`，缺项或旧版用 `hf help` 和本地 `go doc` 核实可用范围。普通 Go 或 PHP 项目无 HF 目标时跳过。

1. 查 `go doc github.com/hyperf/hf/src/configcenter`。Apollo 核对 AppID、Cluster、Namespace，Etcd 核对 Key，Nacos 核对 DataID、Group、Tenant，ZooKeeper 需提供 Get 和 Path。阿里云 ACM 专用驱动尚未实现。
2. `configcenter.NewWithHistory(source, apply, 4)` 在 apply 内先完整校验，再原子换入只读配置。每实例独立保存历史，记录版本和刷新错误。`Rollback` 校验当前版本后本地固定，`Resume` 再取源，重启会丢失本地固定状态。

按需执行[场景与验收](references/checks.md)。保留已有改动，勿手改生成物或输出秘密。仅用合成数据，外部操作、迁移、消费、推送及发布须核对授权。失败时交代最小复现、已排除项、未测边界和清理结果。
