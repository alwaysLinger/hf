# 配置快照刷新与本地回退的验证

在目标版本运行 `go doc github.com/hyperf/hf/src/configcenter.NewWithHistory`，核对历史保留数与 apply 回调约束。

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
