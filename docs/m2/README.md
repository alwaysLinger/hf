# Hyperf → Go · M2

这个包包含框架源码、hf 生成工具、已生成的订单示例、PHP 对照项目和两个 Go 版本的验证记录。Go 服务和生成器只依赖标准库和本模块，不需要运行 PHP。模块名 `example.org/hyperf-go` 用于本地实验。

## 快速运行

已验证环境为 Linux amd64、Go 1.26.12 或 1.27.0。以下命令默认从解压后的根目录执行。仅体验示例可以直接进入 [starter](../../src/archive/m2/starter)。

~~~bash
cd starter
go run . order 42
go run . serve 127.0.0.1:19503
~~~

服务启动后，另开终端发送请求。

~~~bash
curl -i http://127.0.0.1:19503/orders/42
curl -i http://127.0.0.1:19503/orders/0
~~~

第一个请求和 `order 42` 返回同一订单及调用轨迹。第二个在策略切面被拒绝，返回 422，不打开延迟资源。样例没有持久化订单或发送真实通知。

~~~json
{"id":"42","label":"order-cn-42","steps":["policy.before","log.before","body","audit","state","receipt","log.after","policy.after"]}
~~~

## 自己生成一个新项目

回到源码包根目录。`new` 要求一个尚不存在的目录，避免覆盖文件。生成的应用使用本地 `framework` 目录代替远端模块，可整体移动。

~~~bash
go build -o hf ./cmd/hf
./hf new demo example.org/demo
./hf inspect demo
./hf check demo
cd demo
go test -race ./...
go run . order 42
~~~

修改 `demo/modules` 后，在源码包根目录运行 `./hf generate demo`。如果 hf 已加入 PATH，也可以从新项目根目录执行 `go generate .`。运行时副本是创建项目当时的快照，generate 只更新装配文件和切面文件，不升级框架副本。`hf check` 必须在构建或持续集成中显式执行，普通 `go build` 无法检测所有绕过切面或过期的生成物。

| 入口 | 作用 |
| --- | --- |
| [cmd/hf](../../src/archive/m2/cmd/hf/main.go) | new、generate、check、inspect 或针对单包的 weave、weave-check |
| [构造器和配置](../../src/archive/m2/starter/modules/store/store.go) | 提供配置、延迟工厂与共享状态 |
| [业务服务](../../src/archive/m2/starter/modules/orders/orders.go) | 接口、领域事件、三个监听器、两层切面和内部调用 |
| [HTTP 与命令](../../src/archive/m2/starter/modules/transport/entry.go) | 两种入口调用相同的 Checkout |
| [生成清单](../../src/archive/m2/starter/wired/manifest.json) | 声明、来源行、依赖选择、事件匹配与构建顺序 |
| [装配代码](../../src/archive/m2/starter/wired/zz_hyperf.gen.go) | 泛型注册、构造调用、路由与命令表 |
| [生成的 Pay 方法](../../src/archive/m2/starter/modules/orders/zz_hyperf_weave.gen.go) | 公开方法包裹私有 pay 方法 |
| [启动与运行](../../src/archive/m2/kernel/app.go) | 共用容器、一次启动事件、命令退出和 HTTP 关停 |

## 生成器约定

只扫描当前 Go 构建环境中 `modules/...` 的有效普通源文件。类型分析使用标准库 go/parser、go/ast、go/types 和 go list 的导出数据，不读取 PHP 注解。标记应紧贴声明，示例见 starter。装配生成阶段不调用业务构造函数。

| 声明方式 | 约束 |
| --- | --- |
| `ConfigProvider() map[string]any` | 默认自动发现。`//hyperf:config 20` 可指定优先级。高数值先执行，同级按包、文件和声明顺序 |
| `NewX(...) *X` | 依照命名自动发现。`//hyperf:provide 50` 可显式标记，支持 T、(T,error)、(T,func()error,error) 三种返回格式。T 为指针或接口 |
| `//hyperf:provide lazy` | 由调用者接收 `*di.Lazy[T]`，首次 Get 同步初始化。依赖项仍按图装配。失败会缓存，需重建应用才能再次初始化 |
| `//hyperf:event` | 标记具名结构体，发布时传指针。`kernel.Publish` 使用带包路径的类型名 |
| `//hyperf:listen 30` | 签名为 `func(context.Context, 事件类型, ...依赖) error`。通过类型可赋值关系展开接口，多个监听器允许相同优先级 |
| `//hyperf:boot 100` | 依赖就绪后运行，返回 error 表示引导失败。已登记资源逆序清理 |
| `//hyperf:weave Pay logCall:10 policy:100` | 私有方法声明 (context.Context, Input) (Output,error)。高优先级切面在外层。签名和限制见 [weaving](weaving/README.md) |
| `//hyperf:route GET /orders/{id}` | 签名为 `func(*http.Request, ...依赖) (web.Response,error)`。严格检查路由冲突，默认 JSON 限制 1 MiB |
| `//hyperf:command order` | 签名为 `func(context.Context, []string, ...依赖) (string,error)`。serve 为宿主命令 |
| `//hyperf:ignore` | 排除原本会按命名被识别的声明 |

遇到同一目标接口存在多个最高优先级候选时，生成器会中止并指出候选来源。选中的是注入实参，容器内按构造函数实际返回类型保存。不会为每个推断出的接口额外登记一个服务。没有被选为接口实现的其他普通构造函数仍会在启动时执行。

配置由数据型 Provider 生成。监听器与依赖通过 Go 声明注册，PHP 的可执行配置项直接传入会报错。动态返回值只在构建应用时检查。高级配置、任意路由语法及 PHP 插件兼容性均有边界。详见 [HTTP](web/README.md)、[事件](event/README.md)、[配置](provider/README.md)、[管道](pipeline/README.md) 和 [信号处理](application/README.md)。

## 复测与证据

需要 Bash、Python 3.10+、支持 -race 的 Go 工具链及 C 编译器。本包没有附带 PHP 或 Go 二进制文件。每次指定一个全新的结果目录。

~~~bash
bash run.sh /tmp/hf-m2-offline --offline
~~~

离线模式读取已保存的 PHP 输出，重新执行 Go 生成、编译、故障验证、信号和 HTTP 测试。如需实时运行两端，使用已验证的 Linux x86-64 布局。安装步骤需要连接上游下载源及 curl、tar、xz、sha256sum，已有相同环境可跳过安装。

~~~bash
export HYPERF_PHP_HOME=/tmp/hf-m2-runtime
bash verify/php-runtime/setup.sh
bash run.sh /tmp/hf-m2-live
~~~

`run.sh` 内部设置 GOPROXY=off、GOWORK=off、GOTOOLCHAIN=local。安装 PHP 使用单独命令。脚本会启动短时的本地子进程和回环服务，对其中专门构造的不响应取消的测试子进程执行强制终止。无需生产数据库、网络端口对外开放或真实业务数据。

| 结果目录 | 内容 |
| --- | --- |
| [evidence/primary](../../plans/m2/evidence/primary) 与 [evidence/go127](../../plans/m2/evidence/go127) | 各工具链的独立实测结果 |
| [assembly](../../plans/m2/evidence/primary/assembly) | 生成校验、错误样例、启动对照、AOP 轨迹、订单 HTTP 与 CLI |
| [http](../../plans/m2/evidence/primary/http) | 逐项原始请求、预期、两侧输出、已知差异、意外差异 |
| [host](../../plans/m2/evidence/primary/host) | SIGTERM、停止接单、进程退出和资源释放顺序 |
| [extra](../../plans/m2/evidence/primary/extra) | 管道对照与反向检查，使用内存驱动的连接池证据 |
| [m1](../../plans/m2/evidence/primary/m1) | 继承的 M1 回归、原始默认行为差异及故障验证 |
| [sources.csv](../../plans/m2/evidence/sources.csv) | 上游固定源码与文档快照校验，不代表测试覆盖率 |

脚本成功表示所有断言均成立，包含已知且明确记录的不同输出。默认差异仍会保留在结果中。`SHA256SUMS` 可在根目录通过 `sha256sum -c SHA256SUMS` 检查。上游许可见 [Hyperf](../../src/archive/m2/LICENSE.hyperf) 和 [Hyperf Skeleton](../../src/archive/m2/verify/php-runtime/LICENSE.hyperf-skeleton)。
