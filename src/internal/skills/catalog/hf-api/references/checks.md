# 对照路由、资源投影与 OpenAPI的验证

在目标版本运行 `go doc github.com/hyperf/hf/src/swagger.Operation`，按本版本支持的字段设计差异检查。

## 场景一 · 对齐订单资源

- 前置 一条 GET /orders/{id} 及一条内部路由，提供正常和缺失样本。
- 操作 构造唯一 ID、200 与 404 的 Operation，调用 `swagger.Generate("orders", "1", ops...)`，解码后逐字段对照真实响应。
- 预期 路径参数必填，核清参数实际解析类型与契约差异，内部接口排除有依据。
- 失败与清理 核对服务名和响应包装，丢弃临时契约。

## 场景二 · 防止假覆盖

- 前置 已有可比路由表与手写契约。
- 操作 漏掉一种方法和 404，用测试比较器求差，再给 `swagger.Generate` 两条同 ID 操作。
- 预期 比较器报告漏项，重复 ID 生成失败，不能用空 paths 当通过。
- 失败与清理 恢复原清单，重新生成仅在临时目录核对。

## PHP 对照边界

- 部分迁移 · `hyperf/resource`、`hyperf/swagger`
