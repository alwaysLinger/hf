# 服务注册回滚与节点刷新

注册多个实例并动态发现节点？远程键值配置选 [hf-config-center](hf-config-center.md)。

Register HF instances, roll back partial failure and refresh discovery pools.

## 实施步骤

1. 监听就绪后同一注册中心用 `discovery.RegisterGroup(ctx, registry, instances)`，实例 ID 唯一，URL 含端口。Consul 默认用 `NewConsul` 检查 TCP 端口。要在监听期间按就绪状态摘除节点，注册方可用 `discovery.NewConsulWithHTTPCheck(cfg, "/readyz")`。探针在实例同一地址上发送 GET，路径独立于 RPC，不跟随重定向。Nacos 用 `NewNacos` 和临时实例心跳。etcd 核实 `configcenter.Etcd` 的键值与租约能力，不能假设现成服务注册驱动。
2. 按服务和协议隔离 `discovery.Pool`。退出等待注册句柄的 `Done()` 或主动 Close，核对注销结果与未确认注册。注销后消费者可能仍用旧地址，HTTP 提供方结合 [摘流](hf-lifecycle.md) 阻止新请求。
3. 消费端用 `n.Watch(ctx, name, pool, interval, report)` 轮询 Nacos HTTP v1。立即首次查询，失败后等待 1、2、4、8 倍间隔，封顶 8 倍，成功重置。错误回调同步执行，尽快返回。每池只运行一个循环，退出时取消并等待返回。要在首次错误时退出用 `pool.Watch`。
4. 刷新失败默认保留旧地址。用 `pool.SetMaxSnapshotAge(age)` 设置从最近一次成功提交起算的时限，预留轮询或阻塞等待、抖动和网络耗时。相同列表也能续期。设为零会重新允许旧地址，负值报错。
5. 幂等重试若只需避让上次地址，启用 `pool.SetPreferDifferentNodeOnRetry(true)`，手动选址用 `pool.AcquireForRetry(previousURL)`，首次传空串。若要优先未尝试的节点，启用 `pool.SetPreferUntriedNodesOnRetry(true)`，用 `pool.AcquireWithHistory(attemptedURLs)`。首次传 nil，选中后按顺序追加完整 URL，历史仅限本次调用。每次成功选址都要回报结果。普通 `Next` 和 `Acquire` 不受影响。

显式选择 `discovery.AcknowledgedOnly` 或 `discovery.VerifyOwnership`，核对单实例和组注册行为。增强模式须有读权限、独占实例键并透传归属标记和所需的续约能力。回读与注销之间无法原子防止抢占。

## 核验

使用 HTTP 检查时，保持实例注册和监听。让就绪路径从 200 切到 503，确认 Consul 中该实例仍存在且为 `critical`，再核对 Go 的 `Resolve` 与 PHP 常驻客户端刷新后的节点列表。短暂故障恢复时确认原 RPC 地址和权重不变。

在目标版本运行 `go doc github.com/hyperf/hf/discovery.RegisterGroup`，对照注册表接口及成功句柄的关闭责任。

## 场景一 · 增减健康节点

- 前置 专属 Consul 或 Nacos 服务名和两个可达回环监听。
- 操作 用 `c.Watch(ctx, name, pool, wait, report)` 阻塞查询 Consul 或 `n.Watch(ctx, name, pool, interval, report)` 轮询 Nacos，登记 A，设置时限，使列表查询连续失败直至过期，恢复空表后登记 B。
- 预期 到期后 `Next` 和 `Acquire` 返回 `discovery.ErrStaleSnapshot`，`Len` 仍为 1。有效空表立即返回 `discovery.ErrNoNodes`，同一循环恢复后只选 B，核对两端实收。
- 失败与清理 检查阻塞查询等待、退避间隔与 HTTP 超时，取消监听并注销两个测试节点。

## 场景二 · 部分成功

- 前置 真实隔离 Consul 或 Nacos，第二次注册被测试代理明确拒绝。
- 操作 调用 `discovery.RegisterGroup`，用独立连接查询同时确认首个曾成功及随后撤销，另模拟注销失败。
- 预期 成功项逆序回滚，确认无测试残留才通过。回执丢失需查实际注册表，不推断失败项不存在。
- 失败与清理 保留独立查询结果，恢复代理，按本次身份清除残留并复查。

## PHP 对照边界

- 部分迁移 · `hyperf/consul`、`hyperf/etcd`、`hyperf/nacos`、`hyperf/service-governance-consul`、`hyperf/service-governance-nacos`

主线手册 · [服务注册与发现](https://github.com/hyperf/hf-docs/blob/main/services/discovery.md)
