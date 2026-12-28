# hf 命令行

[开发手册](../README.md) · [安装](install.md) · [目录结构](structure.md)

`hf` 用于创建应用和生成代码。生成之后，业务命令由应用本身执行。例如 `hf make command ping` 创建命令，`go run . ping hello` 调用命令并得到 `ping: hello`。

## 选择应用骨架

以下命令分别创建一个新目录。项目名后的 Go 模块路径可按你的仓库地址设置。

| 命令 | 初始能力 | 运行条件 |
| --- | --- | --- |
| `hf new --preset minimal hello example.org/hello` | HTTP、配置、健康检查与应用信息 | Go |
| `hf new --with rpc,metrics api example.org/api` | 最小应用加 JSON-RPC 与指标 | Go |
| `hf new --with sentry,database,queue,metrics checkout example.org/checkout` | [内置组件与传递依赖](../core/components.md)，自动引入 Redis | 就绪检查需要 MySQL 和 Redis |
| `hf new --with queue worker example.org/worker` | 最小应用加异步队列 | Redis |
| `hf new --preset service shop example.org/shop` | 商品目录、缓存、队列、定时任务、RPC 与指标 | MySQL 和 Redis |
| `hf new orders example.org/orders` | 默认订单示例 | 默认使用本地文件 |

`--with` 适用于最小应用。`cache` 会引入 `orm`，`schedule` 会引入 `queue`。`database`、`redis`、`sentry` 可单独选择。默认随附本地运行时。若已有可从 Go 模块代理下载的版本，可用 `hf new --require VERSION DIR MODULE` 固定依赖。请使用明确的模块版本号。

## 生成业务代码

在应用根目录执行以下命令。选择需要的生成器即可，避免为同一个入口重复声明命令或路由。

| 命令 | 用途 |
| --- | --- |
| `hf make module catalog` | 新建服务、`GET /catalog` 和 `catalog` 命令 |
| `hf make service greeting` | 给同一业务方法添加 HTTP、RPC、命令和任务入口 |
| `hf component install IMPORT_PATH@VERSION` | 安装指定版本并注册外部组件 |
| `hf component check` | 检查当前装配与组件声明的框架版本范围 |
| `hf component publish IMPORT_PATH` | [导出组件配置](../core/components.md)，保留已有文件 |
| `hf make component welcome` | 创建包含配置、接口绑定、作用域和切面的组件 |
| `hf make api users` | 创建 HTTP API |
| `hf make command ping` | 创建自定义命令 |
| `hf make rpc echo` | 注册 RPC 方法 |
| `hf make job notify`、`hf make consumer inbox` | 生成任务与消费入口 |
| `hf make model`、`hf make migration` | 根据表结构生成模型或迁移，见[模型](../data/orm.md)和[迁移](../data/migrations.md) |

`hf make` 会更新装配。手工添加声明后运行 `hf generate .`。可直接修改生成器创建的业务源码。`hf generate .` 维护 `wired/zz_hyperf.gen.go` 和 `wired/manifest.json`。如需单独刷新一个包的 `zz_hyperf_weave.gen.go`，可运行 `hf weave ./modules/orders`，将路径替换为实际使用切面的包。

## 查找问题

| 现象 | 命令 |
| --- | --- |
| 不清楚正在使用哪个版本或依赖来源 | `hf version`、`hf doctor .` |
| 新路由未生效或生成文件有变化 | `hf check .`，再根据提示执行 `hf generate .` |
| 想查命令用到了哪些构造函数 | `hf explain service:greeting` |
| 想查路由、任务或配置声明 | `hf explain 'POST /services/greeting'`、`hf explain 'job greeting'`、`hf explain 'options services.greeting'` |
| 工具需要读取全部声明 | `hf inspect .` 输出 JSON |
| 只生成或校验一个包的方法包装 | `hf weave ./modules/catalog`、`hf weave-check ./modules/catalog` |

生成报错时先修复诊断中标出的源文件与行号。遇到依赖环时，检查构造函数和注入字段是否互相引用。不要通过直接修改装配文件跳过检查。

## 构建与运行

~~~sh
hf check .
go test ./...
hf build .
./dist/app serve 127.0.0.1:9501
~~~

在应用根目录运行时可读取相对路径下的配置。部署到其他位置时，按[部署说明](../services/deployment.md)配置运行目录、环境和密钥。执行 `hf help` 获取当前版本的完整命令和参数。
