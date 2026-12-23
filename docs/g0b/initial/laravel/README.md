# Laravel for Go v0.5.0 首次取消测试

`v1.go.txt` 与 `v2.go.txt` 是未补偿取消信号的两个版本，`canceled.log` 保存同次运行的原始输出。使用 Go 1.27.0、Linux amd64、`GOMAXPROCS=1`。复现时在一份完整实验目录副本中，将两个文本文件分别覆盖到 `laravel/v1/adapter.go` 和 `laravel/v2/adapter.go`，进入 `laravel` 目录执行以下命令。

~~~sh
GOMAXPROCS=1 go test -vet=off -count=1 -run 'TestContract/canceled' ./...
~~~

两个版本都在已取消的 HTTP 请求中返回了 200 和 `changed=true`。契约要求返回 504、记录取消审计且不调用存储。这里使用内存探针，未写入真实数据库。结果受调度影响，可增大 `-count` 重复观察。

## 原因与处理

[web.Kernel.request](https://github.com/laravel/go-framework/blob/v0.5.0/web/kernel.go#L410-L414) 对带请求体的 HTTP/1 请求使用 [connBody.context](https://github.com/laravel/go-framework/blob/v0.5.0/web/connbody.go#L40-L59)。它用 `context.WithoutCancel` 切断直接取消传播，再用 `context.AfterFunc` 异步转发，以区分读取超时和客户端离开。已有取消信号时，业务检查 `ctx.Err()` 仍可能早于回调运行。这一观察限定在上述版本、请求类型和 `httptest` 场景。

最终适配器在进入内核前用私有键保存原上下文，路由匹配后将它传给共用业务服务。这样 HTTP 入口、路由选择、错误页仍由框架处理，业务保留调用方的取消、截止时间和值，但不会自动获得内核随后添加的请求 ID 等上下文信息。

## 未采用的简化方案

- 在进入内核前判断 `r.Context().Err()`，已取消时直接调用 `core.HTTP`，其余请求交给默认内核。只有单一固定的方法和路径时，这种条件分支才简短。原任务还要求区分错误方法、未知路径、提交和重试。提前调用业务必须另写路由判断，否则可能为不匹配的请求记审计或误选操作。它也覆盖不到入口检查之后、业务检查之前的取消。此方案仅作设计分析，未实测。
- [Router.Handler](https://github.com/laravel/go-framework/blob/v0.5.0/routing/table.go#L22) 返回 `web.Handler`，签名为 `func(*web.Request) *web.Response`。标准 HTTP 处理器由 [web.WrapHandler](https://github.com/laravel/go-framework/blob/v0.5.0/web/standard.go#L17-L24) 放入响应的私有流回调。单独调用路由函数无法触发回调或替代 `web.Kernel.ServeHTTP`，因此没有把它当作同等 HTTP 入口另行计量。
