# M16 · 应用骨架与部署

从一个空目录创建应用，用同一个二进制执行建表、提供 HTTP 和 JSON-RPC、处理 Redis 任务和运行定时调度。组件在生成项目时选定，部署时用配置切换环境。主仓库仍使用单一 Go 主模块，骨架引用现有内核、容器和框架包。

[配置](config.md) · [商品目录](catalog.md) · [队列与调度](tasks.md) · [构建](build.md) · [验收记录](../../plans/m16/README.md)

## 选择骨架

| 创建命令 | 生成的应用 | 外部服务 |
| --- | --- | --- |
| `hf new demo` 或 `hf new --preset orders demo` | 延用原订单应用，保留旧命令和目录 | 默认本地文件 |
| `hf new --preset minimal demo` | `app:info`、`/healthz`、`/readyz`、配置和启动测试 | 无 |
| `hf new --with rpc,metrics demo` | 最小应用、JSON-RPC、Prometheus 指标、结构化日志 | 无 |
| `hf new --preset service demo` | HTTP、RPC、ORM、缓存、任务、调度和观测 | MySQL 和 Redis |

`--with` 适用于最小骨架，省略 `--preset` 时自动选择它。可选项为 `rpc,orm,cache,queue,schedule,metrics`。缓存使用商品目录，选择 `cache` 会带入 `orm`。定时器向队列投递任务，选择 `schedule` 会带入 `queue`。例如 `--with queue` 仅需要 Redis。错误、重复或不兼容的选项会中止生成，不保留新目录。

未加 `--require` 时，应用用 `replace` 指向随附的 `framework/`，可整体移动。最小应用只需 Go 标准库和随附源码。启用 MySQL、Redis、cron 时 Go 需要下载相应依赖或命中本地缓存。可用 `--require VERSION` 改为固定框架模块，前提是目标版本已在代理中并包含所选能力。M16 仅用本地模块代理验证了安装，不依赖公开标签。

## 先运行最小应用

在仓库根目录执行。下面的 `hf` 可执行文件和新应用都在临时目录，不会改写框架工作区。

~~~bash
work=$(mktemp -d)
GOWORK=off go build -o "$work/hf" ./src/cmd/hf
export PATH="$work:$PATH"
cd "$work"
hf new --preset minimal demo example.org/demo
hf doctor demo
cd demo
go test -mod=readonly ./...
go run . app:info
HF_ENV=prod HF_CFG__APP__NAME=portal go run . app:info
hf build .
(cd dist && sha256sum -c SHA256SUMS)
HF_CONFIG_DIR="$PWD/config" ./dist/app serve 127.0.0.1:19503
~~~

访问 `http://127.0.0.1:19503/healthz` 应返回 `ok`。Ctrl+C 会让内核停止监听并按生命周期释放资源。启动时选用 `local`、`test` 或 `prod`，具体覆盖顺序和错误处理见[配置说明](config.md)。

## 跑通完整应用

在新的工作目录运行。先准备独立的 MySQL 数据库和 Redis 实例。用进程环境提供 `HF_CFG__DATABASE__DSN`、`HF_CFG__REDIS__ADDR` 和需要时的 `HF_CFG__REDIS__PASSWORD`。为每个环境和数据源设置不同的 `HF_CFG__REDIS__PREFIX`。完整预设使用缓存和队列共同支持的字符集，限 1 到 64 位字母、数字、下划线或短横线。

~~~bash
hf new --preset service shop example.org/shop
cd shop
hf doctor .
go test -mod=readonly ./...
hf build .
export HF_CONFIG_DIR="$PWD/config"
./dist/app catalog:migrate
./dist/app serve 127.0.0.1:19503
~~~

在相同目录用同一套环境变量分别启动 `./dist/app worker` 和 `./dist/app schedule`。这两个进程与 HTTP 进程可以独立重启。也可以仅启动 worker，执行一次 `./dist/app schedule --once` 来投递当前秒的任务。

~~~bash
url=http://127.0.0.1:19503
curl -fsS "$url/readyz"
curl -fsS --json '{"id":"7","name":"Go 入门"}' "$url/items"
curl -fsS --json '{"jsonrpc":"2.0","id":"q1","method":"/catalog/find","params":{"id":"7"}}' "$url/rpc"
curl -fsS "$url/items/7"
curl -fsS -X POST -H 'X-Request-ID: demo-7' "$url/items/7/jobs"
curl -i "$url/jobs/item-7"
curl -fsS "$url/metrics"
~~~

首次写入返回 201，同值重放返回 200，同 ID 异值返回 409。RPC 和 HTTP 共用一个目录对象。任务派发返回 202，结果就绪前返回 404，完成后返回 `{"id":"item-7","value":"Go 入门"}`。再次派发同一商品会复用结果。写入和派发是两次独立操作，有原子投递要求时应接入[事务消息方案](../m10/README.md)。

## 目录和扩展方式

| 位置 | 职责 |
| --- | --- |
| `main.go`、`wired/` | 使用 `wired.Build` 与 `kernel.Run`。修改声明后运行 `hf generate .`，随后 `hf check .` |
| `modules/app/` | 入口、命令和选中组件的装配。可追加 `hf make api notes`、`hf make rpc inventory` 或 `hf make component welcome` |
| `config/` | 项目默认值和分环境文件，优先使用运行环境传入机密 |
| `main_test.go` | 在没有数据库连接的情况下验证应用启动、命令和存活接口 |
| `Dockerfile`、`.dockerignore`、`dist/` | Linux 静态构建，镜像以非 root 账号运行，外部只读挂载配置 |

`hf build` 校验装配并生成 `dist/app` 和 `dist/SHA256SUMS`，遇到已有 `dist` 会退出。Linux 容器使用 `CGO_ENABLED=0 hf build .` 构建，再按生成项目 README 构建映像。容器默认监听 `0.0.0.0:8080`，只挂载 `/config`，无 shell、系统 CA 或外部时区库。按实际需要选择基础镜像。可执行 `make starter-image` 在隔离的本机 Docker 上复测。

## 运行边界

- 演示应用开放写入、查询和指标。对外服务前应补充鉴权、访问策略、传输保护和日志保留规则。`/healthz` 检查进程，`/readyz` 检查启用的数据库表和 Redis，不监测独立 worker 是否在线。
- `metrics` 启用的全局中间件可以和命名路由共存。`/rpc` 使用 RPC 服务自身的元数据验证和 server 跨度。普通 HTTP 到生产者、消费者使用另一条调用链。指标只反映本进程，跨进程关联使用各进程的标准错误日志。
- `worker` 处理示例中的字符串任务。`hf make job` 创建的注册表处理器需要自行接入相应的消费者。结果键和已确认的 Stream 记录需要配置清理策略。详见[任务边界](tasks.md)。
- 框架的发布、真实业务部署、长期负载和故障切换需要另行验收。此处的 `prod` 仅代表配置名。

## Hyperf 对照

参考 [Hyperf 在线文档](https://hyperf.wiki/3.1/)、[应用骨架](https://github.com/hyperf/hyperf-skeleton)、[v3.2.9 配置](https://github.com/hyperf/hyperf/blob/v3.2.9/docs/zh-cn/config.md)及[生命周期](https://github.com/hyperf/hyperf/blob/v3.2.9/docs/zh-cn/lifecycle.md)。Go 侧用项目模板、静态装配和有类型的覆盖规则承接应用启动职责。PHP 配置文件、Composer 脚本、注解扫描和进程管理需要按职责重写。本轮直接验证 Go 生成项目，未新增 PHP 行为等价结论。
