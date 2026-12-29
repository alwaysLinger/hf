# 服务注册回滚与节点刷新

注册多个实例并动态发现节点？远程键值配置选 [hf-config-center](hf-config-center.md)。

Register HF instances, roll back partial failure and refresh discovery pools.

## 实施步骤

1. 监听就绪后同一注册中心用 `discovery.RegisterGroup(ctx, registry, instances)`，实例 ID 唯一，URL 含端口。Consul 用 `NewConsul` 与 Watch，Nacos 用 `NewNacos` 和临时实例心跳。etcd 核实 `configcenter.Etcd` 的键值与租约能力，不能假设现成服务注册驱动。
2. 按服务和协议隔离 `discovery.Pool`。退出等待注册句柄的 `Done()` 或主动 Close，核对注销结果与未确认注册。
3. 刷新失败默认保留旧地址。用 `pool.SetMaxSnapshotAge(age)` 设置从最近一次成功提交起算的时限，预留轮询或阻塞等待、抖动和网络耗时。相同列表也能续期。设为零会重新允许旧地址，负值报错。

## 核验

在目标版本运行 `go doc github.com/hyperf/hf/discovery.RegisterGroup`，对照注册表接口及成功句柄的关闭责任。

## 场景一 · 增减健康节点

- 前置 专属 Consul 服务名和两个可达回环监听。
- 操作 调用 `c.Watch(ctx, name, pool, wait, report)`，登记 A，设置时限，让查询连续失败直至过期，再恢复查询并换为 B。
- 预期 到期后 `Next` 和 `Acquire` 返回 `discovery.ErrStaleSnapshot`，`Len` 仍为 1。有效空表立即返回 `discovery.ErrNoNodes`，收敛后只选 B。
- 失败与清理 检查阻塞查询等待与 HTTP 超时，取消监听并注销两个测试节点。

## 场景二 · 部分成功

- 前置 真实隔离 Consul 或 Nacos，第二次注册被测试代理明确拒绝。
- 操作 调用 `discovery.RegisterGroup`，用独立连接查询同时确认首个曾成功及随后撤销，另模拟注销失败。
- 预期 成功项逆序回滚，确认无测试残留才通过。回执丢失需查实际注册表，不推断失败项不存在。
- 失败与清理 保留独立查询结果，恢复代理，按本次身份清除残留并复查。

## PHP 对照边界

- 部分迁移 · `hyperf/consul`、`hyperf/etcd`、`hyperf/nacos`、`hyperf/service-governance-consul`、`hyperf/service-governance-nacos`

主线手册 · [服务注册与发现](https://github.com/hyperf/hf-docs/blob/main/services/discovery.md)
