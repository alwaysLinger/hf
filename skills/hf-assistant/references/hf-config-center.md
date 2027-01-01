# 配置快照刷新与本地回退

多实例如何更新远端配置？本地环境覆盖选 [hf-config](hf-config.md)。

Refresh HF Apollo, etcd, Nacos or ZooKeeper snapshots and roll back safely.

## 实施步骤

1. 查 `go doc github.com/hyperf/hf/configcenter`。Apollo 核对 AppID、Cluster、Namespace，Etcd 核对 Key，Nacos 核对 DataID、Group、Tenant，ZooKeeper 需提供 Get 和 Path。阿里云 ACM 专用驱动尚未实现。
2. `configcenter.NewWithHistory(source, apply, 4)` 在 apply 内先完整校验，再原子换入只读配置。每实例独立保存历史，记录版本和刷新错误。`Rollback` 校验当前版本后本地固定，`Resume` 再取源，重启会丢失本地固定状态。
3. 接入配置仓库时先成功执行 `Refresh`，再启动业务并托管 `Run`，退出时取消并等待。回调校验整份配置后替换独占子树。一次读取整棵子树，跨多次读取可能遇到不同版本。不要记录配置原文。
4. Apollo 只有带已接受 releaseKey 的条件读取才能用 304 确认当前版本。`Wait` 收到 304 保持通知游标。无条件请求收到 304 应报错，排查代理或服务端响应，不能据此解除固定。

多份 JSON 需一起生效时，在支持 `GroupJSON` 的版本给每个 `JSONPart` 指定独立别名。用 `go doc github.com/hyperf/hf/configcenter.GroupJSON` 核对。别名按字节排序，各源串行全量读取。一个分区缺失则整组保留旧值，发布 `{}` 才能清空该分区。总输出最多 4 MiB，原样保留点键、数值和字符串。挂载到严格配置档前另查整组的 1 MiB 限制和键名。跨请求没有远端事务。

单个 Apollo 命名空间需要长轮询时，先查 `go doc github.com/hyperf/hf/configcenter.Center.RunApollo`。直接传入 `Apollo` 或非空 `*Apollo` 构造中心。用 `center.RunApollo(ctx, time.Second, onError)` 代替 `Run`，由应用管理 goroutine，退出时取消并等它返回。初始刷新成功后从通知 ID `-1` 开始等待。只在配置已生效或确认为当前版本时推进通知 ID。读取失败或回调拒绝时，保留已接受的 releaseKey 和旧通知 ID。失败、无新通知和固定期间均等待指定的正间隔。多空间聚合继续用 `GroupJSON` 和 `Run`。

etcd 同一前缀下的字段要一起生效时，用 `SourceFunc` 每轮只调用一次 `Etcd.Prefix(ctx, "/shop/")`。按完整键选取，检查目标名冲突、必需项和 JSON 值。每次新建映射，删除可选键时整棵替换，不要把它合并到旧值。对按别名稳定编码的最终字节计算 SHA-256，避免仅用最大 `mod_revision` 漏掉较早键的删除，或用全局修订号误判无关写入。完整空范围与截断分开处理。限制 1000 个键，未知键也占额度。遇到 `more=true`、重复键或报告数量不符时保留旧值。

## 核验

在目标版本运行 `go doc github.com/hyperf/hf/configcenter.NewWithHistory`，核对历史保留数与 apply 回调约束。用 HF 源码执行 `go test -race -count=1 ./configcenter -run '^TestApolloPoll$'` 验证长轮询。

在 HF 源码执行 `go test -race -count=1 ./configcenter -run '^TestEtcd(Mapping|PrefixRange)$'`。用 `bash .github/checks/services/registry-config.sh` 在独立 etcd 验证删除较早的可选键、恢复、同值重写和回退，核对 `TestLiveEtcdMapping` 通过。

## 场景一 · 多实例版本

- 前置 两个 Center 读取同一可控 SourceFunc，准备合法 v1、v2。
- 操作 先后 `center.Refresh(ctx)`，只让实例 A 刷到 v2，分别 `Current()`，再让 B 跟上。
- 预期 能观察短暂版本差异，最终各自应用 v2，不声称同时切换。
- 失败与清理 核对版本标识与 apply 结果，停止轮询并恢复源。

## 场景二 · 坏配置与回退

- 前置 历史中有 v1 和当前 v2。
- 操作 让源失联再返回非法数据，随后 `center.Rollback(ctx, "v2", "v1")`，模拟一次无条件 304 的恢复失败，再修复源并调用 `center.Resume(ctx, "v1")`。
- 预期 错误不替换最后有效值。回退期间 Pinned 为真。放行在途的 Apollo 通知，确认未推进游标。恢复成功后取消固定，从旧游标继续，同一版本不重复应用。
- 失败与清理 版本冲突先重读状态。组合源另测一项变化、另一项 404，确认应用和历史均未部分更新。恢复所有测试实例并释放资源。

## PHP 对照边界

- 部分迁移 · `hyperf/config-center`、`hyperf/config-apollo`、`hyperf/config-etcd`、`hyperf/config-nacos`、`hyperf/config-zookeeper`
- 尚未实现 · `hyperf/config-aliyun-acm`
