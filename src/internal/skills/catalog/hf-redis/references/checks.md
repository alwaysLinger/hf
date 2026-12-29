# Redis 客户端、会话与故障转移的验证

在目标版本运行 `go doc github.com/hyperf/hf/src/session.Options`，确认 Cookie 名、命名空间和生存期限制。

## 场景一 · 会话过期

- 前置 隔离 Redis、短 TTL、测试 HTTP 请求和响应记录器。
- 操作 `manager.Load(r)` 后 Set 并 `s.Save(ctx, w)`，携带原 Cookie 在到期前后读取。
- 预期 到期前字段可见，到期后不能恢复原身份，Cookie 不含业务字段。
- 失败与清理 检查时间与作用域，销毁测试会话，关闭客户端，不输出 Cookie。

## 场景二 · 多节点切换

- 前置 获准的三 Sentinel、主从实例与专属前缀。
- 操作 使一个 Sentinel 不可达，隔离旧主并触发选主，以 `client.Ping(ctx)` 和新主上的独立读写核对恢复。
- 预期 在预算内失败或重连，报告实际超时、主节点身份、连接回收及数据缺口。不得据 Ping 推断零丢失。
- 失败与清理 停止探测，核对未决写，恢复拓扑和测试进程。

## PHP 对照边界

- 部分迁移 · `hyperf/redis`、`hyperf/session`
