# M18 · 生产部署与故障恢复

本阶段在 M17 四种调用入口上增加摘流、配置预检和可靠任务模式。新项目用 `hf new --preset service` 一次生成示例。已有应用可只接入所需的功能。[验收记录](../../plans/m18/README.md) · [停机顺序](shutdown.md) · [队列运维](queue.md) · [长稳复测](soak.md)

## 从生成到部署

在仓库根目录构建 CLI，生成应用并编译部署包。这个过程无需数据库连接或运行时凭据。

~~~bash
work=$(mktemp -d)
GOWORK=off go build -o "$work/hf" ./src/cmd/hf
export PATH="$work:$PATH"
cd "$work"
hf new --preset service shop example.org/shop
cd shop
hf make service greeting
hf check .
hf build .
(cd dist && sha256sum -c SHA256SUMS)
~~~

部署机上放置 `dist/app`、只读的配置目录和独立挂载的凭据目录。应用镜像只包含二进制。目录和环境变量由部署系统注入。以下变量使用示例服务名和地址。

~~~bash
export HF_ENV=production
export HF_CONFIG_DIR=/etc/hf/config
export HF_SECRETS_DIR=/run/hf
export HF_CFG__APP__NAME=checkout
export HF_CFG__REDIS__ADDR=redis.internal:6379
export HF_CFG__REDIS__PREFIX=checkout_blue
export HF_HTTP_ADDR=0.0.0.0:8080
~~~

| 阶段 | 操作与判断 |
| --- | --- |
| 检查装配 | 有源码和工具链的环境可运行 `hf doctor .`。核对声明、文件、密钥来源与运行时预算。此时不会执行用户构造器，也不会连接数据库 |
| 初始化 | 商品示例在新数据库上单独运行 `./dist/app catalog:migrate`。这一步会修改表结构，使用已授权的目标数据库和相应权限 |
| 启动前检查 | 以实际服务的配置运行 `./dist/app app:preflight`。检查应用能否装配，商品表能否查询，Redis 能否响应。成功输出 `production preflight OK`，失败返回非零 |
| 启动 HTTP | `./dist/app serve`。用 `GET /healthz` 检查进程，用 `GET /readyz` 判断是否可以接流。依赖故障期间保留存活探针，恢复后就绪探针可重新返回 200 |
| 启动可靠任务 | 用相同的配置、命名空间和任务声明单独运行 `./dist/app jobs:run`。示例处理器需要为 `HF_JOB_DIR` 挂载可写目录。详见[重试和死信](queue.md) |
| 滚动更新 | 新实例就绪后，向旧 HTTP 进程发送 SIGTERM。等待它摘流并退出，核对退出码和待处理任务。分批回滚同样先启动旧版本，确认协议和数据兼容后再撤新版本 |

`production` 是新增的显式配置。`prod`、`local`、`test` 和默认 orders 模板保留旧用法。`production` 不会自行开启 TLS、认证或授权。示例写入路由及生成的服务默认用于受控网络，开放前需补充认证、访问策略和服务间传输保护。预检只读依赖状态，不验证所有写权限、故障切换能力或业务正确性。

## 挂载凭据

[生产配置模板](../../src/scaffold/config/production.json.tmpl) 按功能生成 `hf_deployment.secret_files`。ORM 需要名为 `database.dsn` 的文件，内容是单行 MySQL DSN。缓存或队列需要 `redis.password`，内容是单行 Redis 密码。最小 HTTP 骨架不需要凭据目录。应用名、Redis 地址和前缀在新模板中留空，须在部署时明确填写。应用名不是密码，`app:info` 会显示它。

- 文件名与配置路径一致。配置树中须存在对应的空字符串。文件与直接环境覆盖互斥，即使环境变量值为空也会拒绝。列表最多 64 项，每项最多 64 KiB，UTF-8，允许末尾一个 LF 或 CRLF。不会裁剪其他有效空格。
- `HF_SECRETS_DIR` 是可信的绝对目录。`os.OpenRoot` 将文件查找限制在该目录中，允许指向目录内文件的挂载链接。普通配置 `app.json` 和 `production.json` 仍须为常规文件，挂载有链接的配置卷时先复制到独立的只读目录。仅向应用授予所需文件的读权限。
- 读取发生在装配期间。凭据轮换后重新构建应用实例。框架的加载错误不回显文件路径或值。自定义日志、启动钩子与驱动仍需自行做脱敏。避免在仓库或镜像中保留真实值。
- `hf build` 拒绝在项目内嵌入 `config/`、`secrets/` 与 `.env` 等已知配置，也检查显式的 `HF_SECRETS_DIR`。这一检查只覆盖 Go 的嵌入文件清单。构建机无需挂载真实凭据。

## 停机预算

默认用 2 秒等待上游移除实例，最多给 HTTP 收尾 15 秒，再单独给停止钩子 15 秒。`termination_grace` 声明了部署系统应提供的 40 秒总预算，剩余 8 秒可供资源释放与调度。框架不会代替进程管理器设置强制退出期限。

~~~text
drain_delay + 2 × shutdown.grace < termination_grace
~~~

`HF_SHUTDOWN_GRACE` 等运行时覆盖也受此检查。未配置 `hf_deployment` 的应用继续使用原有停止时序。已有应用可手动合入该块并调用 `config.LoadProfile`，也可直接用 `app.BeginDrain()`，详见[摘流指南](shutdown.md)。处理器和钩子需要响应取消。不会强行释放仍被使用的依赖。

## 旧应用升级

更新框架与 CLI 后，按需合入[应用模板](../../src/scaffold/modules/app/base.go.tmpl)的预检命令、[队列模板](../../src/scaffold/modules/app/queue.go.tmpl)和生产配置。运行 `hf generate .`、`hf check .` 与 `go test -race ./...`。现有的 `worker` 和 `jobs:work` 继续消费各自的流。切换到可靠队列时新任务走 `jobs:dispatch`，旧消费者保留至旧流清空。回退时也需给已经入队的任务保留匹配的消费者。

迁移背景沿用 [Hyperf 文档](https://hyperf.wiki/3.1/)和固定版本的[生命周期](https://github.com/hyperf/hyperf/blob/v3.2.9/docs/zh-cn/lifecycle.md)、[异步队列](https://github.com/hyperf/hyperf/blob/v3.2.9/docs/zh-cn/async-queue.md)。这里验证的是 Go 进程、操作系统信号和 Redis 状态转换，未复跑 PHP 框架或模拟生产用户流量。
