---
name: hf-discovery
description: 仅适用于 Go 框架 HF。注册多个实例并动态发现节点。Register HF instances, roll back partial failure and refresh discovery pools. 远程键值配置选 hf-config-center。
---

# 服务注册回滚与节点刷新

先读项目规则（如 `AGENTS.md`），按 `go.mod` 区分 HF 框架、随附 `framework` 的应用和固定模块应用。查 `hf list --json`，缺项或旧版用 `hf help` 和本地 `go doc` 核实可用范围。普通 Go 或 PHP 项目无 HF 目标时跳过。

1. 监听就绪后同一注册中心用 `discovery.RegisterGroup(ctx, registry, instances)`，实例 ID 唯一，URL 含端口。Consul 用 `NewConsul` 与 Watch，Nacos 用 `NewNacos` 和临时实例心跳。etcd 核实 `configcenter.Etcd` 的键值与租约能力，不能假设现成服务注册驱动。
2. 按服务和协议隔离 `discovery.Pool`。有效空列表清空，刷新失败监控最后成功时间并限制旧地址寿命。退出等待 `Done()` 或主动 Close，核对注销结果与未确认注册。

按需执行[场景与验收](references/checks.md)。保留已有改动，勿手改生成物或输出秘密。仅用合成数据，外部操作、迁移、消费、推送及发布须核对授权。失败时交代最小复现、已排除项、未测边界和清理结果。

主线手册 · [服务注册与发现](https://github.com/hyperf/hf-docs/blob/main/services/discovery.md)
