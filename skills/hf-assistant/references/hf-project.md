# 选择骨架并创建第一个应用

从空目录搭一个带缓存的 API，怎么选骨架？已有项目接组件选 [hf-components](hf-components.md)。

Scaffold an HF app with a preset and optional cache.

## 实施步骤

1. 先列实际依赖。`minimal` 可用 `--with` 逐项加功能，`cache` 连带 ORM，`schedule` 连带队列。只需要 RabbitMQ 发布器用 `--with rabbit`，需要同时加入 Redis 队列用 `--with queue,rabbit`。用 `go build -mod=readonly ./...` 验证依赖。`service` 已组合 RPC、ORM、缓存、队列、调度和指标，`orders` 适合看订单示例，后两者不加 `--with`。
2. 在工作区外选未占用目录。默认保留随附的 `framework/` 和本地替换。需共享固定依赖时用 `hf new --preset minimal --require "$version" pinned example.org/pinned`，版本须可解析、可取回，检查模块路径。两种方式分别在新目录验证，业务拆分转 [hf-modules](hf-modules.md)。
3. 新版 `hf new` 为所有预设生成项目根目录的 `AGENTS.md` 和首页 `GET /`。先读项目指引，按所选组件准备依赖。启动后核对首页 JSON `{"method":"GET","message":"Hi, HF."}`。更新工具或技能不会改造已有项目，勿覆盖团队自己的指引或首页。

先用 `hf help new` 确认选项。只用缓存选 `cache-store`，本地消费选 `queue-core`，普通 Redis Streams 选 `queue-redis`，进程内调度选 `schedule-local`。可组合 `--with cache-store,queue-redis,schedule-local`。同名选项不能重复，两种调度入口互斥。固定版本缺包时检查 `--require`，不要自动换版。

## 核验

在目标版本运行 `hf help new`，先看当前版本支持的骨架与可选组件。新建前若无 go.mod，就核对目标父目录和上层工作区。

## 场景一 · 带缓存的最小应用

- 前置 本机 Go 和匹配的 hf，空父目录。
- 操作 `hf new --preset minimal --with cache store example.org/store`，进入 store，先读 `AGENTS.md`，执行 `GOWORK=off hf check .` 和 `hf describe routes --method GET --json`。
- 预期 能定位缓存、ORM 入口及随附依赖，装配通过，路由表中有路径恰为 `/` 的 GET 路由。未接数据库时只记录静态结果。
- 失败与清理 按报错查模块和工具链，移除本次创建的临时副本。

## 场景二 · 禁止覆盖

- 前置 预置含自定义 `AGENTS.md` 的 store，记录该文件摘要。
- 操作 执行 `hf new --preset minimal store example.org/store`，再向另一空路径用隔离模块缓存和 `GOPROXY=off` 请求未缓存的固定版本。
- 预期 已有目录被拒绝且 `AGENTS.md` 摘要不变。记录依赖在哪一步失败，创建成功时继续 `hf check .`。
- 失败与清理 核对残留，保留原目录，仅清理本次临时路径及缓存。

## PHP 对照边界

- 部分迁移 · `hyperf/framework`

主线手册 · [创建第一个服务](https://github.com/hyperf/hf-docs/blob/main/quick-start/overview.md)
