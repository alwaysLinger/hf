# Laravel for Go v0.5.0

使用 [框架仓库 v0.5.0](https://github.com/laravel/go-framework/tree/v0.5.0) 的模块 `go.laravel.com`（提交 `3d3bdf82ab65`）。[go.mod](https://github.com/laravel/go-framework/blob/v0.5.0/go.mod) 要求 Go 1.27，本轮使用 Go 1.27.0。

每次调用 `New` 都独立创建业务服务和路由表。[Router.Handle](https://github.com/laravel/go-framework/blob/v0.5.0/routing/router.go#L153) 直接注册带 POST 限制的标准 HTTP 处理器，保留原始请求体交给共用 JSON 逻辑。[Router.Handler](https://github.com/laravel/go-framework/blob/v0.5.0/routing/table.go#L22) 编译路由，静态路由冲突时构造即失败。[web.Kernel.ServeHTTP](https://github.com/laravel/go-framework/blob/v0.5.0/web/kernel.go#L146) 负责实际 HTTP 请求。v2 加入重试路由，将同一业务服务的 `Submit` 交给消费入口。

对照范围仅含 HTTP 入口和进程内消费回调，未启动完整应用、数据库或队列工作进程。

## 取消信号的处理

HTTP/1 带请求体时，[内核](https://github.com/laravel/go-framework/blob/v0.5.0/web/kernel.go#L410-L414) 使用 [connBody.context](https://github.com/laravel/go-framework/blob/v0.5.0/web/connbody.go#L40-L59) 异步转发取消。直接把 `core.HTTP` 注册到默认内核时，`httptest` 中预先取消的请求仍可能先进入保存逻辑。本次 v1、v2 均观察到返回 200 且 `changed=true`，契约预期为 504。

适配器在进入内核前用私有键保存调用方上下文，`endpoint` 在调用业务时取回它。框架的路由和错误页仍使用内核上下文。业务层保留调用方的值、取消和截止时间，无法直接获取框架后加的请求 ID 等上下文值。该结论限于当前版本和测试场景。

如需复现，在副本中将 `endpoint` 的调用换成 `core.HTTP`，然后执行 `GOMAXPROCS=1 go test -count=10 -run 'TestContract/canceled' ./...`。结果取决于调度时序。
