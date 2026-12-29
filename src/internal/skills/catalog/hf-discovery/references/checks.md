# 服务注册回滚与节点刷新的验证

在目标版本运行 `go doc github.com/hyperf/hf/src/discovery.RegisterGroup`，对照注册表接口及成功句柄的关闭责任。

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
