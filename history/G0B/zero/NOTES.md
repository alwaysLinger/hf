# go-zero v1.11.0

每次调用 `New` 都创建独立的业务服务和 `rest/router.NewRouter()`。路由器实现了 `http.Handler`，可用 `Handle` 直接注册共享的 `core.HTTP` 处理器。固定路由若注册失败，构造函数会立即 `panic`。v2 新增重试路由，消费入口复用同一实例的 `svc.Submit`。

测试直接调用 go-zero 默认路由器的 `ServeHTTP`。该路由器会先用 `path.Clean` 规范化路径。测试范围不含 `goctl` 生成代码、完整服务器初始化、默认中间件和端口监听。

源码可查阅 [默认路由器的创建](https://github.com/zeromicro/go-zero/blob/v1.11.0/rest/server.go#L48-L57)、[路由接口](https://github.com/zeromicro/go-zero/blob/v1.11.0/rest/httpx/router.go) 和 [注册与分发实现](https://github.com/zeromicro/go-zero/blob/v1.11.0/rest/router/patrouter.go#L32-L83)。
