# Hyperf → Go　M2 框架迁移评估

2026-12-24　｜　装配、启动与请求边界　｜　Linux amd64

## 一、结论

**建议进入 M3 的首条数据库事务验证。** M2 已经可以生成一个可独立运行的 Go 项目，订单示例通过 CLI 和 HTTP 调用同一个服务，覆盖配置装配、依赖注入、方法切面、事件监听、应用启动和关停。后续数据访问可以沿用这套装配机制。

**暂缓直接替换既有 HTTP 服务。** 64 组双端请求中 62 组一致。空对象序列化会改变客户端看到的类型，完成事件异常会改变客户端看到的成功或失败。另有不响应取消的处理器需要由外部终止进程。以上风险都能在包内复现。

本轮只评估框架迁移。21 个计划组件按证据单独登记，6 个尚未验证。本文不据此推算框架整体完成率或生产可用性。

## 二、从一个订单看迁移结果

生成器扫描 `store`、`orders` 和 `transport` 三个模块，得到 14 个声明，其中包括 4 个构造器。生成的项目自带框架源码副本。入口层只提供路由和命令，服务层共享同一套策略、日志与事件处理。

| 入口 | 实际结果 | 观察点 |
| --- | --- | --- |
| `order 42` 与 `GET /orders/42` | 订单标签均为 `order-cn-42`，返回数据与轨迹一致 | 两个配置来源生效，命令和请求共用服务逻辑 |
| `GET /orders/0` | 422，`invalid order` | 策略层拒绝，未触发延迟资源初始化 |
| 后续 `GET /orders/43` | 200，标签为 `order-cn-43` | 失败后新请求仍完整执行 |

成功路径依次经过 `policy.before → log.before → body → audit → state → receipt → log.after → policy.after`。这是进程内的验证样例，尚未持久化订单，也未发送真实通知。订单轨迹用来验证两个 Go 入口。PHP 端另有装配、切面、管道和 HTTP 对照样例。

## 三、六项能力的验收结果

| 能力 | 已完成和实测范围 | 仍需保留的边界 |
| --- | --- | --- |
| ConfigProvider 发现 | PHP 两个本地 Composer 包通过 `extra.hyperf.config` 交给真实 `ProviderConfig::load`。Go 按声明自动发现。两个配置值、启动次数、首次调用前后工厂次数、实例复用结果一致 | PHP 核心依赖显式装配。Go 接受数据配置，依赖与监听器通过声明表达。混合键等动态值在启动时拒绝 |
| DI 自动装配 | 通过 Go 类型可赋值关系解析接口，优先级相同的最高候选冲突会报错。128 个并发访问者首次取得同一延迟实例，仅初始化一次 | 默认提前构造，按需使用 `*di.Lazy[T]`。首次失败会缓存，重建应用才会重新初始化 |
| 多切面生成 | 两层切面作用于同一方法，直接调用、内部调用、跨包和任务入口，组合两种创建路径与成功／失败，共 16 组与 PHP 一致。绕过内部调用的变异影响 4 组 | 公开方法包装私有实现，限定接收者和方法签名。依赖显式执行 `hf check` 和测试来防止绕过 |
| 事件注册 | 自动展开具体事件和接口监听关系，按优先级执行。启动事件执行一次，订单事件按顺序触发 3 个监听器。无法匹配的事件在生成时被拒绝 | 依照已声明的 Go 类型展开，不会加载任意 PHP 插件或推断运行时新增类型 |
| Application 生命周期 | 启动失败、命令异常后逆序回收资源。真实 Linux 子进程收到 SIGTERM 后验证 3 条关停路径 | 信号、请求取消只在 Go 端验证。拒绝协作的处理器需要外部终止，无法保证清理 |
| CLI 和项目骨架 | `hf new`、`generate`、`check`、`inspect` 可用。相同输入重复生成，两个 Go 版本下装配源码、切面源码和 JSON 清单逐字节一致 | 在当前构建条件下扫描 `modules/...`。应用使用创建时的框架副本，重新生成不会自动升级框架 |

### 构建检查能挡住什么

生成器用 `go list` 和标准库语法树、类型信息读取当前构建范围，输出可审查的 `wired/manifest.json`、`wired/zz_hyperf.gen.go` 和切面文件。清单包含来源位置、依赖选择和事件映射。

15 组生成或检查阶段的错误样例全部被识别，原有生成物均保持不变。样例包括缺失绑定、同级歧义、循环依赖、未匹配事件、重复路由、手写冲突、切面绕过、生成物过期和切面调整后装配失败回滚。另有 1 组动态混合键在应用装配时被拒绝。

建议在持续集成中先运行 `hf check`，再执行常规测试。只运行 `go build` 无法发现所有过期生成物和绕过调用。具体报错及文件位置见 `evidence/primary/assembly/compiler-refusals.json`。

## 四、两项 HTTP 差异如何处理

64 组请求比较状态码、响应体、选定的 `X-Layer`、JSON 标记和执行顺序。62 组一致，2 组落在已记录的差异内，非预期差异为 0。另有 7 组路由注册接受或拒绝结果一致。检查范围未覆盖所有响应头、流式传输或完整的校验规则库。

| 样例 | Hyperf 实测 | Go 实测 | 迁移建议 |
| --- | --- | --- | --- |
| `empty_object` | 对应空字段回写为 `[]`，HTTP 200 | 保留 `{}`，HTTP 200 | 为已有接口按字段固定数组或对象类型，增加空值、空列表、空对象三组契约测试。避免全局强制转换 |
| `fail_handled` | 本次隔离的 CoroutineServer 中，`RequestHandled` 监听器抛错后返回 500，进程退出码 255 | 记录错误，保留已缓冲的 200，后续请求仍可处理 | 把决定业务成败的逻辑移到成功响应之前。完成事件只承载允许失败的操作。仍依赖 500 的旧接口需要单独适配 |

第二项尤其影响写请求。若数据已提交，客户端收到 500 后可能重试。M3 要同时核对返回码、提交状态和重试后的写入次数。该异常表现仅限本轮服务器配置与异常注入方式。

Go 端另用真实 TCP 连接测试客户端取消，尚未建立同等 PHP 断连用例。逐项输入输出在 `evidence/primary/http/`，其中 `differences.json` 保存两侧差异，`unexpected.json` 单列非预期差异。

## 五、关停、管道与连接池

三组 SIGTERM 均使用真实子进程，停止监听后新连接均被拒绝。

| 场景 | 在途请求与退出 | 资源释放 |
| --- | --- | --- |
| 3 秒宽限期内结束 | 200，退出码 0 | B → A |
| 250 毫秒后接受取消 | 连接断开，退出码 1 | B → A |
| 250 毫秒后仍阻塞 | 测试控制器发送 SIGKILL，子进程返回 -9 | 未执行清理 |

部署时应把应用宽限期设在外部终止期限之内，并把请求取消传给下游。强制结束后的正确性要靠事务边界、幂等和恢复机制保证。

同步管道 16 组双端结果一致。故意颠倒执行顺序后有 12 组变动，说明测试能识别顺序错误。管道覆盖短路、重入、异常、重试和收尾等行为。

连接池只测了 Go `database/sql` 和内存驱动。复用同一连接时，开启会话重置后读不到上次租户，关闭后下一次借用读到了 `alice`。另测了等待取消及执行前坏连接替换。真实 MySQL 或 TiDB 驱动的会话重置、断线重试和提交结果仍需独立验证。

## 六、组件进度与回归

| M2 证据 | 数量 | 组件，省略 hyperf/ 前缀 |
| --- | ---: | --- |
| 指定行为完成 PHP 与 Go 对照 | 2 | framework、pipeline |
| 仅 Go 端专项实测 | 8 | contract、code-parser、coordinator、signal、pool、command、devtool、testing |
| 已在链路中使用，缺独立验收 | 5 | coroutine、support、stdlib、collection、codec |
| 待验证 | 6 | logger、stringable、macroable、serializer、validation、resource |

M1 的 9 个组件另列，不能重复计入 M2。全表保留 108 个组件的阶段、上游源码、文档、验证入口、证据级别和后续验收条件。一个组件在指定样例上比对成功，只证明表中的具体能力。

两个 Go 工具链分别通过 `go vet ./...` 和 `go test -race -count=3 ./...`。新生成的项目也执行了竞态测试。M1 每轮回归含 129 项观察、18 组 HTTP 与 64 次并发请求，非预期差异为 0。既有 6 项默认行为差异仍单列，9 组故障注入均引发预期变化。两个 Go 版本复用了同一套场景，以上计数只记一次。

## 七、下一阶段的第一条验收链

建议 M3 先做一条真实数据库上的订单写入与回读，再扩展查询构建器、ORM 和缓存。原路线将 14 个组件安排在 M3。

1. 用相同的表结构和唯一业务键，实测 PHP 写、Go 读及反向操作，逐字段对照 NULL、空值、精确小数、时间与 JSON 类型。先固定上述两项 HTTP 契约。
2. 分别注入提交前失败、保存点回滚、外层回滚和提交后回调异常，逐次记录 HTTP 状态、数据库最终状态、事件次数和相同业务键的重试结果。
3. 限制池大小以强制复用连接，验证租户隔离、等待取消、坏连接替换和事务中断。对执行结果未知的写入单列检查。
4. 提交和回滚结果可以稳定重放后，核对缓存键、TTL、提交后失效及回滚不失效。继续保留 M2 的原始差异和独立组件缺口。

## 八、运行与复核

解压 `Hyperf_Go_M2源码与复测包.zip`，进入 `hyperf-go-m2`。生成和运行 Go 示例无需 PHP。

~~~bash
cd starter
go run . order 42
go run . serve 127.0.0.1:19503
~~~

在另一终端执行 `curl -i http://127.0.0.1:19503/orders/42`。以下命令从解压根目录运行。结果目录需要尚未存在。

~~~bash
sha256sum -c SHA256SUMS
go build -o hf ./cmd/hf
./hf new demo example.org/demo
./hf check demo
./hf inspect demo
bash run.sh /tmp/hf-m2-offline --offline
~~~

离线模式重跑 Go 端并读取包内的 PHP 记录。完整复测需要 Bash、Python 3.10+、支持竞态检测的 Go 与 C 编译器。已从解压副本完成离线重跑。在线安装与实时双端复测命令见根目录 `README.md`。

### 对照基线

- [Hyperf v3.2.9 固定提交](https://github.com/hyperf/hyperf/tree/111f4122bbd2551726df980a01c040e88bdb4d09) 和 [Skeleton v3.2.0](https://github.com/hyperf/hyperf-skeleton/tree/v3.2.0)。PHP 8.4.27、Swoole 6.3.2。Go 1.26.12 和 1.27.0 分别实时运行 PHP 对照，原始记录在 `evidence/primary` 与 `evidence/go127`。
- [ConfigProvider](https://hyperf.wiki/3.1/#/zh-cn/component-guide/configprovider)、[依赖注入](https://hyperf.wiki/3.1/#/zh-cn/di)、[AOP](https://hyperf.wiki/3.1/#/zh-cn/aop)、[事件](https://hyperf.wiki/3.1/#/zh-cn/event)、[中间件](https://hyperf.wiki/3.1/#/zh-cn/middleware/middleware)、[请求](https://hyperf.wiki/3.1/#/zh-cn/request)、[信号](https://hyperf.wiki/3.1/#/zh-cn/signal)、[连接池](https://hyperf.wiki/3.1/#/zh-cn/pool)。在线文档沿用 3.1 路径，复核的 16 份正文快照均与上述提交内对应文档逐字节一致。执行环境 16 个包下的 345 份 PHP 源文件也完成核验。详见 `evidence/sources.csv`。
- 可从 [ProviderConfig](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/config/src/ProviderConfig.php)、[ListenerProvider](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/event/src/ListenerProvider.php)、[HTTP Server](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/http-server/src/Server.php)、[Go net/http](https://pkg.go.dev/net/http) 与 [Go database/sql](https://pkg.go.dev/database/sql) 核查对应机制。
