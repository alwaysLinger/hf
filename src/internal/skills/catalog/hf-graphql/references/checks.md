# 按请求批量加载 GraphQL 字段的验证

在目标版本运行 `go doc github.com/hyperf/hf/src/graphql.NewLoader`，查清 fetch 返回映射、去重与键数上限。

## 场景一 · 合并同级字段

- 前置 准备重复作者 A 与缺失 B，作者字段可空，fetch 统计键和调用数。
- 操作 向 `Endpoint.Handle` 提交 application/json 的查询，请求两次，第二次换租户。
- 预期 单个请求同级 A 合并，B 为 null。新请求重新取数，无跨租户复用。
- 失败与清理 检查延迟函数是否被提前调用，销毁测试加载器。

## 场景二 · 部分失败与限额

- 前置 两个可空独立字段，其中一个返回可公开的错误。
- 操作 合法 POST 查询两个字段，再直接对 `Endpoint.Handle` 分别测试 GET、错误媒体类型和超限正文。
- 预期 成功字段保留，失败字段及 errors 可定位。后三次为 405、415、413。
- 失败与清理 区分全局 JSON 预处理与端点检查，取消测试上下文并回收请求。

## PHP 对照边界

- 部分迁移 · `hyperf/graphql`
