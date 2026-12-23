# G0-E · 业务装配移植与 HTTP 中间件边界

本轮五组宿主的 **190 个契约组合与 7 项探针**，各自通过三轮普通测试和一轮竞态检测。按不同组合计数，重复运行不增加覆盖项。五组宿主均通过依赖校验、依赖差异检查和 go vet。

## 要验证什么

比较相同的业务策略放在两处时的覆盖面。第一处是 [core 的业务函数](../../../src/archive/assessment/G0E/core/policies.go)，由手写和生成两种装配接入。第二处是各宿主的 HTTP 中间件。前者通过 [共同契约](../../../src/archive/assessment/G0E/core/contract/contract.go) 检查行为，后者通过单独的回调探针检查次序与上下文传播。探针与共同契约相互独立。

每个宿主用同一组 `Submit`、`Retry`、`Consume`，业务模块仅通过 `replace g0e.local/core => ../../core` 引入。每种装配执行 19 项契约，5 个宿主共 190 个组合。19 项中有纯业务和消费测试，合计数不能解读成 190 种 HTTP 或框架独有能力。尤其是 `listener_failure`，通过此项只表示可稳定重现写入后监听器失败、重复提交不能补发的缺口。

## 额外的 7 个探针

五组均以相同的 [check_test.go](../../../src/archive/assessment/G0E/hosts/std/check_test.go) 发两次 HTTP 请求，再用全新上下文直接调用同一个函数的消费入口。中间件在进入时写标记，退出时记录回调。表中“前”和“后”指进入与退出，“业务”指实际调用函数。每个请求单独检查次序。最后一列只记录消费时是否再次经过该 HTTP 中间件。

| 宿主和版本 | 路由及拦截位置 | 单次 HTTP 次序 | 业务能否读到标记 | 直接消费经过此拦截器 |
| --- | --- | --- | --- | --- |
| [标准库 Go 1.27.0](../../../src/archive/assessment/G0E/hosts/std/adapter.go) | ServeMux 外层自写处理器 | 前 → 业务 → 后 | 能 | 否 |
| [Kratos v3.0.0](../../../src/archive/assessment/G0E/hosts/kratos/adapter.go) | Route.POST 与 [HTTP Filter](https://github.com/go-kratos/kratos/blob/v3.0.0/transport/http/server.go#L67) | 前 → 业务 → 后 | 能 | 否 |
| [GoFrame v2.10.7](../../../src/archive/assessment/G0E/hosts/gf/adapter.go) | BindHandler、WrapF 与 [Server.Use](https://github.com/gogf/gf/blob/v2.10.7/net/ghttp/ghttp_server_router_middleware.go#L70) | 前 → 业务 → 后 | 能 | 否 |
| [go-zero v1.11.0](../../../src/archive/assessment/G0E/hosts/zero/adapter.go) | rest/router 外接框架自带 [rest/chain.Then](https://github.com/zeromicro/go-zero/blob/v1.11.0/rest/chain/chain.go#L81) | 前 → 业务 → 后 | 能 | 否 |
| [Laravel Go v0.5.0](../../../src/archive/assessment/G0E/hosts/laravel/adapter.go) | Router.Middleware + Handle，沿用 G0-B 取消适配 | 前 → 后 → 业务 | 不能 | 否 |
| [Laravel 对照一](../../../src/archive/assessment/G0E/hosts/laravel/probe_test.go) | 路由同上，业务直接收内核上下文 | 前 → 后 → 业务 | 能 | 否 |
| [Laravel 对照二](../../../src/archive/assessment/G0E/hosts/laravel/probe_test.go) | 保留取消适配，在 Kernel 外层包标准处理器 | 前 → 业务 → 后 | 能 | 否 |

Laravel 的两个现象有不同原因。

1. [Router.Handle](https://github.com/laravel/go-framework/blob/v0.5.0/routing/router.go#L153-L163) 调用 [web.WrapHandler](https://github.com/laravel/go-framework/blob/v0.5.0/web/standard.go#L9-L23)，返回流式响应。标准处理器在中间件返回后才执行。若按路由中间件返回时刻记录耗时，将漏掉这段业务。用例固定验证该次序，不能把此项通过解读为路由中间件包住了业务。该观察限于此注册方式。
2. G0-B 为立即感知 HTTP/1 调用方的预先取消，保存进入 Kernel 前的上下文并在调用业务时取回。[框架对请求体的取消传播](https://github.com/laravel/go-framework/blob/v0.5.0/web/connbody.go#L40-L59) 有异步步骤。取回旧上下文会丢掉路由中间件后写的标记，属于这里的适配代价。对照一恢复标记，仅检查成功请求，未验证取消。对照二表明外层可覆盖实际 HTTP 执行，不代表它能读回内层新增的信息。

本轮直接消费没有经过任何 HTTP 拦截器。若希望校验、审计和异常恢复同时覆盖 HTTP 和进程内消费，可把策略放在共用业务函数上。手写和生成版能完成相同目标。单凭这组实验无法判断生成器是否值得采用。

## 范围与复验

- GoFrame 在本地回环地址随机端口启动并检查关闭结果。五组都使用 httptest 直接调用 ServeHTTP。Kratos 测的是 HTTP Filter，go-zero 测的是路由与中间件组件，未启动两个框架的完整应用栈。
- 消费是独立函数调用，未接入消息代理、进程间投递或框架提供的队列中间件。本轮无法推断各框架其他传输组件的覆盖范围，也没有测量研发工时。
- 使用 Go 1.27.0、Python 3、Bash、sha256sum 和支持 Go race 的 C 编译环境。从本目录运行。首次在空缓存复验需要访问 Go 模块源，也可以使用完整缓存并设置 GOPROXY=off。运行前确保 ../core/zz_wire.go 已由本轮生成器生成。

~~~bash
bash run.sh
~~~

脚本依次进行模块校验、依赖差异检查、go vet、三轮普通测试和一轮 race。查看 [summary.json](../../../src/archive/assessment/G0E/hosts/summary.json) 的逐宿主计数与探针记录，或 [raw](../../../plans/g0e/hosts/raw) 中的完整日志和源码摘要。仅复核已有日志时运行 `python3 -B verify.py`。复核程序会核对已记录的源码摘要、各用例的通过次数与跨轮回调次序。
