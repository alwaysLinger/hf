# Go 框架对照与差异化判断

**优先用 GoFrame 对照开发体验，用 Kratos 对照微服务架构。** GoFrame 已有元数据路由、接口生成与组件管理，Kratos 已有契约驱动的传输层与分层装配。若自研只提供自动路由、依赖注入和 HTTP 中间件，尚缺乏单独维护一套框架的充分理由。最值得验证的需求是让 HTTP、异步消费、定时任务调用同一业务方法时，复用一套可追踪、可测试的拦截规则，并能在构建时发现漏装配。

本轮抽查八个发布标签的关键实现，并用各项目官方文档核对典型用法。表中版本链接固定到具体提交。文档和 CLI 可能独立发布，结论仅覆盖列出的代码路径。没有运行八套框架，也没有据此推断吞吐或研发效率排名。

## 八个参照分别解决什么问题

| 框架与源码 | 声明入口与依赖装配 | 拦截与上下文边界 | 对 Go 版 Hyperf 的取舍 |
| --- | --- | --- | --- |
| [GoFrame v2.10.7](https://github.com/gogf/gf/blob/348c2165ee2799caffeb610b37c82bef1616e96f/net/ghttp/ghttp_server_router_group.go#L160-L187) | [规范路由](https://goframe.org/docs/web/router-registering-strict-router-usage)用请求结构体的 `g.Meta` 标签声明路径和方法，分组显式 `Bind` 控制器。[gf gen service](https://goframe.org/docs/cli/gen-service) 从业务实现生成接口及注册文件。 | 规范方法接收 `context.Context`。分组中间件覆盖进入该组的请求。服务注册受目录及命名约定约束。 | 首选开发体验对照。重点比较新增接口和更换仓储时的手写改动量，以及错误定位能否更早。 |
| [Kratos v3.0.0](https://github.com/go-kratos/kratos/blob/668db92c2c001e9552594ba5a8aede8456af6d7e/transport/http/server.go#L200-L207) | [官方模板](https://go-kratos.dev/docs/intro/layout/)从 Protobuf 生成 HTTP、gRPC 代码，用 [Wire 组装各层构造函数](https://github.com/go-kratos/kratos-layout/blob/59ad406328acba9a70c9e7f426720a75a89a6b9f/cmd/server/wire.go#L22-L23)。 | HTTP 服务按服务或操作名选择中间件。[Handler](https://github.com/go-kratos/kratos/blob/v3.0.0/middleware/middleware.go#L7-L22) 接收标准上下文，进程内直接调用仓储不会经过 HTTP 选择器。 | 首选微服务对照。可复用传输和生命周期。模板所用 [Google Wire 已归档](https://github.com/google/wire)，单独评估生成工具和显式装配的维护成本。 |
| [Goravel v1.19.0](https://github.com/goravel/framework/blob/3aaed50b8ab74bffd5ba7d8ef0755859f2bd81a1/contracts/foundation/application.go#L140-L155) | [容器](https://www.goravel.dev/architecture-concepts/service-container.html)支持 Bind、Singleton、Make，按键注册工厂与实例。[Artisan](https://www.goravel.dev/the-basics/controllers.html) 生成控制器。 | [路由](https://github.com/goravel/framework/blob/v1.19.0/contracts/route/route.go#L75-L99)提供显式注册、资源路由和中间件。[HTTP Context](https://github.com/goravel/framework/blob/v1.19.0/contracts/http/context.go#L27-L39) 嵌入标准上下文。 | 作为 PHP 开发者的容器体验对照。比较运行时按键解析与构建期类型校验各自在替换实现、排查缺失依赖上的成本。 |
| [go-zero v1.11.0](https://github.com/zeromicro/go-zero/blob/1450dba7ae24174a83f0175a77a1106a88911660/tools/goctl/api/gogen/handler.tpl#L14-L27) | [goctl](https://go-zero.dev/guides/quickstart/api-service/) 从 `.api` 生成服务。[Logic 模板](https://github.com/zeromicro/go-zero/blob/v1.11.0/tools/goctl/api/gogen/logic.tpl#L10-L23)分开传入服务依赖 `ServiceContext` 与请求 `r.Context()`。 | [HTTP 中间件](https://go-zero.dev/guides/http/server/middleware/)可全局启用或在契约中绑定到指定路由。 | 借鉴可重复生成和依赖分层。仅为省略路由注册而另建一套接口描述语言，收益有限。 |
| [Hertz v0.10.6](https://github.com/cloudwego/hertz/blob/1caa6899be306dc864443715aaca6a4a49218feb/pkg/app/context.go#L342-L346) | [hz](https://github.com/cloudwego/hertz/blob/v0.10.6/cmd/hz/README.md#L10-L34) 可从 Thrift 或 Protobuf 生成路由、处理器和模型，也可显式注册。业务依赖可用构造函数传入处理器。 | [分组中间件](https://github.com/cloudwego/hertz/blob/v0.10.6/pkg/route/routergroup.go#L88-L96)和处理器使用[两种上下文](https://www.cloudwego.io/docs/hertz/faq/)，请求对象会回收，跨异步边界只能保留安全副本或必要值。 | 可选 HTTP 适配器。将协议对象留在接入层，避免在业务方法签名中绑定 Hertz。 |
| [Kitex v0.16.4](https://github.com/cloudwego/kitex/blob/9af8f84781dc2d79e377281cb5a279430005b8c0/pkg/endpoint/endpoint.go#L21-L46) | [kitex 工具](https://www.cloudwego.io/docs/kitex/getting-started/tutorial/)基于 IDL 生成模型和 RPC 存根，`-service` 可生成服务骨架。服务端挂载已装配的实现。 | [WithMiddleware](https://github.com/cloudwego/kitex/blob/v0.16.4/server/option.go#L94-L111) 包装 RPC Endpoint，携带 `context.Context`。直接调用本地实现不走 RPC 链。 | 有明确 RPC 需求再做协议适配。不能仅凭两边都支持 RPC 推断与存量 Hyperf 服务互通。 |
| [Gin v1.12.0](https://github.com/gin-gonic/gin/blob/73726dc606796a025971fe451f0aa6f1b9b847f6/routergroup.go#L64-L119) | 以显式路由为基线。[官方依赖注入示例](https://gin-gonic.com/en/docs/middleware/dependency-injection/)展示闭包、处理器结构体及按请求注入等用法。 | `Use` 与 `Next` 控制路由链。[Done 转发受 ContextWithFallback 影响](https://github.com/gin-gonic/gin/blob/v1.12.0/context.go#L1433-L1463)。业务层宜接收 `c.Request.Context()`，异步只读访问框架数据须遵守[复制约束](https://gin-gonic.com/en/docs/middleware/goroutines-inside-a-middleware/)。 | 提供最少封装的手写基线，判断框架节省的业务代码能否抵消新增的生成、调试和升级工作。 |
| [Fiber v3.8.0](https://github.com/gofiber/fiber/blob/21e75bb1ddac05b2b0988fd5edb44af001d14ca5/ctx.go#L224-L269) | 通过应用方法注册路由。[Services](https://docs.gofiber.io/api/services/) 管理外部依赖的启停。 | 默认 `Ctx.Done()` 固定返回 nil，`c.Context()` 未设置时回退到后台上下文。需[显式传播取消和超时](https://docs.gofiber.io/guide/go-context/)。 | 作为上下文适配的反例。只检查接口签名会漏掉超时后下游仍在执行的风险。 |

## 用一个业务方法判断自研价值

以“提交房源咨询”为例，HTTP 请求和消息补偿都会进入 `LeadService.Submit(ctx, cmd)`，两条入口需要同样的审计规则。假设只在 HTTP 路由上挂审计，消息入口就会漏记。若把审计放在共享服务的装饰器上，两条路径都能经过该规则，前提是依赖装配始终发放装饰后的对象。

| 同一开发任务 | 成熟方案的做法 | 自研工具需要证明的增量价值 |
| --- | --- | --- |
| 新增咨询接口 | GoFrame 用请求标签和控制器绑定，Kratos 用 Protobuf 与生成器 | 重复路由、遗漏绑定能在构建时定位到声明位置。比较手写改动、生成动作和报错位置。 |
| 用测试仓储替换真实数据库 | Kratos 在业务层声明[仓储接口](https://github.com/go-kratos/kratos-layout/blob/59ad406328acba9a70c9e7f426720a75a89a6b9f/internal/biz/todo.go#L49-L55)，Goravel 可重新装配容器 | 两个测试可并行使用不同实现，无全局污染。漏绑或重复绑定能输出完整依赖路径。 |
| 为业务方法增加审计 | HTTP 与消息入口共用同一个装饰器，独立验证直接调用原对象及接收者内部调用 | 每次实际调用恰有一组审计记录。绕过代理的路径能被工具发现或被明确列为不支持。业务幂等单独验证。 |
| 追踪一次下游超时 | 从请求显式传入标准上下文，异步任务使用独立生命周期并保留关联标识 | 能用测试证明请求超时后依赖停止工作、资源归还，后台任务也不持有已回收的请求对象。 |

## 在现有框架上补充工具

中间件、依赖装饰和编译期插桩作用在三个不同位置。上表所列传输中间件仅证明可拦截对应入口，不能推导出对任意 Go 方法的透明拦截能力。已有组件可先组合验证。

- [GoWrap](https://github.com/hexdigest/gowrap) 可按 Go 接口生成装饰器，[Fx Decorate](https://github.com/uber-go/fx/blob/master/decorate.go) 能在依赖图中替换或包装对象。原对象在自身方法中通过接收者直接调用另一方法时，外部包装器不会自动介入。两者属于备选机制，尚未验证组合。
- [Orchestrion](https://github.com/DataDog/orchestrion) 证明可在 Go 编译阶段插入观测代码。若需求扩大到接收者内部调用或第三方代码，需要另测构建链、调试行号、版本兼容和维护成本，不能据此承诺 Hyperf 式通用 AOP。

**建议进入第二轮的范围**是一个可脱离 HTTP 框架运行的服务装配与拦截原型。对照组也应允许使用成熟装饰器和生成工具。如果两条入口通过普通构造函数和单个装饰器即可满足要求，且新增工具未减少漏配或排错时间，建议交付脚手架与实践示例，停止扩张框架内核。

## 复用前的许可核对

抽查以上各版本仓库根目录的 LICENSE，[Kratos](https://github.com/go-kratos/kratos/blob/v3.0.0/LICENSE)、[go-zero](https://github.com/zeromicro/go-zero/blob/v1.11.0/LICENSE)、[Gin](https://github.com/gin-gonic/gin/blob/v1.12.0/LICENSE)、[GoFrame](https://github.com/gogf/gf/blob/v2.10.7/LICENSE)、[Fiber](https://github.com/gofiber/fiber/blob/v3.8.0/LICENSE)、[Goravel](https://github.com/goravel/framework/blob/v1.19.0/LICENSE) 标记为 MIT，[Hertz](https://github.com/cloudwego/hertz/blob/v0.10.6/LICENSE)、[Kitex](https://github.com/cloudwego/kitex/blob/v0.16.4/LICENSE) 标记为 Apache-2.0。此处只登记主仓库标识，独立 CLI、模板、生成物和传递依赖需在选型后分别核对。
