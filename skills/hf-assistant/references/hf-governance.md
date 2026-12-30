# 分离限流、摘除与熔断

下游超时时如何保护服务？节点注册与监听选 [hf-discovery](hf-discovery.md)。

Budget HF retries, circuit breakers and per-node isolation.

## 实施步骤

1. 进程内用 `web.RateLimit`，跨实例按已验证主体隔离 Redis 配额。节点池 `discovery.NewResilient(2, 10*time.Second)` 默认平滑加权轮询，失败按尝试计数。服务级 `governance.NewWindowBreaker` 按最终逻辑结果计数。
2. 原始响应使用 `client.CallWithPool`，强类型使用 `rpc.InvokeWithPool`。两者传入同一服务的池和退避函数，传 nil 退避沿用 `Policy.Backoff`。Attempts 包含首次，共享总期限。仅已证明幂等的瞬时错误可重试。写入超时先查结果，取消不得继续尝试。退避最多等到总截止时间。让依赖在期限后才回包，即使取消通知还在路上，也应收到 `context.DeadlineExceeded`。检查调用只记一次失败，冷却时不向下游发包。
3. 幂等 HTTP RPC 可用 `pool.SetPreferDifferentNodeOnRetry(true)` 避让上一次地址。若有多个故障节点，单独启用 `pool.SetPreferUntriedNodesOnRetry(true)`，优先选本次未尝试的可用或可探测地址。都试过时先避让上一次，再按原健康规则选址。两个选项默认关闭，关闭后者保留前者的设置。总次数、配额和期限不变。

注册回执丢失后核对实际目录。增强模式下用 `errors.As` 查找 `*discovery.RegistrationCleanupError`，用保留路由和租户信息的有限时上下文调用 `Retry`。标记丢失或变化时核对所有者，禁止强删。

## 核验

将连续失败和窗口熔断阈值分别设为 1。收到 503 并冷却后插入一份本地超限参数，对端仍应只收到一次请求。阻塞下一次有效探测，另一并发调用应返回 `governance.ErrOpen`，服务端累计收到两次。自定义 `Policy.CountsFailure` 仍可对原始选址错误显式记失败。

在目标版本运行 `go doc github.com/hyperf/hf/governance.Policy`，确认尝试次数、限额和熔断器绑定位置。用权重 5∶1、隔离阈值 2、最多两次尝试的全新节点池做对照。让 A 返回 HTTP 503、B 正常，幂等调用默认两次到 A，开启换址后先到 A 再到 B。非幂等请求仍只发送一次。

手册“核对限流、熔断和重试顺序”先验证身份，再用 `web.RateLimit`。同一主体超额返回 429，活跃主体已满时新主体收到 503，两者均不进入 RPC。另测下游 503，幂等查询可重试，预订只发一次。客户端已执行 `Policy.DoWithBackoff`，避免叠加重试。分别统计逻辑调用和实际尝试，熔断时只增加前者。

## 场景一 · 拒绝与安全重试

- 前置 短时间窗口，伪下游记录调用次数。
- 操作 对 `governance.NewBucket(1, 1)` 在同一瞬间连续 Allow 两次。让 `Policy.Do` 对可重试错误分别传 true 与 false，Attempts 设为 2。
- 预期 第二次配额被拒，非幂等写只尝试一次，安全读受 Attempts 和期限限制。
- 失败与清理 检查计数是否分散到不同实例，取消剩余请求并释放测试策略。

## 场景二 · 摘除和半开

- 前置 两个本地节点，一个持续返回 503，另一个正常。
- 操作 通过 `pool.Acquire()` 留下选择轨迹，按实际结果调用返回的完成函数，达到阈值后观察冷却和恢复。另触发窗口熔断。
- 预期 冷却期坏节点被隔离，恢复后可再选。服务级冷却后只放一次探测。空池或快照过期时保留探测机会，调用方在退避时取消或重试被本地限额拒绝都不改变熔断状态。响应字段类型错时，强类型入口返回零值和 `rpc.ErrProtocol`，默认计入节点和服务失败，不重试。
- 失败与清理 核对服务和节点两个计数器，关闭模拟端并丢弃测试池。

## PHP 对照边界

- 部分迁移 · `hyperf/service-governance`、`hyperf/load-balancer`、`hyperf/retry`、`hyperf/circuit-breaker`、`hyperf/rate-limit`

主线手册 · [限流、重试与节点恢复](https://github.com/hyperf/hf-docs/blob/main/services/governance.md)
