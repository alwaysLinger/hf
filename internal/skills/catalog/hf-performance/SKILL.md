---
name: hf-performance
description: 仅适用于 Go 框架 HF。定位恢复后的 p99 回退。Attribute HF p99 regressions across locks, MySQL commits and Redis recovery. 启用追踪或指标选 hf-observability。
---

# 拆分恢复窗口的尾延迟

先读项目规则（如 `AGENTS.md`），按 `go.mod` 区分 HF 框架、随附 `framework` 的应用和固定模块应用。查 `hf list --json`，缺项或旧版用 `hf help` 和本地 `go doc` 核实可用范围。普通 Go 或 PHP 项目无 HF 目标时跳过。

1. 固定二进制、池、存储、持久化、数据形态和请求到达率，交错跑基线与候选。分别定义启动、稳定、故障、恢复窗口，记录 CPU、RSS、成功、错误、超时和缺样。`memory.Local` 是进程内计数器，`memory.NewShared` 走 Redis，会引入额外依赖成本。
2. 按操作 ID 留单调时长和阶段起止，拆开分区锁、`db.Stats()` 等待增量、事务提交、Redis 池等待及实际调用。不要相加各阶段 p99。保留脱敏逐笔样本、样本分母和计算式，恢复相关性需单变量对照验证。

按需执行[场景与验收](references/checks.md)。保留已有改动，勿手改生成物或输出秘密。仅用合成数据，外部操作、迁移、消费、推送及发布须核对授权。失败时交代最小复现、已排除项、未测边界和清理结果。

主线手册 · [单服务支持范围](https://github.com/hyperf/hf-docs/blob/main/core/support.md)
