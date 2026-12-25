# 组件开发

[开发手册](../README.md) · [配置](config.md) · [依赖注入](di.md) · [切面](aop.md)

当一个功能需要组合默认配置、共享服务、每次调用独立的对象和多个入口时，可以把它们放进同一个组件。下面从一个能通过命令与 HTTP 调用的本地组件开始。

## 使用内置组件

在已安装当前源码版本的 `hf` 后，创建一个只使用 MySQL 连接池、队列、Sentry 和 Prometheus 的应用。

~~~sh
hf new --with sentry,database,queue,metrics checkout example.org/checkout
cd checkout
hf component list
hf explain 'options queue'
hf check .
go test -mod=readonly ./...
~~~

`list` 会按包路径列出 database、queue、redis、sentry 四个组件。queue 声明了对 redis 的依赖。metrics 由应用模板提供，不会单独出现在外部包清单里。启动应用和运行基础测试无需连接外部服务。访问 `/readyz` 需要可用的 MySQL 和 Redis。

| 选择项 | 可注入对象 | 配置路径和默认值 |
| --- | --- | --- |
| `database` | `*sql.DB` | `database.dsn`、`max_open=16`、`max_idle=4`、`lifetime=3m`、`idle_timeout=0s` |
| `redis` | `*redis.Client` | `redis.addr`、`password`、`prefix`、`db=0`、`dial_timeout=2s` |
| `queue` | `*queue.Registry`、`*redisstream.Driver` | `queue.group=registry`、`queue.idle=30s`，使用共享 Redis 客户端 |
| `sentry` | `*sentry.Integration` | `sentry.enabled=false`、`dsn`、`environment`、`release`、`capacity=256`、`logs=false`、`metrics=false`、`profile_labels=false` |

`database` 使用 MySQL 驱动，不创建商品表和示例路由。需要商品示例时选 `orm`。`redis` 可以单独使用。队列消费组配置只影响 `jobs:publish` 和 `jobs:work` 使用的普通注册任务流。持久化重试队列与示例 worker 使用各自的流。

### 修改配置

组件的默认配置先合并，再按 `config/app.json`、环境文件和 `HF_CFG__` 环境变量的顺序覆盖。使用 `HF_CFG__DATABASE__MAX_OPEN=24`、`HF_CFG__REDIS__DIAL_TIMEOUT=750ms` 或 `HF_CFG__QUEUE__GROUP=checkout` 单独调整。内置组件按声明字段严格解码，未知字段或不合法类型会导致启动失败。业务配置应使用其他命名空间。生产部署的数据库和 Redis 凭据沿用[密钥挂载方式](config.md)。

Sentry 需要显式设置 `HF_CFG__SENTRY__ENABLED=true` 和项目公开 DSN，并为部署指定环境和版本。日志与指标上报可独立启用。关闭时 `Integration.Client` 为空。与 `metrics` 同时选择时两个组件共享同一录制器，关闭远程上报后仍可访问 `/metrics`。详见 [Sentry 手册](../services/sentry.md)。

## 生成本地组件

在最小应用的根目录执行。

~~~sh
hf make component welcome
hf explain component:welcome
go run . component:welcome 42
~~~

命令返回 `welcome:42`。运行 `go run . serve 127.0.0.1:9501`，再从另一终端访问 `http://127.0.0.1:9501/components/welcome/42`，可以得到同样的正文。

打开 `modules/component_welcome/entry.go`，可以按请求进入应用的顺序阅读。

1. `ConfigProvider` 提供长度上限。`NewPolicy` 在启动时检查配置，`Register` 注册启停钩子。
2. `NewService` 将实现绑定到 `Renderer` 接口。应用只需依赖该接口。
3. `NewInvocation` 为每次请求或命令准备独立的输入对象。共享服务不保留调用者数据。
4. `Show` 和 `Run` 调用同一个 `Render` 方法。生成的包装方法执行 `guard`，随后进入 `render`。超过默认长度限制时，HTTP 入口返回 422，命令返回错误。

需要更改业务行为时修改 `entry.go`。修改绑定、配置声明或切面后执行 `hf generate .` 和 `hf check .`。

## 安装带版本的第三方组件

应用已经通过 Go 模块固定框架版本时，在应用根目录执行下列命令。请把示例路径和版本换成你信任且能通过 Go 模块代理下载的组件。

~~~sh
hf component install example.org/addons/audit@v1.2.3
hf component check
hf component publish example.org/addons/audit
hf doctor .
go test ./...
~~~

- `install` 接受精确的包路径和规范版本号，包括模块下的子包。它在单模块模式下解析依赖，拒绝替换目标包、版本漂移和意外变更框架版本。安装会更新 go.mod、go.sum、组件注册文件和装配结果。提交前检查依赖变化。已通过本地 replace 引入的组件用 `add` 注册。
- `check` 校验当前装配及直接、间接组件的框架版本范围。输出 `range=undeclared` 表示作者没有声明兼容区间。此时只检查实际装配能否成立。本地框架替换无法证明版本，带上下界的组件需要可验证的框架版本。
- `publish` 从编译期常量导出静态 JSON，不启动应用或执行配置提供器。需要应用启用 profile 并注册该组件。仅创建当前项目的 `config/components/<挂载路径>.json`，不会覆盖已有文件。部署使用 `HF_CONFIG_DIR` 时请一并部署所需组件文件。
- `remove` 移除直接注册后保留配置和 Go 模块记录。若已没有其他组件引用它，配置文件会被忽略。确认不再使用后可自行清理配置并执行 `go mod tidy`。

例如已生成包含 Sentry 的应用时，在应用目录执行以下命令。

~~~sh
hf component publish github.com/hyperf/hyperf-go/src/components/sentry
hf doctor .
~~~

修改 `config/components/sentry.json` 中的容量或日志开关，在部署时另行传入 DSN。发布的模板不包含凭据。配置优先级由低到高为组件默认值、app.json、已发布的组件配置、环境文件、环境变量。生产密钥仍按原有规则挂载。

## 编写可安装的独立组件

把组件放在独立 Go 模块的可导入包中。例如模块为 `example.org/addons`，包位于 `audit/audit.go`，完整包路径为 `example.org/addons/audit`。在模块中声明实际需要的依赖，公开配置提供器和服务构造函数。以下示例把配置挂载到 `components.audit`，运行 `go run . audit:limit` 可以查看生效的值。

~~~go
package audit

import (
    "context"
    "strconv"
)

const HFMinVersion = "v0.1.0-beta.1"
const HFBeforeVersion = "v0.2.0"
const HFConfigTemplate = `{"limit":10}`

//hyperf:config path=components.audit
func ConfigProvider() map[string]any {
    return map[string]any{"limit": 5}
}

//hyperf:options components.audit
type Options struct {
    Limit int `config:"limit"`
}

//hyperf:command audit:limit
func Limit(_ context.Context, _ []string, opts *Options) (string, error) {
    return strconv.Itoa(opts.Limit), nil
}
~~~

三个常量均可省略。版本下界包含自身，上界不包含自身，按 Go 语义化版本比较。请根据组件实际验证过的框架范围填写。声明模板时，ConfigProvider 必须指定非空的挂载路径。模板只包含挂载路径下的对象，例子将导出 `config/components/components.audit.json`。不要放入令牌、DSN、密码或环境专属值。模板和部署文件均拒绝重复键。不同组件不能声明相同或互相包含的模板路径。模板发布需要支持组件配置加载的框架运行时。

## 注册已可导入的 Go 包

先通过 Go 模块依赖使应用能够导入组件包。组件位于同一代码库的其他模块时，也可以在开发环境通过指向本地目录的 `replace` 引入。下面以 `example.org/acme/audit` 代指实际可导入的包路径。

~~~sh
hf component add example.org/acme/audit
hf component list
hf inspect .
go test ./...
~~~

`add` 写入一个带标记的空白导入并重新装配。`list` 列出显式引入的外部组件及其声明的依赖。应用 `modules/` 下的本地业务包会自动进入装配，无需重复导入。

移除时执行 `hf component remove example.org/acme/audit`。工具只会移除自己生成且未经修改的导入文件。如果仍有入口依赖该组件，先调整注入和调用位置。最后再检查模块依赖与测试结果。

## 声明组件依赖

在组件包的独立空白导入上方标记依赖。下面的声明让依赖 Redis 客户端的构造函数可以直接接收 `*redis.Client`。

~~~go
//hyperf:component
import _ "github.com/hyperf/hyperf-go/src/components/redis"
~~~

仅从应用 `modules/` 的标记导入出发。生成器沿标记递归查找，使用 Go 构建选中的包版本和文件。普通导入不触发发现。每个组件仍须导出 ConfigProvider，只有应用能启用 profile。多个组件共享的包只装配一次。应用本身重复标记同一个包会报错。

`hf component remove` 只删除由 `hf component add` 生成的直接引用。若其他组件仍依赖这个包，它会继续出现在清单中。手写和骨架模板中的标记由应用维护。变更后执行 `hf generate .` 和 `hf check .`。

外部包模式要求消费项目可导入所选包。通过 `hf component add` 接入时只装配包声明的服务，不添加骨架专用的路由和命令；例如 Sentry 的 HTTP 入口需把 `i.Middleware(false)` 放入现有中间件链。随附框架仅包含生成时选择的内置包。固定旧版本时，原有选项保留原构造方式，新增选项需要提供组件包的框架版本。
