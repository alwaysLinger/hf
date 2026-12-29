# 安排多层鉴权与审计

为路由组增加鉴权和审计？字段规则选 [hf-validation](hf-validation.md)。

Order HF middleware, short-circuit requests and prevent duplicate delegation.

## 实施步骤

1. 从 `hf make middleware note` 复制包装模式，创建文件不会自动挂载。顺序为应用全局、路由器全局、外组、内组、路由、处理器，响应反向返回。JSON 预处理可能更早拒绝，404 与 405 也会经过全局层。
2. 组内依次用 `web.Bearer(verify)` 和 `web.RequireScopes("orders:read")`。通过后只调用一次 `next(r)`。用 `r.WithContext(ctx)` 传递派生上下文，审计仅记状态与耗时，请求数据不要放共享闭包。

## 核验

在目标版本运行 `go doc github.com/hyperf/hf/web.Middleware`，核对处理器接收的请求类型和响应结构。

## 场景一 · 鉴权短路

- 前置 测试组有审计序列和计数器，验证器返回合成身份。
- 操作 用 `httptest.NewRequest` 分别发无令牌、缺权限、有效请求。记录各层进出。
- 预期 分别收到 401、403、成功，只有成功路径调用业务一次，审计按逆序结束。
- 失败与清理 检查认证头是否重复、验证器错误种类，清除合成身份。

## 场景二 · 重复与取消

- 前置 只含计数器的无副作用处理器。
- 操作 让错误包装器连续两次 `next(r)`，再改为复用第一次结果。另取消上游并检查业务收到的 `ctx.Err()`。
- 预期 原包装器使计数为二，修正后为一。下游能看到取消并停止后续动作。
- 失败与清理 禁用测试包装器，等待取消分支结束，复跑竞态测试。

## PHP 对照边界

- 部分迁移 · `hyperf/dispatcher`、`hyperf/pipeline`

主线手册 · [中间件](https://github.com/hyperf/hf-docs/blob/main/web/middleware.md)
