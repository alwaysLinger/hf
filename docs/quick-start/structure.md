# 目录结构

[开发手册](../README.md) · [快速入门](overview.md) · [命令行](cli.md)

## 应用文件

用 `hf new --preset minimal hello example.org/hello` 创建应用，再执行 `hf make service greeting hello`。打开 `hello` 可以看到下面这些文件。

| 路径 | 作用 | 什么时候修改 |
| --- | --- | --- |
| `main.go` | 创建应用，将命令行参数交给内核 | 需要自定义进程入口时 |
| `modules/app/base.go` | 默认配置、健康检查和应用信息 | 修改公共配置或就绪检查时 |
| `modules/service_greeting/entry.go` | 请求类型、服务实现和入口适配函数 | 实现问候服务的业务规则时 |
| `modules/hfrpc/`、`modules/hfjobs/` | 多个服务共用的 RPC 服务端、任务注册表 | 需要自定义共享入口时，注意保留注入依赖 |
| `config/` | 应用默认值和环境配置 | 按环境设置业务参数时 |
| `wired/zz_hyperf.gen.go`、`wired/manifest.json` | 生成的装配代码和声明清单 | 由 `hf generate` 更新 |
| `framework/` | 随应用提供的 Go 运行时 | 整体升级运行时或改用固定模块依赖时 |
| `main_test.go` | 用内存请求检查应用启动及内置入口 | 加入业务测试时 |
| `dist/` | `hf build` 的输出 | 部署时取用 |

## 一次请求的执行过程

以 `POST /services/greeting` 为例。

1. `wired.Build()` 装配配置、共享依赖、监听器和路由。`kernel.Run` 根据传入的 `serve` 参数启动 HTTP 服务。
2. 请求进入匹配的路由。框架给本次调用创建独立上下文和依赖作用域。生成的适配函数取出共享的 `Processor` 与本次调用的 `*Call`。
3. `HTTP` 从请求体读取 `Input`，再调用 `Service.Execute`。成功时把 `Output` 编码为 JSON，输入不符合业务规则时返回错误。
4. 请求返回后释放本次调用的资源。应用级资源保留至[停机](../core/lifecycle.md)。

要查看应用具体会选中哪个实现，可执行 `hf explain 'POST /services/greeting'`。修改函数声明或依赖关系后，先运行 `hf generate .`。

## 添加业务包

把直接参与装配的业务包放在 `modules/` 下。模块内的函数和类型允许拆到多个 Go 文件中。纯计算、协议类型等不需要框架扫描的代码也可以放在普通 Go 包中，由业务模块导入。跨项目复用的一组服务可以做成[独立组件](../core/components.md)。

提交应用时一并提交生成文件和模块依赖清单。采用随附运行时的应用需要保留 `framework/`，因为 `go.mod` 会引用它。
