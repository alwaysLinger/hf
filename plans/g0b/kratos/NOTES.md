# Kratos v3.0.0

模块 `github.com/go-kratos/kratos/v3` 固定在 [v3.0.0](https://github.com/go-kratos/kratos/tree/668db92c2c001e9552594ba5a8aede8456af6d7e)。每个实例构造独立服务和 HTTP Server，使用 [Route 与 POST](https://github.com/go-kratos/kratos/blob/v3.0.0/transport/http/router.go) 匹配请求。适配函数从 [Kratos Context](https://github.com/go-kratos/kratos/blob/v3.0.0/transport/http/context.go) 取出请求和响应，交给公共 `core.HTTP`，返回 nil 避免重复编码。v2 追加重试路由，消费入口直接复用同一实例的 `Submit`。

[NewServer 与 filter](https://github.com/go-kratos/kratos/blob/v3.0.0/transport/http/server.go) 默认增加 1 秒超时，并把找不到的路由和方法交给全局 `http.DefaultServeMux`。对照实验设置 `Timeout(0)` 保留调用方的截止时间和取消信号，关闭尾斜线重定向，并将两个回退处理器置为 nil，让底层 [gorilla/mux v1.8.1](https://github.com/gorilla/mux/blob/v1.8.1/mux.go) 直接返回 404 和 405。未启用代码生成、网络监听或 Kratos 的业务中间件。
