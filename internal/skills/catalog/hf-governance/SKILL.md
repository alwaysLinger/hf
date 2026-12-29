---
name: hf-governance
description: 仅适用于 Go 框架 HF。下游超时时如何保护服务？Budget HF retries, circuit breakers and per-node isolation. 节点注册与监听选 hf-discovery。
---

# 分离限流、摘除与熔断

先读项目规则（如 `AGENTS.md`），按 `go.mod` 区分 HF 框架、随附 `framework` 的应用和固定模块应用。查 `hf list --json`，缺项或旧版用 `hf help` 和本地 `go doc` 核实可用范围。普通 Go 或 PHP 项目无 HF 目标时跳过。

1. 进程内用 `web.RateLimit`，跨实例按已验证主体隔离 Redis 配额。节点池 `discovery.NewResilient(2, 10*time.Second)` 默认平滑加权轮询，失败按尝试计数。服务级 `governance.NewWindowBreaker` 按最终逻辑结果计数。
2. 用 `rpc.Client.CallWithPool` 配策略和指数退避，Attempts 包含首次，共享总期限。仅已证明幂等的瞬时错误可重试。写入超时先查结果，取消不得继续尝试。

按需执行[场景与验收](references/checks.md)。保留已有改动，勿手改生成物或输出秘密。仅用合成数据，外部操作、迁移、消费、推送及发布须核对授权。失败时交代最小复现、已排除项、未测边界和清理结果。

主线手册 · [限流、重试与节点恢复](https://github.com/hyperf/hf-docs/blob/main/services/governance.md)
