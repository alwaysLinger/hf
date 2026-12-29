# 配置快照刷新与本地回退

多实例如何更新远端配置？本地环境覆盖选 [hf-config](hf-config.md)。

Refresh HF Apollo, etcd, Nacos or ZooKeeper snapshots and roll back safely.

## 实施步骤

1. 查 `go doc github.com/hyperf/hf/configcenter`。Apollo 核对 AppID、Cluster、Namespace，Etcd 核对 Key，Nacos 核对 DataID、Group、Tenant，ZooKeeper 需提供 Get 和 Path。阿里云 ACM 专用驱动尚未实现。
2. `configcenter.NewWithHistory(source, apply, 4)` 在 apply 内先完整校验，再原子换入只读配置。每实例独立保存历史，记录版本和刷新错误。`Rollback` 校验当前版本后本地固定，`Resume` 再取源，重启会丢失本地固定状态。

## 核验

在目标版本运行 `go doc github.com/hyperf/hf/configcenter.NewWithHistory`，核对历史保留数与 apply 回调约束。

## 场景一 · 多实例版本

- 前置 两个 Center 读取同一可控 SourceFunc，准备合法 v1、v2。
- 操作 先后 `center.Refresh(ctx)`，只让实例 A 刷到 v2，分别 `Current()`，再让 B 跟上。
- 预期 能观察短暂版本差异，最终各自应用 v2，不声称同时切换。
- 失败与清理 核对版本标识与 apply 结果，停止轮询并恢复源。

## 场景二 · 坏配置与回退

- 前置 历史中有 v1 和当前 v2。
- 操作 让源失联再返回非法数据，随后 `center.Rollback(ctx, "v2", "v1")`，修复源后 `center.Resume(ctx, "v1")`。
- 预期 错误不替换最后有效值。回退期间 Pinned 为真，恢复成功后取消固定。
- 失败与清理 版本冲突先重读状态，恢复所有测试实例并释放资源。

## PHP 对照边界

- 部分迁移 · `hyperf/config-center`、`hyperf/config-apollo`、`hyperf/config-etcd`、`hyperf/config-nacos`、`hyperf/config-zookeeper`
- 尚未实现 · `hyperf/config-aliyun-acm`
