# HF

HF 是一个 Go 应用框架，借鉴了 [Hyperf](https://github.com/hyperf/hyperf) 的组件设计，适合构建 Web 服务、微服务和后台任务。你可以从一个 HTTP 接口开始，按需加入数据库、缓存、消息队列和定时任务。

框架通过 Go 类型和显式声明管理依赖。`hf` 命令行工具生成装配代码，让 HTTP、JSON-RPC、命令行和队列任务复用同一份业务逻辑。应用独立编译运行，无需 PHP 或 Swoole。

## 快速安装 `hf`

需要 Go 1.26.0 或更高版本。执行以下命令安装主线工具并检查版本。

~~~sh
go install github.com/hyperf/hf/src/cmd/hf@main
hf version
~~~

如果终端找不到 `hf`，请将 `go env GOBIN` 指向的目录加入 `PATH`。若输出为空，使用 `$(go env GOPATH)/bin`。安装后可跟随[快速入门](docs/quick-start/overview.md)创建第一个服务。

当前模块为 `github.com/hyperf/hf`。迁移前的 `v0.1.0-beta.1` 候选使用旧模块路径。需要固定版本或升级已有应用时，请参阅[安装与迁移说明](docs/quick-start/install.md)、[发行页](https://github.com/hyperf/hf/releases)和[变更记录](CHANGELOG.md)。

## 开发文档

[开发手册](docs/README.md) · [安装](docs/quick-start/install.md) · [快速入门](docs/quick-start/overview.md) · [目录结构](docs/quick-start/structure.md) · [命令行](docs/quick-start/cli.md)

- [配置](docs/core/config.md) · [依赖注入](docs/core/di.md) · [切面](docs/core/aop.md) · [上下文](docs/core/context.md) · [生命周期](docs/core/lifecycle.md)
- [路由](docs/web/routing.md) · [请求](docs/web/request.md) · [响应](docs/web/response.md) · [中间件](docs/web/middleware.md)
- [数据库](docs/data/database.md) · [ORM](docs/data/orm.md) · [缓存](docs/data/cache.md)
- [异步队列](docs/services/queue.md) · [定时任务](docs/services/scheduler.md) · [RPC](docs/services/rpc.md) · [服务发现](docs/services/discovery.md)
- [测试](docs/quick-start/testing.md) · [可观测性](docs/services/observability.md) · [部署](docs/services/deployment.md)
