# Monorepo 架构与迁移边界（M19 归档）

框架只有一套现行实现。M1 到 M19 用于排定迁移顺序。已有的 M1–M3 独立包只为重放当时的实验保留。继续开发时，优先查找现有能力包、应用入口和对应回归。

## 仓库分区

[框架代码](../../src) 按能力组织。每一阶段的源码改动直接进入主线。原始记录、离线回放、矩阵和校验清单进入 [plans](../README.md) 的阶段子目录。评估报告、操作说明与设计决策进入 [docs](README.md)。阶段目录使用小写，复测路径从仓库根目录计算。工作区清单和 CI 保留在根级。

## 依赖和运行路径

~~~mermaid
flowchart TD
  A["hf 生成工具"] --> B["wired 装配"]
  C["shop 应用"] --> B
  B --> D["kernel 与 DI"]
  D --> E["HTTP 路由和切面"]
  D --> F["命令调度"]
  E --> G["订单服务"]
  G --> H["SQL 事务"]
  H --> I["订单与待发布事件"]
  H --> J["提交后缓存失效"]
  F --> K["relay"]
  I --> K
  K --> L["Redis 队列"]
  F --> M["consume"]
  L --> M
  M --> N["收件记录与订单投影"]
~~~

- 主模块路径为 `github.com/huangdijia/hyperf-go`。包路径从 `/src/` 开始，`src/internal` 为实现细节。`src/cmd/hf` 与 `src/cmd/shop` 分别负责开发工具和示例应用。
- [装配清单](../../src/wired/manifest.json) 是模块声明的生成结果。新增能力应先设计可测试的包，再通过构造器、事件、路由或命令接入。修改声明后执行 `make generate`，连同生成结果一起提交。
- [M4 订单投影](../../src/async/queue.go) 保留原事件和消费协议。新任务使用 [公共队列](../../src/queue)，驱动负责收发确认，Worker 负责重试，SQL 日志负责投递和回执。两条链路使用不同表和消息命名空间。
- [M4-B 审计任务](../m4-b/docs/README.md) 由订单事务登记，调度器领取并投递，消费者在同一数据库事务中提交审计与回执。依赖容器拥有 SQL 和 Redis 客户端。每个运行命令独立打开驱动，结束时先等待回调再关闭驱动。
- [M5 订单与 RPC](../m5/docs/README.md) 把 HTTP 与 TCP 绑定到同一个服务对象。客户端按调用预算从节点池选取目标，通过配置或服务发现更新该池。gRPC 保留原生生成服务的入口，单独做双向验证。
- [M6 可选扩展](../m6/docs/README.md) 复用订单容器，GraphQL 走缓冲 HTTP，长连接使用独立监听并在关停时排空。搜索提交回调复用事务边界，开发期重启复用进程管理器。
- [M7 独立应用](../m7/docs/README.md) 使用同一工具生成装配代码。离线模式从主线内嵌运行时子集，版本模式依赖主模块。两种模式都由应用管理启动、排空和关闭。
- [M8 通用组件](../m8/docs/README.md) 将表单、资源和 JSON 异常接入独立订单模板。商品模块复用 shop 的数据库与 Redis 客户端，通过命令迁移和写入，HTTP 查询复用同一模型。
- [M9 数据库](../m9/docs/README.md) 在现有仓储之上提供 ORM。商品命令通过同一事务执行写入和注册失效，查询在事务内绕过缓存。主模块加八个验证模块共同构成工作区，方言探针的额外驱动不进入主模块。
- [M10 数据迁移](../m10/docs/README.md) 在原仓储复用字段映射，支持已有 MySQL 表建模和按变更列更新。读写路由按需检查 GTID，商品应用将写入与缓存失效记录放入同一事务。PostgreSQL 和 SQLite 的额外驱动仍限于独立验证模块。
- [M11 Web 应用](../m11/docs/README.md) 通过同一个容器注册 `*web.Router`，与生成路由共用 HTTP 服务器和异常链。认证、主体配额和文件上传可按组或端点组合。
- [M12 异步任务](../m12/docs/README.md) 复用 `queue.Driver`，Redis 保存任务与状态，独立的消息目的地传递领取凭据。定时任务以 UTC 计划秒去重。
- [M13 微服务](../m13/docs/README.md) 共用订单 SQL 读取与参数校验。网关从注册中心更新节点池，通过强类型 JSON-RPC 查询摘要。独立 gRPC 监听器支持一元请求与双向流。
- [M14 配置与观测](../m14/docs/README.md) 由配置中心串行校验和发布，网关读取单次请求快照。RPC 和队列携带追踪标识。录制器向日志、指标和可选 Go SDK 分发，离线模板无需引入 SDK。
- [M15 组件扩展](../m15/docs/README.md) 通过显式导入发现外部包。装配器校验接口、构造顺序和生成包装，运行时按请求与命令划分作用域，启动和停止继续使用同一应用的生命周期钩子。
- [M16 应用骨架](../m16/docs/README.md) 由 `hf new` 选择模板和运行时依赖。`config profile` 在提供者装配之后加载文件和环境变量，随后内核构建容器。`src/starter` 提供商品与任务的组合示例。
- [M17 服务](../m17/docs/README.md) 由编译器解析配置、服务接口和四类入口。`invocation` 为每次调用分配独立作用域，`di.ProvideResource` 管理构造时取得的资源，`config.Decode` 在使用配置前检查结构和业务约束。
- [M18 稳定性](../m18/docs/README.md) 在启动时载入显式声明的凭据并核对停机时间。HTTP 摘流后只保留存活探针。可靠队列通过 Redis 维护任务状态与重试次数，消费凭据和业务消息分开。
- [M19 行为对照](../m19/docs/README.md) 在现有容器、切面、ORM 和校验包上扩展，新增 `collection` 与 `snowflake` 两个可独立导入的包。离线工程使用同一份实现。
- [独立验证模块](../../src/labs) 通过 `go.work` 协同开发，各自维护依赖。它们不参与主模块的正常依赖图。协议实测通过后，还需要公共接口、应用接入和失败回归，才能列为框架组件。
- [历史区](../../src/archive) 保存不同阶段的输入、对照实现及锁文件。M2 的安装器仍供 PHP 参考环境复用。修改快照目录的验证路径时同步核对校验清单。新阶段只更新主线与证据，避免再复制整套项目。

## 开发和 CI

| 命令 | 验证内容 |
| --- | --- |
| `make workspace` | 自动核对工作区成员，联合编译与竞态测试，核对当前生成结果 |
| `make test` | 使用 `GOWORK=off` 分别核对主模块和独立探针，避免依赖被其他模块补齐。包含创建并编译全新应用 |
| `make verify` | M1–M3 文件校验、M3 至 M19 记录复核、Bash 语法检查 |
| `make live` | 需要 127.0.0.1 上空的 MySQL 13306 和 Redis 16379。验证提交结果未知、重投、回滚和同一应用的 HTTP 与队列命令 |
| [独立消费与消息代理](../m4-b/README.md) | 外部项目独立引入公共包，队列与调度回归分开记录。四个外部代理按需触发 |
| [M5 复核](../m5/README.md) | PHP 与 Go 的 HTTP、TCP、gRPC 互操作和独立注册、配置服务验证 |
| [M6 复核](../m6/README.md) | 订单查询、长连接与收据，PHP 表现层、Elasticsearch、RustFS 和 OpenAPI |
| [M7 复核](../m7/README.md) | `make release-check` 校验生成与安装，`make acceptance` 测量稳定性，`make preview` 生成 CLI 压缩包与校验和 |
| [M8 复核](../m8/README.md) | `make components` 复核通用组件，`make components-php` 运行 PHP 对照，`make live` 包含商品与会话 |
| [M9 复核](../m9/README.md) | `make orm` 检查模型、查询和生成器，`make live` 覆盖 MySQL、Redis、商品与独立项目，另有跨库和 PHP 探针 |
| [M10 复核](../m10/README.md) | `make orm` 包含增量更新和迁移计划，`make live` 包含实际反查与缓存恢复。另有主从复制、事务 DDL 和旧商品升级用例 |
| [M11 复核](../m11/README.md) | `make web` 验证路由、请求处理、访问控制与离线应用，`make web-php` 使用隔离 PHP 运行时对照 |
| [M12 复核](../m12/README.md) | `make jobs` 验证离线生成，`make jobs-live`、`make jobs-php`、`make jobs-brokers` 复测隔离依赖 |
| [M13 复核](../m13/README.md) | `make services` 验证离线 RPC，`make services-live`、`make services-php`、`make services-nacos`、`make services-consul` 验证隔离服务 |
| [M14 复核](../m14/README.md) | `make observe` 验证本地和离线应用，`make config-centers` 复测三种配置中心，`make observe-live` 核对真实 Collector、MySQL 和 Redis |
| [M15 复核](../m15/README.md) | `make extensions` 验证容器、切面与独立组件，`make extensions-live` 和 `make extensions-php` 运行隔离订单及上游对照 |
| [M16 复核](../m16/README.md) | `make starter` 验证生成和安装，`make starter-live` 验证 MySQL 与 Redis，`make starter-image` 在 Docker 中验证运行 |
| [M17 复核](../m17/README.md) | `make contracts` 验证配置、资源、四种入口和生成器，`make contracts-live` 验证 MySQL 与 Redis Streams。CI 对照固定 M16 源码复核公开 API |
| [M18 复核](../m18/README.md) | `make stability` 检查竞态和回收，`make stability-live` 实测 MySQL 与 Redis 故障，`make soak` 持续压测 5 分钟 |
| [M19 复核](../m19/README.md) | `make parity` 验证核心与离线工程，`make parity-audit` 重新运行逐包用例，`make parity-php` 复核上游归档与 PHP 行为 |
| [跨语言专项](../m4/docs/README.md) | 真实 Hyperf、TiDB、各消息中间件及进程故障，独立运行 |

`make live` 调用同一份编译产物的多个进程。HTTP 创建和重复请求依次得到 201、200。两次中继返回 `published`、`already_published`。连续消费得到 `applied`、`empty`。`consume` 每次最多处理一个可用任务，收取顺序由队列决定。

## 最终框架的验收条件

1. 新项目能从 CLI 创建。配置与容器统一装配。业务模块无需引用实验目录，HTTP 与后台任务共用依赖和退出逻辑。
2. 组件在同一示例应用下可组合，协议和失败行为有明确约定。每项生产能力都要覆盖默认配置、失败退出、资源清理、兼容边界和升级回退。
3. M5 已接入订单 RPC，提供独立的服务发现、治理与配置中心组件。M6 已分项验证计划中的 15 项扩展，并提供[迁移及发行检查](../m6/docs/release.md)。独立探针数量不作完整框架交付标准。
4. 每阶段合并至同一 `main`，复测通过后提交，记录 Actions 结果。发布前另行核对公共 API 稳定性、生产配置、依赖许可和支持矩阵。
