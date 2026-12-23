# 主实验的统一约束

各宿主独立 Go 模块，共用 `g0b.local/common`。入口为 `func New(store core.Store, observer core.Observer) core.App`。用宿主自己的路由实现承接测试请求，尽可能复用 `core.HTTP` 编解码。声明、处理函数和消费入口的调用参数都必须保留调用者上下文。每个实例构造自己的业务服务，不把业务对象放进全局容器。只有确实需要初始化的宿主启动回环监听。

- v1 绑定 POST /v1/leads 到 Submit，Consume 为空。
- v2 保留 v1，绑定 POST /v1/leads/retry 到 Retry，Consume 复用 Submit。
- 未注册路径和错误方法允许 404 或 405，不调用业务。错误 JSON 在进入业务前拒绝，空 ID 属于业务输入错误。存储失败、预取消、超时均不发变更事件。每次实际进入业务方法做一次审计。重复提交沿用 Store 返回的变更标记。
- 四个成熟框架、标准库和普通辅助包采用手写接入。标签原型使用显式生成后端。官方 CLI 属于独立补测。统一测试程序位于 common/check，测试包装器负责需要时回收资源。
- 试写时使用过 Go 1.26.12。最终统一 Go 1.27.0，个别依赖版本变更见报告和 initial。
