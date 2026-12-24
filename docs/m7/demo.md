# M7-D · 从空目录启动订单应用

[模板源码](../../src/templates) · [复测脚本](../../scripts/m7-demo.sh) · [Go 1.26.12](../../plans/m7/demo-go126.txt) · [Go 1.27.0](../../plans/m7/demo-go127.txt)

默认 `hf new` 生成一个独立的小型应用，带本地框架依赖、构造器、事件、切面、HTTP 路由、命令和测试。应用只依赖 Go 标准库与内嵌框架，运行时使用本地目录持久化收据。仓库的 `src/cmd/shop` 继续提供 MySQL、Redis、队列和 RPC 集成示例。两个应用的输入字段与收据命令各自独立。

## 从源码构建

在仓库根目录执行。下例面向 Linux，依赖 Go 1.26.12 或 1.27.0、C 编译器与 curl。首次构建 `hf` 需要下载模块。已有可用的 `hf` 时可以从新建项目开始。

~~~bash
work=$(mktemp -d)
GOWORK=off go build -o "$work/hf" ./src/cmd/hf
cd "$work"
export PATH="$work:$PATH" GOWORK=off
hf new storefront example.org/storefront
cd storefront
hf check .
go test -race ./...
mkdir -p bin
go build -trimpath -o bin/storefront .
export HF_ORDER_DIR="$PWD/var/orders"
export HF_HTTP_ADDR=127.0.0.1:19503
export HF_SHUTDOWN_GRACE=5s
./bin/storefront serve
~~~

在另一个终端请求服务。订单 ID 是非零十进制 uint64 字符串，不能有前导零。金额是正数字符串，整数部分最多 16 位，固定保留两位小数。大整数和金额全程不经过浮点转换。

~~~bash
base=http://127.0.0.1:19503
curl -fsS "$base/healthz"
curl -i "$base/orders" -H 'Content-Type: application/json' \
  --data '{"id":"9007199254740993","amount":"1234567890123456.78"}'
curl -fsS "$base/orders/9007199254740993/receipt"
~~~

首次提交返回 HTTP 201，并在 `Location` 中给出查询路径。收到的 JSON 应如下所示。

~~~json
{"id":"9007199254740993","amount":"1234567890123456.78","label":"order-cn-9007199254740993"}
~~~

在第一个终端按 Ctrl+C 停止服务。保留 `HF_ORDER_DIR`，用同一二进制核对文件保存的金额，再重启服务。

~~~bash
./bin/storefront receipt 9007199254740993
./bin/storefront serve
~~~

重复提交相同内容返回 200。只修改金额会返回 409，原文件保持不变。到此可单独部署二进制，不需要携带项目源文件与 Go 工具链。把 `HF_ORDER_DIR` 指向进程可读写的专用持久化目录，避免部署新版本时替换数据。未设置或为空时使用当前工作目录下的 `var/orders`。模板的 `.gitignore` 已排除项目根目录中的 `var/` 和 `bin/`。

## 入口与失败行为

| 入口 | 约定 |
| --- | --- |
| `GET /healthz` | 启动钩子已打开目录时返回 200。只反映当前进程状态，不持续检查磁盘剩余空间 |
| `POST /orders` | 请求媒体类型须为 application/json。格式错误或未知字段返回 400，超限 413，媒体类型不匹配 415，字段值非法 422。订单处理器另设 4096 字节上限 |
| `GET /orders/{id}/receipt`、`receipt ID` | 查询已提交收据。HTTP 对不存在的 ID 返回 404，文件损坏返回 500，命令失败时返回非零退出码 |
| `GET /orders/{id}`、`order ID` | 保留原有的下单流程演示，返回带切面和事件步骤的结果，不写入收据 |
| `notify ID` | 保留本地通知任务示例。只验证进程内分发，无外部消息服务 |

`modules/orders` 的 `MountLedger` 在 Boot 阶段登记 `kernel.Hook`。启动时打开 `filesystem.Local`，失败时应用不会输出 `LISTEN`。每次新订单调用已有的 Checkout 服务，通过生成的 Pay 切面、延迟加载和事件监听器生成标签，再由本地文件驱动通过同目录临时文件和重命名写入。关停时停止接入，等待已接收的请求完成，再关闭目录句柄。CLI 和 HTTP 复用相同的装配代码，各进程分别创建容器。

## 可复验的边界

- 只允许一个服务进程向同一目录写入。进程内互斥锁保护检查与写入，读命令可以单独运行。没有跨进程锁、数据库事务或掉电持久性承诺，磁盘故障可能造成提交结果未知。
- 原示例的事件监听器只修改内存中的步骤。接入真实扣款、通知前，需另行设计事务、幂等与失败补偿。示例没有实现账号认证、租户隔离或网络访问控制，保持回环地址运行。
- 修改路由、命令、构造函数、事件或切面声明后，在生成项目根目录执行 `hf generate .`，然后执行 `hf check .` 和 `go test -race ./...`。订单数据和运行时配置不写入生成文件。

## 自动复测

在框架仓库根目录执行以下任一命令。脚本要求 Bash、Python 3、Go 和 C 编译器，自动清理临时目录和服务。

~~~bash
bash scripts/m7-demo.sh
HF_BIN=/absolute/path/to/hf bash scripts/m7-demo.sh
~~~

脚本先构建或选择 CLI，再关闭 Go 模块代理并使用空模块缓存。生成项目移动到另一目录后执行装配校验、静态检查、竞态测试与构建。随后在只放置二进制的目录启动实际进程，核对 HTTP 和 CLI 收据、错误码、重启及目录故障。停机测试通过 HTTP 100 Continue 确认请求已经进入处理器，再发送 SIGTERM，等监听端口关闭后才补交请求体，要求该请求仍返回 201、进程正常退出且收据在重启后可查。
