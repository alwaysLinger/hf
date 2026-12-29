# 服务注册回滚与节点刷新

注册多个实例并动态发现节点？远程键值配置选 [hf-config-center](hf-config-center.md)。

Register HF instances, roll back partial failure and refresh discovery pools.

## 实施步骤

1. 监听就绪后同一注册中心用 `discovery.RegisterGroup(ctx, registry, instances)`，实例 ID 唯一，URL 含端口。Consul 用 `NewConsul` 与 Watch，Nacos 用 `NewNacos` 和临时实例心跳。etcd 核实 `configcenter.Etcd` 的键值与租约能力，不能假设现成服务注册驱动。
2. 按服务和协议隔离 `discovery.Pool`。有效空列表清空，刷新失败监控最后成功时间并限制旧地址寿命。退出等待 `Done()` 或主动 Close，核对注销结果与未确认注册。

## 核验

在目标版本运行 `go doc github.com/hyperf/hf/discovery.RegisterGroup`，对照注册表接口及成功句柄的关闭责任。

## 场景一 · 增减健康节点

- 前置 专属 Consul 服务名和两个可达回环监听。
- 操作 调用 `c.Watch(ctx, name, pool, wait, report)`，先登记 A 再换为 B，观察健康检查与 `pool.Next()`。
- 预期 收敛后只选 B，有效空响应后不再选址，注册中心超时另计。
- 失败与清理 检查阻塞查询等待与 HTTP 超时，取消监听并注销两个测试节点。

## 场景二 · 部分成功

- 前置 真实隔离 Consul 或 Nacos，第二次注册被测试代理明确拒绝。
- 操作 调用 `discovery.RegisterGroup`，用独立连接查询同时确认首个曾成功及随后撤销，另模拟注销失败。
- 预期 成功项逆序回滚，确认无测试残留才通过。回执丢失需查实际注册表，不推断失败项不存在。
- 失败与清理 保留独立查询结果，恢复代理，按本次身份清除残留并复查。

## PHP 对照边界

- 部分迁移 · `hyperf/consul`、`hyperf/etcd`、`hyperf/nacos`、`hyperf/service-governance-consul`、`hyperf/service-governance-nacos`

主线手册 · [服务注册与发现](https://github.com/hyperf/hf-docs/blob/main/services/discovery.md)
