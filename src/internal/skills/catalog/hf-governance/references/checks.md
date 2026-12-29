# 分离限流、摘除与熔断的验证

在目标版本运行 `go doc github.com/hyperf/hf/src/governance.Policy`，确认尝试次数、限额和熔断器绑定位置。

## 场景一 · 拒绝与安全重试

- 前置 短时间窗口，伪下游记录调用次数。
- 操作 对 `governance.NewBucket(1, 1)` 在同一瞬间连续 Allow 两次。让 `Policy.Do` 对可重试错误分别传 true 与 false，Attempts 设为 2。
- 预期 第二次配额被拒，非幂等写只尝试一次，安全读受 Attempts 和期限限制。
- 失败与清理 检查计数是否分散到不同实例，取消剩余请求并释放测试策略。

## 场景二 · 摘除和半开

- 前置 两个本地节点，一个持续返回 503，另一个正常。
- 操作 通过 `pool.Acquire()` 留下选择轨迹，按实际结果调用返回的完成函数，达到阈值后观察冷却和恢复。另触发窗口熔断。
- 预期 冷却期坏节点被隔离，恢复后可再选。服务级冷却后只放一次探测。
- 失败与清理 核对服务和节点两个计数器，关闭模拟端并丢弃测试池。

## PHP 对照边界

- 部分迁移 · `hyperf/service-governance`、`hyperf/load-balancer`、`hyperf/retry`、`hyperf/circuit-breaker`、`hyperf/rate-limit`
